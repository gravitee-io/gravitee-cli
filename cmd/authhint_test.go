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

package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// F-C1: a 401 names the context, its URL and the exact login command;
// `context list` marks the context until a call of it succeeds. The token
// never appears.
func TestAuthFailureNamesTheContextAndIsListed(t *testing.T) {
	var ok atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok.Load() {
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		if strings.HasSuffix(r.URL.Path, "/modules") {
			_, _ = w.Write([]byte(`[{"id":"apim","version":"4.14.3"}]`))

			return
		}

		_, _ = w.Write([]byte(`{"data":[],"pagination":{"page":1,"perPage":10,"pageCount":0,"totalCount":0,"pageItemsCount":0}}`))
	}))
	defer srv.Close()

	isolate(t)

	if r := runArgs(t, false, "login", "apim", "--url", srv.URL, "--token", "synthetic-rejected-token", "--context", "prod"); r.code != 0 {
		t.Fatalf("login: exit %d %s", r.code, r.stderr)
	}

	r := runArgs(t, false, "ai", "version", "-o", "json")

	var env struct {
		Error struct {
			Code, Hint string
		} `json:"error"`
	}

	if err := json.Unmarshal([]byte(r.stderr), &env); err != nil || r.code != 3 || env.Error.Code != "AUTH" {
		t.Fatalf("ai version: exit %d %v %s", r.code, err, r.stderr)
	}

	for _, want := range []string{`context "prod"`, srv.URL, "gctl login apim --url " + srv.URL + " --token-stdin --context prod"} {
		if !strings.Contains(env.Error.Hint, want) {
			t.Fatalf("hint %q lacks %q", env.Error.Hint, want)
		}
	}

	if strings.Contains(r.stderr+r.stdout, "synthetic-rejected-token") {
		t.Fatal("the token reached the output")
	}

	// House (table) output of an apim command gets the same hint line.
	if h := runArgs(t, false, "apim", "api", "list"); h.code != 1 || !strings.Contains(h.stderr, `Hint: context "prod"`) {
		t.Fatalf("apim api list: exit %d %q", h.code, h.stderr)
	}

	if l := runArgs(t, false, "context", "list"); !strings.Contains(l.stdout, "failed (apim, ") {
		t.Fatalf("context list does not mark prod: %s", l.stdout)
	}

	ok.Store(true)

	if r := runArgs(t, false, "ai", "version", "-o", "json"); r.code != 0 {
		t.Fatalf("after the fix: exit %d %s", r.code, r.stderr)
	}

	if l := runArgs(t, false, "context", "list"); strings.Contains(l.stdout, "failed") {
		t.Fatalf("a successful call did not clear the mark: %s", l.stdout)
	}
}

// F-C2: a bare 404 from a context URL with no path names the reverse-proxy
// prefix fix; a 404 with an API error body does not.
func TestBare404NamesThePathPrefix(t *testing.T) {
	var jsonBody atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)

		if jsonBody.Load() {
			_, _ = w.Write([]byte(`{"message":"Api [x] cannot be found.","http_status":404}`))
		}
	}))
	defer srv.Close()

	isolate(t)

	if r := runArgs(t, false, "login", "am", "--url", srv.URL, "--token", "synthetic-am-token", "--context", "lab"); r.code != 0 {
		t.Fatalf("login: exit %d %s", r.code, r.stderr)
	}

	r := runArgs(t, false, "am", "domain", "list")
	if r.code != 1 || !strings.Contains(r.stderr, "reverse proxy") || !strings.Contains(r.stderr, "gctl login am --url https://host/am") {
		t.Fatalf("bare 404: exit %d %q", r.code, r.stderr)
	}

	jsonBody.Store(true)

	if r := runArgs(t, false, "am", "domain", "list"); strings.Contains(r.stderr, "reverse proxy") {
		t.Fatalf("a 404 with an API body got the prefix hint: %q", r.stderr)
	}
}

// F-D1: login --help shows the redirect and pipe forms of --token-stdin and
// warns that an existing context may hold a rejected token.
func TestLoginHelpShowsTokenStdinForms(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "login", "apim", "--help")
	for _, want := range []string{"--token-stdin --context prod < token.txt", `| gctl login apim --url`, "expired or rejected token"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("login --help lacks %q", want)
		}
	}
}
