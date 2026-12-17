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

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

// Regression (review V15-4 / SEC-WP15-05): set-tags read the API, edited it
// and PUT it back without If-Match, so a concurrent edit between the read
// and the write was silently overwritten; numbers also went through float64.

type apimEtagServer struct {
	mu      sync.Mutex
	etag    string // sent with the GET; "" sends none
	stale   bool   // answer the PUT with 412
	ifMatch []string
	putBody string
}

func (s *apimEtagServer) handler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/configuration/tags"):
		_, _ = w.Write([]byte(orgTags))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/apis/api-1"):
		if s.etag != "" {
			w.Header().Set("ETag", s.etag)
		}

		_, _ = w.Write([]byte(`{"id":"api-1","name":"Weather","tags":["eu"],"big":12345678901234567890,"ratio":0.1}`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/apis/api-1"):
		b, _ := io.ReadAll(r.Body)
		s.putBody = string(b)
		s.ifMatch = append(s.ifMatch, r.Header.Get("If-Match"))

		if s.stale {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte(`{"message":"Precondition failed","http_status":412}`))

			return
		}

		_, _ = w.Write([]byte(`{}`))
	default:
		http.NotFound(w, r)
	}
}

func runSetTagsAgainst(t *testing.T, s *apimEtagServer) (*testutil.TestContext, error) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	t.Cleanup(srv.Close)

	tc := testutil.NewFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: "tok"}))
	tc.Factory.OutputFormat = "json"

	return tc, testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--tag", "internal")
}

func TestSetTagsSendsTheReadETagAsIfMatch(t *testing.T) {
	s := &apimEtagServer{etag: `"1788538969204"`}

	tc, err := runSetTagsAgainst(t, s)
	if err != nil {
		t.Fatal(err)
	}

	if len(s.ifMatch) != 1 || s.ifMatch[0] != `"1788538969204"` {
		t.Errorf("If-Match = %v, want the ETag of the read", s.ifMatch)
	}

	if !strings.Contains(s.putBody, `"big":12345678901234567890`) || !strings.Contains(s.putBody, `"ratio":0.1`) {
		t.Errorf("numbers were rewritten: %s", s.putBody)
	}

	if !strings.Contains(tc.Out.String(), `"status": "updated"`) {
		t.Errorf("out = %s", tc.Out.String())
	}
}

func TestSetTagsConcurrentEditExits6(t *testing.T) {
	s := &apimEtagServer{etag: `"1"`, stale: true}

	tc, err := runSetTagsAgainst(t, s)
	if exitCode(err) != 6 || !strings.Contains(err.Error(), "was changed since gctl read it") {
		t.Fatalf("err = %v (exit %d)", err, exitCode(err))
	}

	if len(s.ifMatch) != 1 || strings.Contains(tc.Out.String(), "updated") {
		t.Errorf("If-Match %v, out %q", s.ifMatch, tc.Out.String())
	}
}

func TestSetTagsWithoutETagSendsAPlainPut(t *testing.T) {
	s := &apimEtagServer{}

	if _, err := runSetTagsAgainst(t, s); err != nil {
		t.Fatal(err)
	}

	if len(s.ifMatch) != 1 || s.ifMatch[0] != "" {
		t.Errorf("If-Match = %v, want none", s.ifMatch)
	}
}
