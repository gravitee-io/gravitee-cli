// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gammafake

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

// TestWP5AgentJobsTestsAndAzureKeepTheLiveRules pins the rules the fake
// keeps for agent-provider connection tests, discovery and import jobs and
// the Azure deployment listing (spike WP5-R6).
func TestWP5AgentJobsTestsAndAzureKeepTheLiveRules(t *testing.T) {
	s := New(t)
	cat := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	do := func(method, url string, body any) (int, map[string]any) {
		t.Helper()

		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}

		req, _ := http.NewRequest(method, url, bytes.NewReader(b)) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	check := func(what string, status int, m map[string]any, wantStatus int, wantCode string) {
		t.Helper()

		if status != wantStatus || (wantCode != "" && m["code"] != wantCode) {
			t.Fatalf("%s: %d %v, want %d %s", what, status, m["code"], wantStatus, wantCode)
		}
	}

	for _, c := range []struct {
		body   map[string]any
		status int
		code   string
	}{
		{map[string]any{}, 400, "source.input.invalid"},
		{map[string]any{"providerId": "nope"}, 400, "agent-provider.not-found"},
		{map[string]any{"providerId": "google-agent"}, 400, "agent-provider.configuration.invalid"},
		{map[string]any{"providerId": "google-agent", "configuration": "{}"}, 200, ""},
	} {
		st, m := do(http.MethodPost, cat+"/sources/_test", c.body)
		check("_test", st, m, c.status, c.code)

		if st == 200 && m["success"] != false {
			t.Fatalf("_test success = %v", m["success"])
		}
	}

	coords := map[string]any{"subscriptionId": "s", "resourceGroup": "rg", "accountName": "a"}
	with := func(k, v string) map[string]any {
		out := map[string]any{k: v}
		for key, val := range coords {
			out[key] = val
		}

		return out
	}

	for _, c := range []struct {
		body   map[string]any
		status int
		code   string
	}{
		{map[string]any{"subscriptionId": "s"}, 400, "source.input.invalid"},
		{coords, 400, "llm-provider.azure-token-required"},
		{with("discoveryCredentialId", "c-1"), 400, "llm-provider.credential.not-found"},
		{with("azureToken", "t"), 200, ""},
	} {
		st, m := do(http.MethodPost, cat+"/sources/azure-deployments", c.body)
		check("azure-deployments", st, m, c.status, c.code)
	}

	create := func(kind, typ, name string) string {
		t.Helper()

		st, m := do(http.MethodPost, cat+"/sources", map[string]any{"sourceKind": kind, "definition": map[string]any{"type": typ, "name": name}})
		if st != http.StatusCreated {
			t.Fatalf("create %s: %d", name, st)
		}

		id, _ := m["id"].(string)

		return id
	}

	gp := create("agent.provider.google-agent", "agent-provider", "fake-s6-gp")
	mcp := create("mcp.server", "mcp-gateway", "fake-s6-mcp")

	st, first := do(http.MethodPost, cat+"/sources/"+gp+"/_discover-agents", nil)
	check("discover-agents", st, first, 202, "")

	st, second := do(http.MethodPost, cat+"/sources/"+gp+"/_discover-agents", nil)
	if check("discover-agents again", st, second, 202, ""); first["jobId"] == second["jobId"] {
		t.Fatal("a second discovery answered the same job")
	}

	st, m := do(http.MethodGet, cat+"/sources/"+gp+"/discovered-agents?jobId=x", nil)
	if pg, _ := m["pagination"].(map[string]any); st != 200 || pg["totalCount"] != float64(0) {
		t.Fatalf("discovered-agents: %d %v", st, m)
	}

	st, m = do(http.MethodPost, cat+"/sources/"+gp+"/_import-agents", map[string]any{"agentIds": []string{"a1"}})
	check("import-agents", st, m, 202, "")

	for _, body := range []any{nil, map[string]any{"agentIds": []string{}}} {
		st, m = do(http.MethodPost, cat+"/sources/"+gp+"/_import-agents", body)
		check("import-agents of every discovered agent", st, m, 400, "source.no-agent-discovered")
	}

	for _, route := range []string{"_discover-agents", "_import-agents"} {
		st, m = do(http.MethodPost, cat+"/sources/"+mcp+"/"+route, map[string]any{"agentIds": []string{"a1"}})
		check(route+" of an MCP source", st, m, 400, "source.not-agent-provider")
	}

	st, m = do(http.MethodGet, cat+"/sources/"+mcp+"/discovered-agents", nil)
	check("discovered-agents of an MCP source", st, m, 400, "source.not-agent-provider")

	if st, _ = do(http.MethodDelete, cat+"/sources/"+gp, nil); st != http.StatusNoContent {
		t.Fatalf("delete: %d", st)
	}

	for _, c := range []struct{ method, route string }{
		{http.MethodPost, "_discover-agents"}, {http.MethodPost, "_import-agents"}, {http.MethodGet, "discovered-agents"},
	} {
		if st, _ = do(c.method, cat+"/sources/"+gp+"/"+c.route, map[string]any{"agentIds": []string{"a1"}}); st != http.StatusNotFound {
			t.Fatalf("%s of a deleted source: %d", c.route, st)
		}
	}
}
