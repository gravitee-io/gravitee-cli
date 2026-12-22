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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Live e2e of the flows and plan-key writes on AI proxies: the flows and
// analytics sections of MCP and A2A proxies, the flows of an MCP proxy
// import, JWT plan keys the AIM routes drop, and FGA on a PROXY-mode
// proxy. Every object is dr-e2e-<runid8>-… and deleted by the test.

// flowsDef reads the management v2 definition of an API (raw, for checks).
func flowsDef(t *testing.T, id string) map[string]any {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis/"+url.PathEscape(id))
	if status != http.StatusOK {
		t.Fatalf("GET v2 api %s: %d", id, status)
	}

	m := map[string]any{}
	_ = json.Unmarshal(body, &m)

	return m
}

// flowNames are the names of a list of flows.
func flowNames(v any) []string {
	var out []string

	for _, f := range asSlice(v) {
		if m, _ := f.(map[string]any); m != nil {
			out = append(out, mcpStr(m, "name"))
		}
	}

	return out
}

// v2PlanByName reads the plans of an API (raw) and returns the one named.
func v2PlanByName(t *testing.T, id, name string) map[string]any {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis/"+url.PathEscape(id)+"/plans?perPage=100&statuses=STAGING,PUBLISHED,DEPRECATED")
	if status != http.StatusOK {
		t.Fatalf("GET v2 plans %s: %d", id, status)
	}

	var page struct {
		Data []map[string]any `json:"data"`
	}

	_ = json.Unmarshal(body, &page)

	for _, p := range page.Data {
		if mcpStr(p, "name") == name && mcpStr(p, "status") != "CLOSED" {
			return p
		}
	}

	t.Fatalf("no plan %q on %s", name, id)

	return nil
}

func headerFlow(name string) map[string]any {
	return map[string]any{"name": name, "request": []any{map[string]any{"name": "h", "policy": "transform-headers",
		"configuration": map[string]any{"scope": "REQUEST", "addHeaders": []any{map[string]any{"name": "x-dr-e2e", "value": "1"}}}}}}
}

// newFlowsProxy creates a PROXY-mode MCP proxy and deletes it at the end.
func newFlowsProxy(t *testing.T, suffix string, extra ...string) string {
	t.Helper()

	name := runPrefix() + suffix
	created := mcpOK(t, "setup", append([]string{"mcp-proxy", "create", "--name", name, "--context-path", "/" + name,
		"--server-url", "https://example.com/mcp"}, extra...)...)

	id := mcpStr(created, "id")
	if id == "" {
		t.Fatalf("create %s: %v", name, created["status"])
	}

	deleted := false
	mcpCleanup(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(id), &deleted)

	return id
}

// TestMCPProxyFlowsAndAnalyticsSections: the flows and analytics sections
// of an MCP proxy round-trip, re-run as no-ops, and adding or removing a
// policy step needs a confirm token.
func TestMCPProxyFlowsAndAnalyticsSections(t *testing.T) {
	requireWrite(t)

	id := newFlowsProxy(t, "fl1")

	got := mcpOK(t, "flows", "mcp-proxy", "get", id, "--section", "flows")
	got["flows"] = append(asSlice(got["flows"]), headerFlow(runPrefix()+"flow"))
	file := mcpFile(t, "flows.json", got)

	mcpDangerousPlan(t, "flows", "mcp-proxy", "set", id, "--section", "flows", "-f", file)

	if out := mcpConfirm(t, "flows", "mcp-proxy", "set", id, "--section", "flows", "-f", file); out["status"] != "updated" ||
		out["deploymentState"] != "DEPLOYED" {
		t.Fatalf("set flows: %v %v", out["status"], out["deploymentState"])
	}

	if names := flowNames(flowsDef(t, id)["flows"]); len(names) != 1 || names[0] != runPrefix()+"flow" {
		t.Fatalf("stored flows %v", names)
	}

	mcpIdempotent(t, "flows", "mcp-proxy", "set", id, "--section", "flows", "-f", file)

	empty := mcpFile(t, "empty.json", map[string]any{"flows": []any{}})
	mcpDangerousPlan(t, "flows", "mcp-proxy", "set", id, "--section", "flows", "-f", empty)
	mcpConfirm(t, "flows", "mcp-proxy", "set", id, "--section", "flows", "-f", empty)

	if names := flowNames(flowsDef(t, id)["flows"]); len(names) != 0 {
		t.Fatalf("flows after removal %v", names)
	}

	an := mcpFile(t, "an.json", map[string]any{"enabled": true, "tracing": map[string]any{"enabled": true, "verbose": false}})
	if out := mcpOK(t, "flows", "mcp-proxy", "set", id, "--section", "analytics", "-f", an); out["status"] != "updated" {
		t.Fatalf("set analytics: %v", out["status"])
	}

	mcpIdempotent(t, "flows", "mcp-proxy", "set", id, "--section", "analytics", "-f", an)

	if tr, _ := flowsDef(t, id)["analytics"].(map[string]any)["tracing"].(map[string]any); tr["enabled"] != true {
		t.Fatalf("stored analytics %v", flowsDef(t, id)["analytics"])
	}
}

// TestA2AProxyFlowsSection: the flows section round-trips on an A2A proxy;
// adding a policy step needs a confirm token.
func TestA2AProxyFlowsSection(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	created := agentRun(t, "flows", "a2a-proxy", "create", "--name", p+"fla", "--context-path", "/"+p+"fla",
		"--target-url", "https://example.com/.well-known/agent-card.json")
	id := str(created, "id")

	t.Cleanup(func() { agentDeleteProxy(t, id) })

	got := mcpOK(t, "flows", "a2a-proxy", "get", id, "--section", "flows")
	got["flows"] = append(asSlice(got["flows"]), headerFlow(p+"a2a-flow"))
	file := mcpFile(t, "flows.json", got)

	mcpDangerousPlan(t, "flows", "a2a-proxy", "set", id, "--section", "flows", "-f", file)

	if out := mcpConfirm(t, "flows", "a2a-proxy", "set", id, "--section", "flows", "-f", file); out["status"] != "updated" {
		t.Fatalf("set flows: %v", out["status"])
	}

	if names := flowNames(flowsDef(t, id)["flows"]); len(names) != 1 || names[0] != p+"a2a-flow" {
		t.Fatalf("stored flows %v", names)
	}

	mcpIdempotent(t, "flows", "a2a-proxy", "set", id, "--section", "flows", "-f", file)
}

// TestMCPProxyImportAndReimportStoreTheFlows: the import route drops
// api.flows and plan flows; gctl sets them through management v2 and says
// so. A reimport with no API flows removes the stored ones.
func TestMCPProxyImportAndReimportStoreTheFlows(t *testing.T) {
	requireWrite(t)

	src := newFlowsProxy(t, "fl2")
	exp := mcpOK(t, "import", "mcp-proxy", "export", src)

	raw, _ := json.Marshal(exp)
	def := m3bRenamedExport(t, string(raw), runPrefix()+"fl2i")
	api, _ := def["api"].(map[string]any)
	api["flows"] = []any{headerFlow(runPrefix() + "api-flow")}

	plans := asSlice(def["plans"])
	if len(plans) == 0 {
		t.Fatal("the export has no plan")
	}

	plan0, _ := plans[0].(map[string]any)
	plan0["flows"] = []any{headerFlow(runPrefix() + "plan-flow")}
	file := mcpFile(t, "def.json", def)

	out := mcpConfirm(t, "import", "mcp-proxy", "import", "-f", file)
	iid := mcpStr(out, "id")

	deleted := false
	mcpCleanup(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(iid), &deleted)

	if out["status"] != "imported" || out["flowsRepairedVia"] != "management-v2" || mcpLen(out["flowsRepaired"]) != 2 {
		t.Fatalf("import: %v %v %v", out["status"], out["flowsRepairedVia"], out["flowsRepaired"])
	}

	if names := flowNames(flowsDef(t, iid)["flows"]); len(names) != 1 || names[0] != runPrefix()+"api-flow" {
		t.Fatalf("stored API flows %v", names)
	}

	if names := flowNames(v2PlanByName(t, iid, mcpStr(plan0, "name"))["flows"]); len(names) != 1 {
		t.Fatalf("stored plan flows %v", names)
	}

	reexp := mcpOK(t, "import", "mcp-proxy", "export", iid)
	reapi, _ := reexp["api"].(map[string]any)
	reapi["flows"] = []any{}

	if out = mcpConfirm(t, "import", "mcp-proxy", "reimport", iid, "-f", mcpFile(t, "re.json", reexp)); out["status"] != "reimported" {
		t.Fatalf("reimport: %v", out["status"])
	}

	if names := flowNames(flowsDef(t, iid)["flows"]); len(names) != 0 {
		t.Fatalf("API flows after reimport %v", names)
	}
}

// TestJWTPlanKeysAndSelectionRule: JWT keys the AIM routes drop are set
// through management v2.
func TestJWTPlanKeysAndSelectionRule(t *testing.T) {
	requireWrite(t)

	conf := map[string]any{"signature": "RSA_RS256", "publicKeyResolver": "JWKS_URL",
		"resolverParameter": "https://am.example.com/.well-known/jwks.json", "userClaim": "sub", "useSystemProxy": false}
	confFile := mcpFile(t, "jwt.json", conf)

	id := newFlowsProxy(t, "fl3", "--plan-security", "jwt", "--plan-config-file", confFile)

	cfg := func(plan map[string]any) map[string]any {
		sec, _ := plan["security"].(map[string]any)
		c, _ := sec["configuration"].(map[string]any)

		return c
	}

	if c := cfg(v2PlanByName(t, id, "Default")); c["userClaim"] != "sub" || c["useSystemProxy"] != false {
		t.Fatalf("create plan configuration %v", c)
	}

	name := runPrefix() + "jwt"
	out := mcpOK(t, "plan-keys", "plan", "create", "--api", id, "--name", name, "--security", "jwt", "--config-file", confFile,
		"--selection-rule", "{#request.headers['x-dr-e2e'] != null}")
	if out["status"] != "created" || out["repairedVia"] != "management-v2" {
		t.Fatalf("plan create: %v %v", out["status"], out["repairedVia"])
	}

	pid := mcpStr(out, "id")

	stored := v2PlanByName(t, id, name)
	if c := cfg(stored); c["userClaim"] != "sub" || stored["selectionRule"] != "{#request.headers['x-dr-e2e'] != null}" {
		t.Fatalf("plan %v %v", c, stored["selectionRule"])
	}

	conf["userClaim"] = "email"
	changes := mcpFile(t, "changes.json", map[string]any{"security": map[string]any{"type": "JWT", "configuration": conf}})

	if out = mcpConfirm(t, "plan-keys", "plan", "update", "--api", id, pid, "-f", changes); out["status"] != "updated" {
		t.Fatalf("plan update: %v", out["status"])
	}

	if c := cfg(v2PlanByName(t, id, name)); c["userClaim"] != "email" {
		t.Fatalf("plan after update %v", c)
	}
}

// TestFGAOnAProxyModeProxy: FGA on a PROXY-mode proxy writes and removes
// the FGA flows.
func TestFGAOnAProxyModeProxy(t *testing.T) {
	requireWrite(t)

	id := newFlowsProxy(t, "fl4")

	mcpDangerousPlan(t, "fga", "mcp-proxy", "fga", "enable", id)

	out := mcpConfirm(t, "fga", "mcp-proxy", "fga", "enable", id)
	if out["status"] != "fga-enabled" || out["fgaEnabled"] != true || out["via"] != "flows" {
		t.Fatalf("enable: %v %v %v", out["status"], out["fgaEnabled"], out["via"])
	}

	if names := strings.Join(flowNames(flowsDef(t, id)["flows"]), ","); names != "FGA Authorization,FGA Tools List Filter" {
		t.Fatalf("flows after enable %s", names)
	}

	if out = mcpConfirm(t, "fga", "mcp-proxy", "fga", "disable", id); out["fgaEnabled"] != false {
		t.Fatalf("disable: %v", out["fgaEnabled"])
	}

	if names := flowNames(flowsDef(t, id)["flows"]); len(names) != 0 {
		t.Fatalf("flows after disable %v", names)
	}
}
