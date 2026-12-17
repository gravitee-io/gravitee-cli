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

package mcpfake

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestOAuthTokenEndpointGuardsTheMCPRoute(t *testing.T) {
	s := New(Options{Tools: 1, OAuthClientID: "c1", OAuthClientSecret: "s1"})
	defer s.Close()

	post := func(path, body, ctype string, hdr map[string]string) (int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, s.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", ctype)

		for k, v := range hdr {
			req.Header.Set(k, v)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, string(b)
	}

	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {"c1"}, "client_secret": {"s1"}, "scope": {"read"}}
	if code, body := post(TokenPath, form.Encode(), "application/x-www-form-urlencoded", nil); code != 200 || !strings.Contains(body, "mcpfake-access-token") {
		t.Fatalf("token: %d %s", code, body)
	}

	form.Set("client_secret", "nope")
	if code, _ := post(TokenPath, form.Encode(), "application/x-www-form-urlencoded", nil); code != 401 {
		t.Fatalf("wrong secret: %d", code)
	}

	if code, _ := post(TokenPath, "grant_type=password", "application/x-www-form-urlencoded", nil); code != 400 {
		t.Fatalf("wrong grant: %d", code)
	}

	init := `{"jsonrpc":"2.0","id":1,"method":"initialize"}`
	if code, _ := post("/mcp", init, "application/json", nil); code != 401 {
		t.Fatalf("no bearer: %d", code)
	}

	if code, _ := post("/mcp", init, "application/json", map[string]string{"Authorization": "Bearer mcpfake-access-token"}); code != 200 {
		t.Fatalf("bearer: %d", code)
	}

	if got := s.TokenRequests(); len(got) != 1 || got[0] != "read" {
		t.Fatalf("token requests = %v", got)
	}
}

func TestListsPagingSSEAndRecording(t *testing.T) {
	s := New(Options{Tools: 3, Prompts: 1, Resources: 1, PageSize: 2, SSE: true, RequireHeader: "X-K", RequireValue: "v",
		ToolDescription: "same"})
	defer s.Close()

	call := func(body, session string, hdr bool) (int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, s.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer upstream")

		if hdr {
			req.Header.Set("X-K", "v")
		}

		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, string(b)
	}

	if code, _ := call(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "", false); code != 401 {
		t.Fatalf("missing header: %d", code)
	}

	if code, body := call(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "", true); code != 200 || !strings.Contains(body, "event: message") {
		t.Fatalf("initialize: %d %s", code, body)
	}

	if code, _ := call(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, "", true); code != 400 {
		t.Fatalf("no session: %d", code)
	}

	if _, body := call(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, SessionID, true); !strings.Contains(body, `"nextCursor":"2"`) {
		t.Fatalf("page 1: %s", body)
	}

	if _, body := call(`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"cursor":"2"}}`, SessionID, true); !strings.Contains(body, "tool3") || strings.Contains(body, "nextCursor") {
		t.Fatalf("page 2: %s", body)
	}

	for _, m := range []string{"prompts/list", "resources/list", "nope"} {
		if _, body := call(`{"jsonrpc":"2.0","id":4,"method":"`+m+`"}`, SessionID, true); body == "" {
			t.Fatalf("%s: empty", m)
		}
	}

	if code, _ := call(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, SessionID, true); code != 202 {
		t.Fatalf("notification: %d", code)
	}

	if code, _ := call(`not json`, SessionID, true); code != 400 {
		t.Fatalf("bad json: %d", code)
	}

	s.SetTools(1)

	if len(s.Methods()) == 0 || len(s.AuthorizationHeaders()) == 0 {
		t.Fatal("nothing recorded")
	}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, s.URL+"/mcp", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 405 {
		t.Fatalf("GET: %v", err)
	} else {
		resp.Body.Close()
	}
}
