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

package mcpdiscover

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

func TestDiscoverJSONAndPaging(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Name: "fake", Tools: 5, PageSize: 2, Prompts: 1, Resources: 2})
	defer up.Close()

	res, err := Discover(context.Background(), Options{URL: up.URL})
	if err != nil {
		t.Fatal(err)
	}

	if res.ServerInfo.Name != "fake" || len(res.Tools) != 5 || len(res.Prompts) != 1 || len(res.Resources) != 2 || res.ProtocolVersion == "" {
		t.Fatalf("result = %+v", res)
	}

	methods := strings.Join(up.Methods(), ",")
	if !strings.HasPrefix(methods, "initialize,notifications/initialized,tools/list,tools/list,tools/list") {
		t.Fatalf("methods = %s", methods)
	}

	if len(up.AuthorizationHeaders()) != 0 {
		t.Fatal("discovery sent an Authorization header without being asked to")
	}
}

func TestDiscoverEventStreamAndUpstreamHeader(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Tools: 1, SSE: true, RequireHeader: "Authorization", RequireValue: "Bearer upstream"})
	defer up.Close()

	if _, err := Discover(context.Background(), Options{URL: up.URL}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("without the header: %v", err)
	}

	res, err := Discover(context.Background(), Options{URL: up.URL, HeaderName: "Authorization", HeaderValue: "Bearer upstream"})
	if err != nil || len(res.Tools) != 1 {
		t.Fatalf("with the header: %v %+v", err, res)
	}
}

func TestDiscoverCleansUntrustedStrings(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Tools: 1, ToolDescription: "line1\nline2\x1b[2J\u202eevil\u200b"})
	defer up.Close()

	res, err := Discover(context.Background(), Options{URL: up.URL})
	if err != nil {
		t.Fatal(err)
	}

	if d := res.Tools[0].Description; d != "line1\nline2[2Jevil" {
		t.Fatalf("description = %q", d)
	}
}

func TestCheckURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://mcp.example.com/mcp":  true,
		"http://localhost:9000/mcp":    true,
		"http://127.0.0.1:9000/mcp":    true,
		"http://mcp.example.com/mcp":   false,
		"ftp://mcp.example.com":        false,
		"https://u:p@mcp.example.com/": false,
		"/relative":                    false,
	} {
		if _, err := CheckURL(raw); (err == nil) != ok {
			t.Errorf("CheckURL(%q) err = %v, want ok=%v", raw, err, ok)
		}
	}
}

func TestDiscoverRefusesRedirectsAndErrorsQuoteNoBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://elsewhere.example.com/", http.StatusFound)

			return
		}

		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("secret-looking-body-0123456789"))
	}))
	defer srv.Close()

	if _, err := Discover(context.Background(), Options{URL: srv.URL + "/redirect"}); err == nil {
		t.Fatal("a redirect was followed")
	}

	_, err := Discover(context.Background(), Options{URL: srv.URL})
	if err == nil || strings.Contains(err.Error(), "secret-looking-body") || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v", err)
	}
}

func TestPickFindsTheResponseInABatch(t *testing.T) {
	msg, err := pick([]byte(`[{"jsonrpc":"2.0","id":7,"result":{}},{"jsonrpc":"2.0","id":2,"result":{"x":1}}]`), 2)
	if err != nil || string(msg.Result) != `{"x":1}` {
		t.Fatalf("msg %+v err %v", msg, err)
	}

	if _, err := pick([]byte(`{"jsonrpc":"2.0","id":3,"result":{}}`), 2); err == nil {
		t.Fatal("a response with another id was accepted")
	}
}
