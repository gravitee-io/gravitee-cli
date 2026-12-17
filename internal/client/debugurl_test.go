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
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --debug shows the full request URL, so a missing reverse-proxy path prefix
// is visible (regression: it showed the API path only).
func TestDebugShowsFullURLWithPrefix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var debug bytes.Buffer

	c := NewHTTPClient(HTTPClientConfig{BaseURL: srv.URL + "/am/", Token: "synthetic-debug-token", Debug: true, DebugOut: &debug})
	if _, err := c.Get("/management/user"); err != nil {
		t.Fatal(err)
	}

	if want := "> GET " + srv.URL + "/am/management/user\n"; !strings.Contains(debug.String(), want) {
		t.Fatalf("debug = %q, want %q", debug.String(), want)
	}
}

func TestDebugURLHidesUserinfo(t *testing.T) {
	got := debugURL("https://user:pass@host.example.com/am/management/user")
	if got != "https://host.example.com/am/management/user" {
		t.Fatalf("debugURL = %q", got)
	}

	if got := debugURL("https://host.example.com/x"); got != "https://host.example.com/x" {
		t.Fatalf("debugURL = %q", got)
	}
}
