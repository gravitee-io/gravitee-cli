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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetWithETagReturnsTheHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)

			return
		}

		w.Header().Set("ETag", `"1788538969204"`)
		_, _ = w.Write([]byte(`{"id":"a"}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(HTTPClientConfig{BaseURL: srv.URL, Token: "tok"})

	data, etag, err := c.GetWithETag("/x")
	if err != nil || etag != `"1788538969204"` || string(data) != `{"id":"a"}` {
		t.Fatalf("data %s etag %q err %v", data, etag, err)
	}

	var apiErr *APIError
	if _, etag, err := c.GetWithETag("/gone"); !errors.As(err, &apiErr) || apiErr.Status != 404 || etag != "" {
		t.Fatalf("404: etag %q err %v", etag, err)
	}
}

func TestRecordingAndFakeGetWithETag(t *testing.T) {
	fake := &FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(`{}`), nil }}

	if _, etag, err := fake.GetWithETag("/x"); err != nil || etag != "" {
		t.Fatalf("fake without func: %q %v", etag, err)
	}

	fake.GetWithETagFunc = func(string) ([]byte, string, error) { return []byte(`{}`), `"7"`, nil }

	rec := NewRecordingClient(fake)
	if _, etag, err := rec.GetWithETag("/y?a=1"); err != nil || etag != `"7"` {
		t.Fatalf("recording over an ETag client: %q %v", etag, err)
	}

	plain := NewRecordingClient(&FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(`{}`), nil }})
	plain.Inner = struct{ GraviteeClient }{plain.Inner}

	if _, etag, err := plain.GetWithETag("/z"); err != nil || etag != "" {
		t.Fatalf("recording over a plain client: %q %v", etag, err)
	}

	if _, etag, err := NewRecordingClient(nil).GetWithETag("/n"); err != nil || etag != "" {
		t.Fatalf("recording without inner: %q %v", etag, err)
	}

	for _, r := range []*RecordingClient{rec, plain} {
		if calls := r.Calls(); len(calls) != 1 || calls[0].Method != http.MethodGet {
			t.Errorf("calls = %v, want one GET", calls)
		}
	}
}
