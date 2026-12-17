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

package apim

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// plainClient hides the optional ETag and If-Match methods of its inner client.
type plainClient struct{ client.GraviteeClient }

func TestGetAPIWithETag(t *testing.T) {
	var got string

	fc := &client.FakeClient{
		GetFunc: func(p string) ([]byte, error) { got = p; return []byte(`{"id":"a"}`), nil },
		GetWithETagFunc: func(p string) ([]byte, string, error) {
			got = p
			return []byte(`{"id":"a"}`), `"7"`, nil
		},
	}

	data, etag, err := newTestService(fc).GetAPIWithETag("a")
	if err != nil || etag != `"7"` || string(data) != `{"id":"a"}` || got != "/management/v2/environments/ENV/apis/a" {
		t.Fatalf("%s %q %v %s", data, etag, err, got)
	}

	if _, etag, err := newTestService(plainClient{fc}).GetAPIWithETag("a"); err != nil || etag != "" {
		t.Fatalf("plain client: %q %v", etag, err)
	}

	boom := errors.New("boom")
	failing := &client.FakeClient{
		GetFunc:         func(string) ([]byte, error) { return nil, boom },
		GetWithETagFunc: func(string) ([]byte, string, error) { return nil, "", boom },
	}

	for _, c := range []client.GraviteeClient{failing, plainClient{failing}} {
		if _, _, err := newTestService(c).GetAPIWithETag("a"); !errors.Is(err, boom) {
			t.Errorf("error lost: %v", err)
		}
	}
}

func TestUpdateAPIIfMatch(t *testing.T) {
	var puts []string

	fc := &client.FakeClient{PutFunc: func(p string, _ any) ([]byte, error) {
		puts = append(puts, p)
		return []byte(`{}`), nil
	}}
	s := newTestService(fc)
	body := json.RawMessage(`{"id":"a"}`)

	if _, err := s.UpdateAPIIfMatch("a", body, `"1"`); err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateAPIIfMatch("a", body, ""); err != nil {
		t.Fatal(err)
	}

	if len(puts) != 2 || puts[0] != "/management/v2/environments/ENV/apis/a" {
		t.Fatalf("puts = %v", puts)
	}

	if _, err := newTestService(plainClient{fc}).UpdateAPIIfMatch("a", body, `"1"`); err == nil ||
		!strings.Contains(err.Error(), "conditional update") || len(puts) != 2 {
		t.Fatalf("plain client: %v, puts %v", err, puts)
	}

	fc.PutFunc = func(string, any) ([]byte, error) { return nil, &client.APIError{Status: 412} }

	var apiErr *client.APIError
	if _, err := s.UpdateAPIIfMatch("a", body, `"1"`); !errors.As(err, &apiErr) || apiErr.Status != 412 {
		t.Fatalf("412 lost: %v", err)
	}
}
