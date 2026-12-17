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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Capstones X1–X5: the stand-up flow end to end, leaf by leaf, on objects
// named dr-e2e-<runid8>-x<n>…, each created through the CLI under test.
// Teardown is part of each capstone: every object registers its CLI delete
// when it is created, so the deletes run in reverse order whether the
// scenario passes or not, and a delete that fails or leaves the object
// readable is RESTORE-FAILED. Gateway calls go only to this run's
// context paths, through gatewayPost.

// xGatewayKeyHeader is the default API key header of an API_KEY plan.
const xGatewayKeyHeader = "X-Gravitee-Api-Key"

// xTeardown registers the CLI delete (a dangerous leaf: dry run, then the
// token) of the object readable at path.
func xTeardown(t *testing.T, what, path string, args ...string) {
	t.Helper()

	t.Cleanup(func() {
		if st, _ := rawGet(t, path); st == http.StatusNotFound {
			return
		}

		tok := agentToken(t, args...)

		r := runCLI(t, "teardown", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "--confirm", tok, "-o", "json")...)
		if r.Code != 0 {
			t.Errorf("RESTORE-FAILED: %s: delete exit %d (%s)", what, r.Code, errCode(r.Stderr))

			return
		}

		if st, _ := rawGet(t, path); st != http.StatusNotFound {
			t.Errorf("RESTORE-FAILED: %s is still readable (%d)", what, st)
		}
	})
}

// xApplication creates an application with the upstream `gctl apim
// application create` (the stand-up step names it) and registers its
// delete: the server archives an application, so the teardown requires
// status ARCHIVED.
func xApplication(t *testing.T, id, name string) string {
	t.Helper()

	f := writeTemp(t, "app.json", map[string]any{"name": name, "description": "gctl ai e2e capstone; deleted by the run that created it"})

	r := runCLI(t, id, CLIOpts{}, "gctl", "apim", "application", "create", "-f", f, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("%s: apim application create: exit %d (%s)", id, r.Code, errCode(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var app map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &app); err != nil || strOf(app, "id") == "" || strOf(app, "name") != name {
		t.Fatalf("%s: apim application create printed no application", id)
	}

	appID := strOf(app, "id")
	path := v1Base() + "/applications/" + url.PathEscape(appID)

	t.Cleanup(func() {
		if strOf(rawObject(t, path), "status") == "ARCHIVED" {
			return
		}

		if d := runCLI(t, "teardown", CLIOpts{}, "gctl", "apim", "application", "delete", appID, "-o", "json"); d.Code != 0 {
			t.Errorf("RESTORE-FAILED: application: delete exit %d (%s)", d.Code, errCode(d.Stderr))

			return
		}

		if st := strOf(rawObject(t, path), "status"); st != "ARCHIVED" {
			t.Errorf("RESTORE-FAILED: application status %q after delete, want ARCHIVED", st)
		}
	})

	return appID
}

// xPlan creates an API_KEY plan on a proxy (W), re-runs it (no write),
// publishes it (W) and returns its id.
func xPlan(t *testing.T, id, apiID, name, validation string) string {
	t.Helper()

	created := aiOK(t, id, "plan", "create", "--api", apiID, "--name", name, "--security", "api-key", "--validation", validation)
	planID := platformStr(created, "id")

	if platformStr(created, "security") != "API_KEY" || planID == "" {
		t.Fatalf("%s: plan create: security %s", id, platformStr(created, "security"))
	}

	noMutation(t, id, "plan", "create", "--api", apiID, "--name", name, "--security", "api-key", "--validation", validation)

	if p := aiOK(t, id, "plan", "publish", "--api", apiID, planID); platformStr(p, "state") != "PUBLISHED" {
		t.Fatalf("%s: plan publish: state %s", id, platformStr(p, "state"))
	}

	return planID
}

// xRevealKey runs `subscription key reveal -f` (dangerous: refused without
// a token and nothing written, then confirmed) and returns the key from
// the 0600 file. The key is never logged.
func xRevealKey(t *testing.T, id, apiID, subID string) string {
	t.Helper()

	out := filepath.Join(t.TempDir(), "key.txt")
	platformConfirmed(t, id, "subscription", "key", "reveal", "--api", apiID, subID, "-f", out)

	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%s: key file: %v", id, err)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test temp file

	key := strings.TrimSpace(string(data))
	if key == "" {
		t.Fatalf("%s: the key file is empty", id)
	}

	return key
}

// xDoctorPasses runs `ai doctor --check <checks> --api <apiID>` and fails
// when a check fails for that API.
func xDoctorPasses(t *testing.T, id, apiID, checks string) {
	t.Helper()

	r := ai(t, id, "doctor", "--check", checks, "--api", apiID)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	var rep struct {
		Checks []struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			Resource *struct {
				ID string `json:"id"`
			} `json:"resource"`
		} `json:"checks"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &rep); err != nil || len(rep.Checks) == 0 {
		t.Fatalf("%s: doctor printed no report (exit %d)", id, r.Code)
	}

	for _, c := range rep.Checks {
		if c.Status == "fail" && (c.Resource == nil || c.Resource.ID == apiID) {
			t.Fatalf("%s: doctor %s fails for the new API", id, c.ID)
		}
	}

	if r.Code != 0 {
		t.Fatalf("%s: doctor exit %d", id, r.Code)
	}
}

// xGatewayStatus sends one JSON POST to this run's context path and
// returns the status, waiting until the gateway serves the path (not 404)
// after a deploy.
func xGatewayStatus(t *testing.T, ctxPath string, headers map[string]string, body any) int {
	t.Helper()

	var status int

	eventually(t, 60*time.Second, 2*time.Second, func() (bool, string) {
		status, _ = gatewayPost(t, ctxPath, headers, body)

		return status != http.StatusNotFound && status != 0, http.StatusText(status)
	})

	return status
}

// xPathOf returns the path of an exposed gateway URL.
func xPathOf(t *testing.T, raw string) string {
	t.Helper()

	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		t.Fatalf("not a gateway URL: %q", raw)
	}

	return u.Path
}

// auth-profile → custom provider with a declared model → model price → guardrail create + deploy → llm-proxy create →
// guardrail attached with `set --section guardrails` → plan (API_KEY, manual validation) + publish → application →
// subscription create → accept (nothing to send: the management API accepts it on creation) → deploy → doctor AI-DEPLOY-001
// passes for the API → key reveal -f → governed calls: no key 401, the key passes the plan, a prompt the guardrail blocks is
// refused → teardown.
func TestX1_LLMStandUp(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix() + "x1"
	aim := gammaBase + "/modules/aim"

	ap := doc(t, gctlIn(t, "X1", secretValue(t), 0, "auth-profile", "create", "--name", p+"-cred", "--strategy", "BEARER", "--secret-stdin"))
	apID := strOf(ap, "id")
	xTeardown(t, "auth profile", aim+"/auth-profiles/"+url.PathEscape(apID), "auth-profile", "delete", apID)

	prov := doc(t, gctl(t, "X1", 0, "provider", "create", "--name", p+"-prov", "--target-uri", "https://llm.example.com/v1",
		"--model", p+"-m", "--auth-profile", apID))
	pid := strOf(prov, "id")
	xTeardown(t, "provider", aim+"/providers/"+url.PathEscape(pid), "provider", "delete", pid)

	registerModels(t, pid)
	mid := modelID(t, pid, p+"-m")

	gctl(t, "X1", 0, "model", "price", pid, mid, "--input-per-1m", "1.5", "--output-per-1m", "2")

	if got := doc(t, gctl(t, "X1", 0, "provider", "get", pid)); !declarativeHasPrice(got) {
		t.Fatal("X1: the model price does not read back")
	}

	grID := x1Guardrail(t, p)
	appID := xApplication(t, "X1", p+"-app")

	created := doc(t, gctl(t, "X1", 0, "llm-proxy", "create", "--name", p, "--target", "https://llm.example.com/v1", "--model", p+"-m"))
	id := strOf(created, "id")
	xTeardown(t, "LLM proxy", aim+"/llm-proxies/"+url.PathEscape(id), "llm-proxy", "delete", id)

	attach := writeFile(t, "guardrails.json", map[string]any{"request": []any{map[string]any{"guardrailId": grID}}, "response": []any{}})
	gctl(t, "X1", 0, "llm-proxy", "set", id, "--section", "guardrails", "-f", attach)
	assertNoMutation(t, func() { gctl(t, "X1", 0, "llm-proxy", "set", id, "--section", "guardrails", "-f", attach) })

	if g := gctl(t, "X1", 0, "llm-proxy", "get", id, "--section", "guardrails"); !strings.Contains(g.Stdout, grID) {
		t.Fatal("X1: the guardrail is not attached on read-back")
	}

	planID := xPlan(t, "X1", id, p+"-gold", "manual")

	sub := platformConfirmed(t, "X1", "subscription", "create", "--api", id, "--plan", planID, "--application", appID)
	subID := platformStr(sub, "id")

	// The plan validates subscriptions manually, but a subscription the
	// management API creates for an application is accepted on creation
	// Accept then has nothing to send. A PENDING one (a
	// portal request) is accepted here.
	if v := strOf(rawObject(t, v2Base+"/apis/"+url.PathEscape(id)+"/plans/"+url.PathEscape(planID)), "validation"); v != "MANUAL" {
		t.Fatalf("X1: plan validation %q, want MANUAL", v)
	}

	switch status := strOf(rawObject(t, v2Base+"/apis/"+url.PathEscape(id)+"/subscriptions/"+url.PathEscape(subID)), "status"); status {
	case "PENDING":
		if a := aiOK(t, "X1", "subscription", "accept", "--api", id, subID); platformStr(a, "state") != "ACCEPTED" {
			t.Fatalf("X1: accept: state %s", platformStr(a, "state"))
		}
	case "ACCEPTED":
	default:
		t.Fatalf("X1: subscription status %q", status)
	}

	noMutation(t, "X1", "subscription", "accept", "--api", id, subID)

	if dep := doc(t, gctl(t, "X1", 0, "llm-proxy", "deploy", id)); dep["deploymentState"] != "DEPLOYED" {
		t.Fatalf("X1: deploy: %v", dep["deploymentState"])
	}

	// llm-proxy create makes a STOPPED API and deploy keeps it stopped
	// The gateway serves it only once started (dangerous,
	// T3), and a second start sends nothing.
	platformConfirmed(t, "X1", "deployable", "start", id)
	noMutation(t, "X1", "deployable", "start", id)

	if st := strOf(rawObject(t, v2Base+"/apis/"+url.PathEscape(id)), "state"); st != "STARTED" {
		t.Fatalf("X1: v2 state %q after start", st)
	}

	xDoctorPasses(t, "X1", id, "AI-DEPLOY-001")

	key := xRevealKey(t, "X1", id, subID)

	exposed := listOf(rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/entrypoints")["exposedUrls"])
	if len(exposed) == 0 {
		t.Fatal("X1: the proxy exposes no URL")
	}

	x1GovernedCalls(t, strings.TrimRight(xPathOf(t, asString(exposed[0])), "/")+"/chat/completions", key)
}

// x1Guardrail creates a guardrail whose BLOCK rule matches a run marker,
// deploys it (its reach is only this run's proxy) and registers its
// undeploy + delete.
func x1Guardrail(t *testing.T, p string) string {
	t.Helper()

	policies := writeTemp(t, "policies.json", []any{map[string]any{
		"name": "dr-e2e marker", "policy": "guardrail-llm-rule", "enabled": true,
		"configuration": map[string]any{"action": "BLOCK", "pattern": "dr-e2e-blocked-[0-9]{6}"},
	}})

	created := aiOK(t, "X1", "guardrail", "create", "--name", p+"-gr", "--phase", "REQUEST", "--api-type", "llm-proxy", "--policy-file", policies)
	grID := platformStr(created, "id")
	path := gammaBase + "/guardrails/" + url.PathEscape(grID)

	// Registered before its undeploy, so the undeploy runs first.
	xTeardown(t, "guardrail", path, "guardrail", "delete", grID)
	t.Cleanup(func() {
		if st, _ := rawGet(t, path); st == http.StatusNotFound || strOf(rawObject(t, path), "lifecycleState") != "DEPLOYED" {
			return
		}

		if r := runCLI(t, "teardown", CLIOpts{}, "gctl", "ai", "guardrail", "undeploy", grID, "--confirm", agentToken(t, "guardrail", "undeploy", grID), "-o", "json"); r.Code != 0 {
			t.Errorf("RESTORE-FAILED: guardrail undeploy exit %d", r.Code)
		}
	})

	if d := aiOK(t, "X1", "guardrail", "deploy", grID); platformStr(d, "state") != "DEPLOYED" {
		t.Fatalf("X1: guardrail deploy: %s", platformStr(d, "state"))
	}

	return grID
}

// x1GovernedCalls: the started proxy refuses a call without a key
// (401). With the revealed key the plan admits the call: a plain prompt
// reaches the proxy's model routing (no upstream is reachable, so it
// answers model_not_found, never 401/403), and a prompt that matches the
// guardrail's BLOCK rule is refused by the guardrail (guardrail_blocked).
func x1GovernedCalls(t *testing.T, path, key string) {
	t.Helper()

	chat := func(content string) map[string]any {
		return map[string]any{"model": runPrefix() + "x1-m", "messages": []any{map[string]any{"role": "user", "content": content}}}
	}

	if st := xGatewayStatus(t, path, nil, chat("hello")); st != http.StatusUnauthorized {
		t.Fatalf("X1: a call without a key answered %d, want 401", st)
	}

	keyed := map[string]string{xGatewayKeyHeader: key}

	passed := xGatewayStatus(t, path, keyed, chat("hello"))
	_, passedBody := gatewayPost(t, path, keyed, chat("hello"))

	if passed == http.StatusUnauthorized || passed == http.StatusForbidden || xErrorCode(passedBody) == "guardrail_blocked" {
		t.Fatalf("X1: the subscribed key with a plain prompt answered %d %s", passed, xErrorCode(passedBody))
	}

	blocked, blockedBody := gatewayPost(t, path, keyed, chat("please dr-e2e-blocked-123456"))
	t.Logf("X1 gateway: no key 401; keyed %d %s; guardrail match %d %s", passed, xErrorCode(passedBody), blocked, xErrorCode(blockedBody))

	if xErrorCode(blockedBody) != "guardrail_blocked" {
		t.Fatalf("X1: a prompt the guardrail blocks answered %d %s", blocked, xErrorCode(blockedBody))
	}
}

// xErrorCode is error.code of an OpenAI-style error body.
func xErrorCode(body []byte) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}

	_ = json.Unmarshal(body, &e)

	return e.Error.Code
}

// mcp-server import --discover-locally (in-test mcpfake) → mcp-studio
// create → compose (dangerous while FGA is off) → authz entity add +
// policy create (harmless GAPL, on this run's PDP) + deploy → fga enable
// → plan (API_KEY) + publish → application → subscription → deploy →
// doctor AI-DEPLOY-001/002 pass for the studio → governed calls (no key
// 401, the key passes the plan) → teardown.
func TestX2_MCPStandUp(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix() + "x2"
	aim := gammaBase + "/modules/aim"

	up := mcpfake.New(mcpfake.Options{Name: p + "srv", Tools: 2, Prompts: 1})
	defer up.Close()

	srv := mcpOK(t, "X2", "mcp-server", "import", "--url", up.URL+"/mcp", "--discover-locally", "--name", p+"srv")
	sid := mcpStr(srv, "id")

	if sid == "" || !strings.HasPrefix(mcpStr(srv, "name"), p) {
		t.Fatal("X2: mcp-server import returned no run-named server")
	}

	proxy.Register(sid)
	xTeardown(t, "catalog MCP server", aim+"/catalog/mcp-servers/"+url.PathEscape(sid), "mcp-server", "delete", sid)

	var toolIDs []string

	for _, d := range listOf(mcpOK(t, "X2", "mcp-server", "tools", sid, "--all")["data"]) {
		toolIDs = append(toolIDs, strOf(objOf(d), "id"))
	}

	if len(toolIDs) != 2 {
		t.Fatalf("X2: %d tools discovered, want 2", len(toolIDs))
	}

	pdpID, target := runPDP(t, "X2", "x2-pdp")
	_ = pdpID

	entity := p + ".tool"
	if out := authzMustJSON(t, "X2", "ai", "authz", "entity", "add", "--entity-id", entity, "--type", "MCPTool", "--kind", "RESOURCE"); out["status"] != "created" {
		t.Fatalf("X2: entity add: %v", out["status"])
	}

	xTeardown(t, "authz entity", authzBase()+"/entities/"+url.PathEscape(entity), "authz", "entity", "delete", entity)

	pol := authzMustJSON(t, "X2", "ai", "authz", "policy", "create", "--name", p+"-deny", "--type", "MCP", "--text-file", harmlessPolicy(t), "--target", target)
	polID, _ := pol["id"].(string)
	xTeardown(t, "authz policy", authzBase()+"/policies/"+url.PathEscape(polID), "authz", "policy", "delete", polID)

	authzConfirmed(t, "X2", "ai", "authz", "policy", "deploy", polID)
	eventually(t, 30*time.Second, time.Second, func() (bool, string) {
		s, _ := field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(polID)), "status").(string)

		return s == "DEPLOYED", s
	})

	st := mcpOK(t, "X2", "mcp-studio", "create", "--name", p+"st", "--context-path", "/"+p+"st", "--tool", toolIDs[0])
	stID := mcpStr(st, "id")
	xTeardown(t, "MCP studio", aim+"/mcp-proxies/"+url.PathEscape(stID), "mcp-proxy", "delete", stID)

	if out := platformConfirmed(t, "X2", "mcp-studio", "compose", stID, "--add", toolIDs[1]); out["tools"] != float64(2) {
		t.Fatalf("X2: compose read-back: %v tools", out["tools"])
	}

	if fga := mcpOK(t, "X2", "mcp-proxy", "fga", "enable", stID); fga["governed"] != true {
		t.Fatalf("X2: fga enable: governed %v", fga["governed"])
	}

	planID := xPlan(t, "X2", stID, p+"-gold", "auto")
	appID := xApplication(t, "X2", p+"-app")

	sub := aiOK(t, "X2", "subscription", "create", "--api", stID, "--plan", planID, "--application", appID)
	subID := platformStr(sub, "id")

	mcpOK(t, "X2", "mcp-proxy", "deploy", stID)

	if s := strOf(rawObject(t, aim+"/deployable/"+url.PathEscape(stID)+"/general"), "deploymentState"); s != "DEPLOYED" {
		t.Fatalf("X2: deploymentState %q after deploy", s)
	}

	xDoctorPasses(t, "X2", stID, "AI-DEPLOY-001,AI-DEPLOY-002")

	key := xRevealKey(t, "X2", stID, subID)
	mcpPath := "/" + p + "st/mcp"

	if u := mcpStr(rawObject(t, aim+"/mcp-proxies/"+url.PathEscape(stID)), "mcpUrl"); u != "" {
		mcpPath = xPathOf(t, u)
	}

	initialize := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "gctl-e2e", "version": "0"}}}

	if s := xGatewayStatus(t, mcpPath, nil, initialize); s != http.StatusUnauthorized {
		t.Fatalf("X2: a call without a key answered %d, want 401", s)
	}

	// The gateway picks the new plan up when it syncs the last deployment:
	// the key is admitted within the sync window.
	var keyed int

	eventually(t, 60*time.Second, 2*time.Second, func() (bool, string) {
		keyed, _ = gatewayPost(t, mcpPath, map[string]string{xGatewayKeyHeader: key}, initialize)

		return keyed != http.StatusUnauthorized && keyed != http.StatusForbidden && keyed != 0, http.StatusText(keyed)
	})
	t.Logf("X2 gateway: no key 401, keyed initialize %d", keyed)
}

// identity provider create → catalog source create → agent create (+
// its A2A endpoint) → agent identity link → a2a-proxy create --agent →
// plan (API_KEY) + publish → deploy → doctor AI-DEPLOY-001 → governed call
// (no key 401) → teardown. The teardown order matters: the identity is
// unlinked before the agent is deleted, and the source is deleted only
// once its agent is gone (a source delete cascades its agents but leaves a
// linked identity behind, which pins the identity provider: a product
// gap).
func TestX3_A2AAndIdentity(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix() + "x3"
	aim := gammaBase + "/modules/aim"

	idp := agentRun(t, "X3", "identity", "provider", "create", "--name", p+"-idp", "--issuer-url", "https://example.com/"+p)
	idpID := str(idp, "id")
	xTeardown(t, "identity provider", aim+"/catalog/agent-identity-providers/"+url.PathEscape(idpID), "identity", "provider", "delete", idpID)

	def := agentFile(t, "source.yaml", "type: mcp-gateway\nname: "+p+"-src\n")
	src := agentRun(t, "X3", "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def)
	srcID := str(src, "id")

	if str(src, "status") != "created" || !strings.HasPrefix(str(src, "name"), p) {
		t.Fatalf("X3: source create: status %q", str(src, "status"))
	}

	agent := agentRun(t, "X3", "agent", "create", "--source", srcID, "--name", p+"-ag", "--description", "gctl e2e capstone agent")
	agID := str(agent, "id")
	agPath := aim + "/catalog/agents/" + url.PathEscape(agID)

	// The source goes last, and only once its agent is gone.
	t.Cleanup(func() {
		if st, _ := rawGet(t, agPath); st != http.StatusNotFound {
			t.Errorf("RESTORE-FAILED: catalog source kept: its agent is still readable (%d)", st)

			return
		}

		if r := runCLI(t, "teardown", CLIOpts{}, "gctl", "ai", "catalog", "source", "delete", srcID, "--confirm", agentToken(t, "catalog", "source", "delete", srcID), "-o", "json"); r.Code != 0 {
			t.Errorf("RESTORE-FAILED: catalog source delete exit %d", r.Code)
		}
	})
	xTeardown(t, "agent", agPath, "agent", "delete", agID)

	patch := agentFile(t, "patch.yaml", "definition:\n  entrypoints:\n  - protocol: A2A\n    transport: JSONRPC\n    url: https://agents.example.com/"+p+"\n")
	agentRun(t, "X3", "agent", "update", agID, "-f", patch)

	link := agentRun(t, "X3", "agent", "identity", "link", agID, "--provider", idpID, "--client-id", p+"-client")
	if str(link, "status") != "linked" || link["bound"] != true || str(link, "applicationId") == "" {
		t.Fatalf("X3: identity link: status %q bound %v", str(link, "status"), link["bound"])
	}

	// Registered after the agent's delete, so it runs before it.
	t.Cleanup(func() {
		if st, _ := rawGet(t, agPath+"/identity"); st != http.StatusOK {
			return
		}

		if r := runCLI(t, "teardown", CLIOpts{}, "gctl", "ai", "agent", "identity", "unlink", agID, "--confirm", agentToken(t, "agent", "identity", "unlink", agID), "-o", "json"); r.Code != 0 {
			t.Errorf("RESTORE-FAILED: identity unlink exit %d", r.Code)
		}
	})

	if got := agentRun(t, "X3", "agent", "identity", "get", agID); str(got, "clientId") != p+"-client" {
		t.Fatalf("X3: identity get: clientId %q", str(got, "clientId"))
	}

	front := agentRun(t, "X3", "a2a-proxy", "create", "--name", p+"-a2a", "--context-path", "/"+p+"-a2a", "--agent", agID, "--target-url", "https://agents.example.com/"+p)
	a2aID := str(front, "id")
	xTeardown(t, "A2A proxy", aim+"/a2a-proxies/"+url.PathEscape(a2aID), "a2a-proxy", "delete", a2aID)

	xPlan(t, "X3", a2aID, p+"-gold", "auto")

	agentRun(t, "X3", "a2a-proxy", "deploy", a2aID)

	if s := strOf(rawObject(t, aim+"/deployable/"+url.PathEscape(a2aID)+"/general"), "deploymentState"); s != "DEPLOYED" {
		t.Fatalf("X3: deploymentState %q after deploy", s)
	}

	xDoctorPasses(t, "X3", a2aID, "AI-DEPLOY-001")

	msg := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "message/send", "params": map[string]any{
		"message": map[string]any{"role": "user", "messageId": p + "-m1", "parts": []any{map[string]any{"kind": "text", "text": "hello"}}}}}

	if s := xGatewayStatus(t, "/"+p+"-a2a", nil, msg); s != http.StatusUnauthorized {
		t.Fatalf("X3: a call without a key answered %d, want 401", s)
	}
}

// x5PlanReplacesTheSingleton: the dry-run plan is dangerous, replaces the
// edge configuration (PUT, "changes proxy"), carries a token and reports
// the _validate result.
func x5PlanReplacesTheSingleton(t *testing.T, plan map[string]any) {
	t.Helper()

	items := listOf(plan["items"])

	if plan["tier"] != "dangerous" || strOf(plan, "confirmToken") == "" || len(items) == 0 ||
		strOf(objOf(items[0]), "method") != http.MethodPut || strOf(objOf(items[0]), "description") != "changes proxy" {
		t.Fatalf("X5: plan tier %v, %d item(s)", plan["tier"], len(items))
	}

	for _, n := range listOf(plan["notes"]) {
		if strings.Contains(asString(n), "_validate") {
			return
		}
	}

	t.Fatal("X5: the plan does not report the _validate result")
}

// edge api create (W) → edge config apply
// --dry-run with a route to it (only POST _validate reaches the server; the
// configuration is unchanged) → delete the edge API. The edge API is created
// stopped and the route is never saved, so X5 sends no gateway call.
func TestX5_EdgeNonpersist(t *testing.T) {
	requireWrite(t)

	p := runPrefix() + "x5"
	tpl := w1EdgeTemplate(t)

	created, r := w1CLIJSON(t, "X5", "gctl", []int{0}, "ai", "edge", "api", "create", "--name", p, "--context-path", "/"+p, "--agent", tpl)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("X5: edge api create printed no id")
	}

	xTeardown(t, "edge API", v2Base+"/apis/"+url.PathEscape(id), "deployable", "delete", id)

	var plans struct {
		Data []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}

	platformRawJSON(t, v2Base+"/apis/"+url.PathEscape(id)+"/plans", &plans)

	if len(plans.Data) == 0 {
		t.Fatal("X5: the edge API has no plan")
	}

	cfgPath := gammaBase + "/modules/edge/configuration"
	before := w1Fingerprint(t, cfgPath)

	get := runCLI(t, "X5", CLIOpts{}, "gctl", "ai", "edge", "config", "get", "-o", "json")
	if get.Code != 0 {
		t.Fatalf("X5: edge config get exit %d", get.Code)
	}

	var cfg map[string]any
	if err := json.Unmarshal([]byte(get.Stdout), &cfg); err != nil {
		t.Fatal("X5: edge config get is not JSON")
	}

	px := objOf(cfg["proxy"])
	if px == nil {
		px = map[string]any{"dnsDomains": []any{}, "routes": []any{}}
	}

	px["apps"] = append(listOf(px["apps"]), map[string]any{
		"name": p, "domains": []any{map[string]any{"name": p + ".example.com"}}, "format": "anthropic-messages", "vendor": "anthropic",
		"routes": []any{map[string]any{"path": "/v1/messages", "apiPath": "/" + p, "apiId": id, "planId": plans.Data[0].ID}},
	})
	cfg["proxy"] = px

	marks := len(requestsOf(t))

	res := runCLI(t, "X5", CLIOpts{}, "gctl", "ai", "edge", "config", "apply", "-f", writeTemp(t, "edge.json", cfg), "--dry-run", "-o", "json")
	assertNoSecrets(t, res.Stdout, res.Stderr)

	// The route passes validation (exit 0): the plan replaces the
	// singleton (dangerous, with a token that this run never uses).
	if res.Code != 0 {
		t.Fatalf("X5: edge config apply --dry-run exit %d (%s)", res.Code, errCode(res.Stderr))
	}

	x5PlanReplacesTheSingleton(t, doc(t, res))

	validated := 0

	for _, rec := range requestsOf(t)[marks:] {
		if rec.Method == http.MethodGet {
			continue
		}

		if rec.Method != http.MethodPost || !strings.HasSuffix(rec.Path, "/configuration/_validate") || rec.Blocked {
			t.Fatalf("X5: the dry run sent %s %s", rec.Method, rec.Path)
		}

		validated++
	}

	if validated != 1 {
		t.Fatalf("X5: %d _validate call(s), want 1", validated)
	}

	if w1Fingerprint(t, cfgPath) != before {
		t.Fatal("X5: the edge configuration changed during a dry run")
	}

	w1NoBlocked(t)
}

// x4Extra are the X2-side documents of the X4 bundle and the reconcile
// kinds X1 makes imperatively: this run's PDP, a tool entity (no targets:
// the default engine, as `authz entity add` in A2b.2), an MCP proxy (PROXY
// mode: a STUDIO needs a CatalogMcpServer, which the server discovers from
// its upstream before persisting; that outbound call is not in the
// approved set), the guardrail and a workflow tool. NAME is this
// bundle's name.
const x4Extra = `apiVersion: gravitee.io/v1alpha1
kind: AuthzPdp
metadata: {name: NAME-pdp}
spec: {hrid: NAME-pdp, name: NAME-pdp, targetPdpId: NAME-pdp}
---
apiVersion: gravitee.io/v1alpha1
kind: AuthzEntity
metadata: {name: NAME-tool}
spec: {hrid: NAME-tool, entityId: NAME.tool, kind: RESOURCE, entityType: MCPTool}
---
apiVersion: gravitee.io/v1alpha1
kind: McpProxy
metadata: {name: NAME-mcp}
spec:
  hrid: NAME-mcp
  entityId: mcp-proxy.NAME-mcp
  name: NAME-mcp
  contextPath: /NAME-mcp
  mode: PROXY
  proxy: {serverUrl: "https://mcp.example.com/mcp"}
  plans:
    - name: NAME-mcp-plan
      security: {type: API_KEY, source: HEADER}
---
apiVersion: gctl.gravitee.io/v1alpha1
kind: Guardrail
metadata: {name: NAME-gr}
spec:
  name: NAME-gr
  description: gctl e2e capstone
  phase: REQUEST
  apiTypes: [llm-proxy]
  resources: []
  policies:
    - name: dr-e2e marker
      policy: guardrail-llm-rule
      enabled: true
      configuration: {action: BLOCK, pattern: "dr-e2e-never-matches-[0-9]{12}"}
---
apiVersion: gctl.gravitee.io/v1alpha1
kind: WorkflowTool
metadata: {name: NAME-wf}
spec:
  name: NAME-wf
  description: gctl e2e capstone
  draftArazzo: |
    arazzo: 1.1.0
    info: {title: NAME-wf, version: 0.1.0}
    sourceDescriptions: [{name: src, url: "apim://api/NAME-none", type: openapi}]
    workflows: [{workflowId: wf, steps: [{stepId: s1, operationId: $sourceDescriptions.src.getThing}]}]
`

// x4Policy is the harmless GAPL policy of X2 as an AuthzPolicy. The
// Automation API deploys a policy on every apply and its targets must name
// a registered PDP gateway scope (a run PDP has none: "names no PDP
// gateway"), so the only target is the shared default engine. It is proved
// by the server dry run only, never applied (decision: default
// taken).
const x4Policy = `apiVersion: gravitee.io/v1alpha1
kind: AuthzPolicy
metadata: {name: NAME-deny}
spec:
  hrid: NAME-deny
  entityId: policy.NAME-deny
  name: NAME-deny
  policyType: MCP
  targets: [default]
  policyText: |
    forbid(principal == User::"PREFIXnobody", action, resource == MCPTool::"PREFIXnone.tool");
`

// x4Docs is the number of documents of the X4 bundle: llm-proxy template
// (3), provider template (2) and x4Extra (5).
const x4Docs = 10

// the X1 and X2 objects as one directory, scaffolded with bundle init
// (llm-proxy and provider templates) plus the authz, MCP proxy, guardrail
// and workflow tool documents → diff (exit 10, reads only) → apply without
// a token is refused (dangerous: AuthzPdp) → --dry-run → apply with its
// token → read back; the AuthzPolicy passes the server dry run → re-apply
// makes zero writes → diff exit 0 → delete -f → gone (the application
// archived).
func TestX4_BundleOfX1AndX2(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	name := runPrefix() + "x4"
	dir := declarativeBundle(t, "X4", "llm-proxy", name)

	if r := runCLI(t, "X4", CLIOpts{}, "gctl", "ai", "bundle", "init", "--template", "provider", "--name", name, "-f", dir, "-o", "json"); r.Code != 0 {
		t.Fatalf("X4: bundle init provider exit %d", r.Code)
	}

	repl := strings.NewReplacer("NAME", name, "PREFIX", runPrefix())
	if err := os.WriteFile(filepath.Join(dir, "50-x2.yaml"), []byte(repl.Replace(x4Extra)), 0o600); err != nil {
		t.Fatal(err)
	}

	policy := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policy, []byte(repl.Replace(x4Policy)), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{"LLM_API_TOKEN": "synthetic-e2e-token-" + runID}
	cli := func(args ...string) Result {
		return runCLI(t, "X4", CLIOpts{Env: env}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
	}

	t.Cleanup(func() { declarativeCleanupReconcile(t, dir, env) })

	if d := cli("diff", "-f", dir, "--exit-code"); d.Code != 10 || declarativeResult(t, d).Summary.Create != x4Docs || len(declarativeWrites(t)) != 0 {
		t.Fatalf("X4: diff exit %d, %d write(s)", d.Code, len(declarativeWrites(t)))
	}

	if r := cli("apply", "-f", dir); r.Code != 2 || len(declarativeWrites(t)) != 0 {
		t.Fatalf("X4: apply of a dangerous plan without a token: exit %d, %d write(s)", r.Code, len(declarativeWrites(t)))
	}

	dry := cli("apply", "-f", dir, "--dry-run")
	if dry.Code != 0 {
		for _, it := range declarativeResult(t, dry).Items {
			if len(it.Findings.Severe) > 0 {
				t.Logf("X4 severe %s/%s: %v", it.Kind, it.Hrid, it.Findings.Severe)
			}
		}

		t.Fatalf("X4: apply --dry-run exit %d (%s)", dry.Code, errCode(dry.Stderr))
	}

	for _, w := range declarativeWrites(t) {
		if !strings.Contains(w.Query, "dryRun=true") {
			t.Fatalf("X4: the dry run sent %s %s", w.Method, w.Path)
		}
	}

	res := declarativeResult(t, dry)
	if res.Tier != "dangerous" || res.Plan == nil || res.Plan.ConfirmToken == "" {
		t.Fatalf("X4: dry-run tier %q", res.Tier)
	}

	applied := cli("apply", "-f", dir, "--confirm", res.Plan.ConfirmToken)
	assertNoSecrets(t, applied.Stdout, applied.Stderr)

	if out := declarativeResult(t, applied); applied.Code != 0 || out.Summary.Create != x4Docs || out.Summary.Failed != 0 {
		for _, it := range out.Items {
			t.Logf("X4 item %s/%s %s %s", it.Kind, it.Hrid, it.Action, it.Status)
		}

		t.Fatalf("X4: apply exit %d (%s), summary %+v", applied.Code, errCode(applied.Stderr), out.Summary)
	}

	x4ReadBack(t, name)
	x4PolicyServerDryRun(t, cli, policy, name)

	mark := len(declarativeWrites(t))
	if r := cli("apply", "-f", dir); r.Code != 0 || declarativeResult(t, r).Summary.Noop != x4Docs || len(declarativeWrites(t)) != mark {
		t.Fatalf("X4: re-apply exit %d, %d write(s)", r.Code, len(declarativeWrites(t))-mark)
	}

	if d := cli("diff", "-f", dir, "--exit-code"); d.Code != 0 {
		t.Fatalf("X4: diff after apply exit %d", d.Code)
	}

	ddry := cli("delete", "-f", dir, "--dry-run")
	del := cli("delete", "-f", dir, "--confirm", declarativeTokenRE.FindString(ddry.Stdout))

	if out := declarativeResult(t, del); del.Code != 0 || out.Summary.Delete != x4Docs || out.Items[0].Kind != "Subscription" {
		t.Fatalf("X4: delete exit %d, summary %+v", del.Code, out.Summary)
	}

	for _, p := range []string{"/apis/" + name + "-llm", "/aim/mcp-proxies/" + name + "-mcp", "/authz/entities/" + name + "-tool", "/authz/pdps/" + name + "-pdp"} {
		if s := declarativeRawStatus(t, autoBase+p); s != http.StatusNotFound {
			t.Fatalf("X4: GET %s after delete: %d", p, s)
		}
	}

	if st := declarativeAppStatus(t, name+"-app"); st != "ARCHIVED" {
		t.Fatalf("X4: application status %q, want ARCHIVED", st)
	}

	declarativeNoBlocked(t)
}

// x4PolicyServerDryRun: `diff --server` of the AuthzPolicy runs the server
// dry run only (PUT ?dryRun=true), which accepts it (no severe finding), and
// the policy is not created.
func x4PolicyServerDryRun(t *testing.T, cli func(args ...string) Result, policy, name string) {
	t.Helper()

	mark := len(declarativeWrites(t))

	d := cli("diff", "-f", policy, "--server", "--exit-code")
	if res := declarativeResult(t, d); d.Code != 10 || res.Summary.Create != 1 || res.Summary.Severe != 0 {
		t.Fatalf("X4: diff --server of the policy: exit %d, summary %+v", d.Code, res.Summary)
	}

	for _, w := range declarativeWrites(t)[mark:] {
		if w.Method != http.MethodPut || !strings.Contains(w.Query, "dryRun=true") {
			t.Fatalf("X4: diff --server sent %s %s", w.Method, w.Path)
		}
	}

	if s := declarativeRawStatus(t, autoBase+"/authz/policies/"+name+"-deny"); s != http.StatusNotFound {
		t.Fatalf("X4: the policy exists after a dry run (%d)", s)
	}
}

// x4ReadBack: each applied object reads back through its owner's route.
func x4ReadBack(t *testing.T, name string) {
	t.Helper()

	for _, p := range []string{"/applications/" + name + "-app", "/apis/" + name + "-llm", "/apis/" + name + "-llm/subscriptions/" + name + "-sub",
		"/aim/mcp-proxies/" + name + "-mcp", "/authz/pdps/" + name + "-pdp", "/authz/entities/" + name + "-tool"} {
		if s := declarativeRawStatus(t, autoBase+p); s != http.StatusOK {
			t.Fatalf("X4: GET %s: %d", p, s)
		}
	}

	if declarativeFindBy(t, gammaBase+"/modules/aim/providers", "slug", name+"-provider") == nil ||
		declarativeFindBy(t, gammaBase+"/guardrails", "name", name+"-gr") == nil ||
		declarativeFindBy(t, gammaBase+"/modules/aim/workflow-tools", "name", name+"-wf") == nil {
		t.Fatal("X4: a reconcile object is not listed")
	}
}
