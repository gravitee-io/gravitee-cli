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

func TestPutIfMatchSendsTheHeader(t *testing.T) {
	var got, auth, method string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, auth, method = r.Header.Get("If-Match"), r.Header.Get("Authorization"), r.Method
		_, _ = w.Write([]byte(`{"version":2}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(HTTPClientConfig{BaseURL: srv.URL, Token: "tok"})

	if _, err := c.PutIfMatch("/x", map[string]string{"a": "b"}, `"1"`); err != nil {
		t.Fatal(err)
	}

	if got != `"1"` || auth != "Bearer tok" || method != http.MethodPut {
		t.Fatalf("If-Match %q auth %q method %q", got, auth, method)
	}

	if _, err := c.Put("/x", nil); err != nil || got != "" {
		t.Fatalf("a plain Put sent If-Match %q (err %v)", got, err)
	}
}

func TestPutIfMatchRejectsBadTags(t *testing.T) {
	c := NewHTTPClient(HTTPClientConfig{BaseURL: "http://127.0.0.1:1", Token: "tok"})

	for _, tag := range []string{"", "1", `"1`, "\"a\r\nX: y\"", `"a"b"`} {
		if _, err := c.PutIfMatch("/x", nil, tag); err == nil {
			t.Errorf("tag %q accepted", tag)
		}
	}

	for _, tag := range []string{"*", `"1"`, `W/"abc"`} {
		if err := validETag(tag); err != nil {
			t.Errorf("tag %q refused", tag)
		}
	}
}

func TestPutIfMatchIsRecordedAndGuarded(t *testing.T) {
	putCalls := 0
	rec := NewRecordingClient(&FakeClient{PutFunc: func(string, any) ([]byte, error) {
		putCalls++

		return []byte(`{}`), nil
	}})

	if _, err := rec.PutIfMatch("/g?x=1", map[string]int{"a": 1}, `"3"`); err != nil {
		t.Fatal(err)
	}

	calls := rec.Calls()
	if len(calls) != 1 || calls[0].Method != http.MethodPut || calls[0].Path != "/g" || calls[0].BodySHA256 == "" || putCalls != 1 {
		t.Fatalf("calls %+v put %d", calls, putCalls)
	}

	g := NewReadOnlyGuard(rec, ROPostAllowList)

	var ge *GuardError
	if _, err := g.PutIfMatch("/g", nil, "*"); !errors.As(err, &ge) {
		t.Fatalf("guard let a conditional PUT through: %v", err)
	}

	if len(rec.Calls()) != 1 {
		t.Fatal("the guard forwarded the request")
	}
}
