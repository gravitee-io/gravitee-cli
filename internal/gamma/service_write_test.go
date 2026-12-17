// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gamma

import (
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

// noIfMatch is a client without conditional PUT support.
type noIfMatch struct{ client.GraviteeClient }

func TestWriteHelpersRedactAndRecord(t *testing.T) {
	secret := `{"id":"x","clientSecret":"s3cr3t-value-123"}`
	fake := &client.FakeClient{
		PutFunc:    func(string, any) ([]byte, error) { return []byte(secret), nil },
		PatchFunc:  func(string, any) ([]byte, error) { return []byte(secret), nil },
		DeleteFunc: func(string) error { return nil },
		GetFunc:    func(string) ([]byte, error) { return []byte("a;b\nx;Bearer abcdefghijklmnopqrstuvwxyz0123\n"), nil },
	}
	rec := client.NewRecordingClient(fake)
	s := testService(rec)

	for name, call := range map[string]func() ([]byte, error){
		"put":   func() ([]byte, error) { return s.put("/p", nil, map[string]int{"a": 1}) },
		"patch": func() ([]byte, error) { return s.patch("/p", nil, map[string]int{"a": 1}) },
		"ifm":   func() ([]byte, error) { return s.putIfMatch("/p", nil, map[string]int{"a": 1}, `"1"`) },
	} {
		out, err := call()
		if err != nil || strings.Contains(string(out), "s3cr3t") {
			t.Errorf("%s: %s %v", name, out, err)
		}
	}

	if err := s.del("/p", nil); err != nil {
		t.Fatal(err)
	}

	csv, err := s.getText("/csv", nil)
	if err != nil || strings.Contains(string(csv), "abcdefghijklmnop") {
		t.Fatalf("csv not masked: %v", err)
	}

	if got := len(rec.MutatingCalls()); got != 4 {
		t.Fatalf("mutating calls %d, want 4", got)
	}

	pathErr := errors.New("bad path")
	if _, err := s.put("", pathErr, nil); !errors.Is(err, pathErr) {
		t.Fatal("a path error must short-circuit")
	}

	if err := s.del("", pathErr); !errors.Is(err, pathErr) {
		t.Fatal("a path error must short-circuit")
	}

	if out, err := redactBody(nil); err != nil || len(out) != 0 {
		t.Fatal("an empty body must stay empty")
	}
}

func TestPutIfMatchNeedsSupport(t *testing.T) {
	s := testService(noIfMatch{&client.FakeClient{}})

	_, err := s.putIfMatch("/p", nil, nil, "*")
	if ce, ok := clierr.As(err); !ok || ce.Code != clierr.CodeUnsupported {
		t.Fatalf("want unsupported, got %v", err)
	}
}
