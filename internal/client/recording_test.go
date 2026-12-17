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

package client

import (
	"sync"
	"testing"
)

func TestRecordingClientRecordsAndDelegates(t *testing.T) {
	inner := &FakeClient{
		GetFunc:  func(string) ([]byte, error) { return []byte(`{"ok":true}`), nil },
		PostFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil },
	}
	rec := NewRecordingClient(inner)

	data, err := rec.Get("/a?page=1")
	if err != nil || string(data) != `{"ok":true}` {
		t.Fatalf("Get delegated wrongly: %s %v", data, err)
	}

	_, _ = rec.Post("/b", map[string]string{"k": "v"})

	calls := rec.Calls()
	if len(calls) != 2 || calls[0].String() != "GET /a?page=1" || calls[1].Method != "POST" || calls[1].BodySHA256 == "" {
		t.Fatalf("calls = %+v", calls)
	}

	if m := rec.MutatingCalls(); len(m) != 1 || m[0].Path != "/b" {
		t.Fatalf("mutating calls = %+v", m)
	}

	rec.Reset()

	if len(rec.Calls()) != 0 {
		t.Fatal("Reset did not clear calls")
	}
}

func TestRecordingClientConcurrent(t *testing.T) {
	rec := NewRecordingClient(nil)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, _ = rec.Get("/x")
		}()
	}

	wg.Wait()

	if len(rec.Calls()) != 50 {
		t.Fatalf("recorded %d calls, want 50", len(rec.Calls()))
	}
}
