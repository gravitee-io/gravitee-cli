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
	"slices"
	"strconv"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// WP3 live e2e (07 §7.4, M3b.*; 06 §7.3, M3.*). Every object is named
// dr-e2e-<runid8>-…, created through the CLI under test and deleted by the
// same test (the run's sweeper is the backstop). Secrets used here are
// synthetic and never real credentials.

// wp3Run runs `gctl ai …` with -o json.
func wp3Run(t *testing.T, id string, args ...string) Result {
	t.Helper()

	return runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
}

// wp3OK runs and requires exit 0; it returns the decoded stdout.
func wp3OK(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	r := wp3Run(t, id, args...)
	if r.Code != 0 {
		first, _, _ := strings.Cut(r.Stderr, "\n")
		t.Fatalf("%s %v: exit %d: %.300s", id, args[:min(len(args), 3)], r.Code, first)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	m := map[string]any{}
	_ = json.Unmarshal([]byte(r.Stdout), &m)

	return m
}

// wp3Confirm runs a write with --dry-run, then again with its confirm token.
func wp3Confirm(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	plan := wp3OK(t, id, append(args, "--dry-run")...)

	token, _ := plan["confirmToken"].(string)
	if token == "" {
		t.Fatalf("%s: the dry run printed no confirm token", id)
	}

	return wp3OK(t, id, append(args, "--confirm", token)...)
}

// wp3Writes counts this test's forwarded non-GET requests from index from.
func wp3Writes(t *testing.T, from int) (int, int) {
	t.Helper()

	recs := requestsOf(t)
	n := 0

	for _, r := range recs[min(from, len(recs)):] {
		if r.Method != http.MethodGet && !r.Blocked {
			n++
		}
	}

	return n, len(recs)
}

// wp3Idempotent reruns a write and requires zero forwarded writes and an
// "unchanged" result (07 §7.4: an idempotent second run makes no PUT).
func wp3Idempotent(t *testing.T, id string, args ...string) {
	t.Helper()

	_, mark := wp3Writes(t, 0)

	out := wp3OK(t, id, args...)
	if out["status"] != "unchanged" {
		t.Fatalf("%s second run: status %v, want unchanged", id, out["status"])
	}

	if n, _ := wp3Writes(t, mark); n != 0 {
		t.Fatalf("%s second run forwarded %d write(s), want 0", id, n)
	}
}

func wp3File(t *testing.T, name string, v any) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func wp3Str(m map[string]any, k string) string {
	s, _ := m[k].(string)

	return s
}

func wp3Len(v any) int {
	a, _ := v.([]any)

	return len(a)
}

func wp3Synthetic(tag string) string {
	return "dr-e2e-synthetic-" + runID + "-" + tag + "-0000000000"
}

// wp3Gone requires a raw GET to answer 404.
func wp3Gone(t *testing.T, path string) {
	t.Helper()

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("GET after delete: %d, want 404", status)
	}
}

// wp3Cleanup registers a best-effort raw DELETE for objects a failing test
// leaves behind (only this run's ids pass the fence).
func wp3Cleanup(t *testing.T, path string, done *bool) {
	t.Cleanup(func() {
		if !*done {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})
}

// m3b1ImportDryRunSendsNothing (review V-02 / SEC-WP3-03): discovery runs
// only after confirmation, so a dry run sends no write to the control plane
// (no _discover) and nothing to the upstream, in both discovery modes. Its
// only requests are reads (the source list that proves --name is free).
func m3b1ImportDryRunSendsNothing(t *testing.T, up *mcpfake.Server) {
	t.Helper()

	for _, local := range []bool{false, true} {
		args := []string{"mcp-server", "import", "--url", up.URL + "/mcp", "--name", runPrefix() + "srv", "--dry-run"}
		if local {
			args = append(args, "--discover-locally")
		}

		_, mark := wp3Writes(t, 0)
		plan := wp3OK(t, "M3b.1", args...)

		if n, total := wp3Writes(t, mark); n != 0 || len(up.Methods()) != 0 || plan["kind"] != "Plan" {
			t.Fatalf("import --dry-run (local %t): %d write(s), %d request(s), %d upstream call(s)", local, n, total-mark, len(up.Methods()))
		}
	}
}

// M3b.1 + M3b.3: catalog an MCP server discovered locally from an in-test
// upstream (no PAT may reach it), work its tools, stand a studio up on it,
// then tear everything down.
func TestM3b1_ServerFromLocalDiscoveryAndStudioStandUp(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	up := mcpfake.New(mcpfake.Options{Name: p + "srv", Tools: 2, Prompts: 1})
	defer up.Close()

	m3b1ImportDryRunSendsNothing(t, up)

	srv := wp3OK(t, "M3b.1", "mcp-server", "import", "--url", up.URL+"/mcp", "--discover-locally", "--name", p+"srv")
	sid := wp3Str(srv, "id")

	if sid == "" || srv["toolCount"] != float64(2) || !strings.HasPrefix(wp3Str(srv, "name"), p) {
		t.Fatalf("import result: id set %v, toolCount %v", sid != "", srv["toolCount"])
	}

	// The import answers {server:{id}}, so the fence learns the server id here
	// (its name carries this run's prefix, checked above).
	proxy.Register(sid)

	deleted := false
	wp3Cleanup(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid), &deleted)

	for _, h := range up.AuthorizationHeaders() {
		if liveToken != "" && strings.Contains(h, liveToken) {
			t.Fatal("the local discovery sent the Gravitee PAT to the upstream")
		}
	}

	if n := len(up.AuthorizationHeaders()); n != 0 {
		t.Fatalf("the upstream received %d Authorization header(s), want 0", n)
	}

	m3b1ServerImportRerun(t, up.URL+"/mcp", sid, wp3Str(srv, "sourceId"), p+"srv")

	tools := wp3OK(t, "M3b.1", "mcp-server", "tools", sid, "--all")
	sandwich(t, func() string {
		_, b := rawGet(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid)+"/tools?page=1&perPage=1")
		var pg struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.Pagination.TotalCount)
	}, func() string {
		out := wp3OK(t, "M3b.1", "mcp-server", "tools", sid, "--all")
		pg, _ := out["pagination"].(map[string]any)

		total, _ := pg["totalCount"].(float64)

		return strconv.Itoa(int(total))
	})

	data, _ := tools["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("tools: %d, want 2", len(data))
	}

	toolIDs := []string{}
	for _, d := range data {
		m, _ := d.(map[string]any)
		toolIDs = append(toolIDs, wp3Str(m, "id"))
	}

	// A third tool by hand: add → update → idempotent update → delete (D).
	def := wp3File(t, "tool.json", map[string]any{"name": p + "t3", "description": "third", "inputSchema": map[string]any{"type": "object"}})
	t3 := wp3Str(wp3OK(t, "M3b.1", "mcp-server", "tool", "add", sid, "-f", def), "id")

	// tool get: the added tool reads back by id (completion gap: no live
	// exit-0 evidence before).
	if got := wp3OK(t, "M3b.1", "mcp-server", "tool", "get", sid, t3); wp3Str(got, "id") != t3 || !strings.Contains(fmtJSON(got), p+"t3") {
		t.Fatalf("tool get: id %q", wp3Str(got, "id"))
	}

	m3b1ToolAddReadBackAndRerun(t, sid, t3, def, p+"t3")

	patch := wp3File(t, "patch.json", map[string]any{"description": "third, updated"})

	if out := wp3OK(t, "M3b.1", "mcp-server", "tool", "update", sid, t3, "-f", patch); out["status"] != "updated" {
		t.Fatalf("tool update: %v", out["status"])
	}

	wp3Idempotent(t, "M3b.1", "mcp-server", "tool", "update", sid, t3, "-f", patch)
	m3b1ToolRenameRefused(t, sid, t3)

	if r := wp3Run(t, "M3b.1", "mcp-server", "tool", "delete", sid, t3); r.Code != 2 {
		t.Fatalf("tool delete without a token: exit %d, want 2", r.Code)
	}

	wp3Confirm(t, "M3b.1", "mcp-server", "tool", "delete", sid, t3)
	wp3Gone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid)+"/tools/"+url.PathEscape(t3))
	m3b1DeletedToolRerun(t, sid, t3)
	m3b1ServerReads(t, sid)

	m3b1OutboundChecks(t, sid, wp3Str(srv, "sourceId"))

	// Export (redacted) → import-entry under a new name (rerun, replacement,
	// foreign entityId) → delete it.
	eid, esrc := m3b1ImportEntry(t, wp3OK(t, "M3b.1", "mcp-server", "export", sid), sid)

	m3b1ForeignTool(t, eid, sid, toolIDs[0])
	m3b1ServerUpdateChecks(t, sid, eid)
	wp3Confirm(t, "M3b.1", "mcp-server", "delete", eid)
	wp3Gone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(eid))
	wp3Gone(t, aim+"/catalog/sources/"+url.PathEscape(esrc))

	m3b1ImportEntryByAIMSlug(t, wp3OK(t, "M3b.1", "mcp-server", "export", sid))

	// M3b.3 on this server.
	m3b3StudioStandUp(t, sid, toolIDs)

	m3b1DeleteServer(t, sid, wp3Str(srv, "sourceId"))
	deleted = true

	_, b := rawGet(t, aim+"/catalog/items?kind=mcp-tool&perPage=200&q="+url.QueryEscape(p))
	if strings.Contains(string(b), p+"srv") {
		t.Fatal("catalog items of the deleted server remain")
	}
}

// m3b1OutboundChecks: the control plane cannot reach the in-test upstream
// (it listens on this machine's loopback), so resync and test-connection
// contact it and fail with exit 7 and change nothing. Server-side discovery
// (POST sources/_discover, an outbound call to any URL) is not in the
// approved non-persisting set, so import without --discover-locally is
// unit-tested only.
func m3b1OutboundChecks(t *testing.T, sid, sourceID string) {
	t.Helper()

	// resync is dangerous (spike WP3-COMPL-11): no write without a token.
	wp3Refused(t, "M3b.1", 2, "mcp-server", "resync", sid)

	plan := wp3OK(t, "M3b.1", "mcp-server", "resync", sid, "--dry-run")
	token, _ := plan["confirmToken"].(string)

	_, mark := wp3Writes(t, 0)

	if r := wp3Run(t, "M3b.1", "mcp-server", "resync", sid, "--confirm", token); r.Code != 7 {
		t.Fatalf("resync of an unreachable upstream: exit %d, want 7", r.Code)
	}

	if r := wp3Run(t, "M3b.1", "mcp-server", "test-connection", "--source", sourceID); r.Code != 7 {
		t.Fatalf("test-connection of an unreachable upstream: exit %d, want 7", r.Code)
	}

	if n, _ := wp3Writes(t, mark); n != 2 {
		t.Fatalf("failed outbound checks forwarded %d write(s), want 2 (resync, test)", n)
	}

	if tools := wp3OK(t, "M3b.1", "mcp-server", "tools", sid); wp3Len(tools["data"]) != 2 {
		t.Fatal("a failed resync changed the tools")
	}
}

func m3bProxyBody(name string) []string {
	return []string{"mcp-proxy", "create", "--name", name, "--context-path", "/" + name, "--server-url", "https://example.com/mcp"}
}

// M3b.2 + M3b.4: a PROXY-mode proxy through its whole life, then export →
// import (dry run first) → reimport → delete.
func TestM3b2_ProxyLifecycleAndM3b4_ExportImport(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	name := p + "1"

	created := wp3OK(t, "M3b.2", m3bProxyBody(name)...)
	id := wp3Str(created, "id")

	if id == "" || created["mode"] != "PROXY" {
		t.Fatalf("create: %v", created["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(id), &deleted)

	if r := wp3Run(t, "M3b.2", m3bProxyBody(name)...); r.Code != 6 {
		t.Fatalf("second create: exit %d, want 6 (context path taken)", r.Code)
	}

	wp3OK(t, "M3b.2", "mcp-proxy", "get", id)

	ep := wp3File(t, "ep.json", map[string]any{"contextPath": "/" + name + "-b"})
	if out := wp3OK(t, "M3b.2", "mcp-proxy", "set", id, "--section", "entrypoints", "-f", ep); out["status"] != "updated" {
		t.Fatalf("set entrypoints: %v", out["status"])
	}

	wp3Idempotent(t, "M3b.2", "mcp-proxy", "set", id, "--section", "entrypoints", "-f", ep)

	if got := wp3OK(t, "M3b.2", "mcp-proxy", "get", id); got["contextPath"] != "/"+name+"-b" {
		t.Fatalf("get after set entrypoints: %v", got["contextPath"])
	}

	m3b2ProtocolVersions(t, id)
	m3b2HumanApproval(t, id)

	m3b2ConnectionAuthTypes(t, id)

	secret := wp3Synthetic("conn")
	conn := wp3File(t, "conn.json", map[string]any{"upstreamAuth": map[string]any{"type": "bearer", "token": secret}})

	// V-WP3R1-06: set-connection is dangerous; without a token it is exit 2
	// and nothing is written.
	wp3DangerousPlan(t, "M3b.2", "mcp-proxy", "set-connection", id, "-f", conn)

	if out := wp3Confirm(t, "M3b.2", "mcp-proxy", "set-connection", id, "-f", conn); out["upstreamAuthType"] != "bearer" {
		t.Fatalf("set-connection: %v", out["status"])
	}

	if r := wp3Run(t, "M3b.2", "mcp-proxy", "get", id); r.Code != 0 || strings.Contains(r.Stdout, secret) || !strings.Contains(r.Stdout, "********") {
		t.Fatal("get after set-connection does not show the credential masked")
	}

	if out := wp3OK(t, "M3b.2", "mcp-proxy", "deploy", id); out["status"] != "unchanged" && out["status"] != "deployed" {
		t.Fatalf("deploy: %v", out["status"])
	}

	if out := wp3OK(t, "M3b.2", "mcp-proxy", "deploy", id, "--force"); out["deploymentState"] != "DEPLOYED" {
		t.Fatalf("deploy --force: %v", out["deploymentState"])
	}

	_, g := rawGet(t, aim+"/deployable/"+url.PathEscape(id)+"/general")
	if !strings.Contains(string(g), `"DEPLOYED"`) {
		t.Fatal("raw deployable general is not DEPLOYED")
	}

	m3b2Duplicate(t, id, name)
	m3b4ExportImport(t, id, secret)
	m3b2CreateWithUpstreamAuth(t)
	m3bKeylessEscalations(t)

	// V-WP3R1-06: delete is dangerous; without a token it is exit 2 and
	// nothing is written.
	wp3DangerousPlan(t, "M3b.2", "mcp-proxy", "delete", id)

	wp3Confirm(t, "M3b.2", "mcp-proxy", "delete", id)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(id))
	wp3Gone(t, v2Base+"/apis/"+url.PathEscape(id))

	if r := wp3Run(t, "M3.4", "mcp-proxy", "get", id); r.Code != 5 {
		t.Fatalf("get after delete: exit %d, want 5", r.Code)
	}
}

// fmtJSON renders a decoded document for a substring check.
func fmtJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// m3b2ConnectionAuthTypes (O-8): every upstream auth type of a PROXY
// connection other than bearer, live. api-key and basic read back by type
// with the secret masked; none and passthrough read back as none (AIM stores
// no upstreamAuth for either on a proxy, spike 9013794b); elicitation-oauth
// is refused by the server for a proxy (400 data.invalid, product_gaps) and
// changes nothing. --no-deploy keeps the gateway out of it; the bearer step
// that follows redeploys.
func m3b2ConnectionAuthTypes(t *testing.T, id string) {
	t.Helper()

	cases := []struct {
		auth map[string]any
		want string
	}{
		{map[string]any{"type": "api-key", "apiKeyHeader": "X-Api-Key", "apiKey": wp3Synthetic("apikey")}, "api-key"},
		{map[string]any{"type": "basic", "username": "dr-e2e-user", "password": wp3Synthetic("basic")}, "basic"},
		{map[string]any{"type": "passthrough"}, "none"},
		{map[string]any{"type": "none"}, "none"},
	}

	for _, c := range cases {
		conn := wp3File(t, "conn-"+c.want+".json", map[string]any{"upstreamAuth": c.auth})

		out := wp3Confirm(t, "M3b.2", "mcp-proxy", "set-connection", id, "-f", conn, "--no-deploy")
		if out["upstreamAuthType"] != c.want || out["status"] != "connection-updated" {
			t.Fatalf("set-connection %v: %v / %v", c.auth["type"], out["status"], out["upstreamAuthType"])
		}

		r := wp3Run(t, "M3b.2", "mcp-proxy", "get", id)
		if r.Code != 0 || strings.Contains(r.Stdout, "dr-e2e-synthetic-") {
			t.Fatalf("get after set-connection %v: exit %d or a credential is not masked", c.auth["type"], r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	oauth := wp3File(t, "conn-oauth.json", map[string]any{"upstreamAuth": map[string]any{"type": "elicitation-oauth",
		"authorizeUrl": "https://example.com/oauth/authorize", "tokenUrl": "https://example.com/oauth/token",
		"clientId": "dr-e2e-client", "clientSecret": wp3Synthetic("oauth"), "scopes": []string{"read"}}})
	plan := wp3OK(t, "M3b.2", "mcp-proxy", "set-connection", id, "-f", oauth, "--no-deploy", "--dry-run")

	token, _ := plan["confirmToken"].(string)
	if r := wp3Run(t, "M3b.2", "mcp-proxy", "set-connection", id, "-f", oauth, "--no-deploy", "--confirm", token); r.Code != 7 {
		t.Fatalf("set-connection elicitation-oauth on a proxy: exit %d, want 7 (server 400 data.invalid)", r.Code)
	}

	if got := wp3OK(t, "M3b.2", "mcp-proxy", "get", id); strings.Contains(fmtJSON(got), "elicitation-oauth") {
		t.Fatal("a refused elicitation-oauth connection was stored")
	}
}

// m3b2CreateWithUpstreamAuth (O-8): create with --upstream-auth-file of
// type api-key (not deployed) → the credential reads back masked → delete;
// elicitation-oauth is refused at create and leaves no proxy.
func m3b2CreateWithUpstreamAuth(t *testing.T) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	name := p + "auth"
	auth := wp3File(t, "create-auth.json", map[string]any{"type": "api-key", "apiKeyHeader": "X-Api-Key", "apiKey": wp3Synthetic("create")})

	created := wp3OK(t, "M3b.2", append(m3bProxyBody(name), "--upstream-auth-file", auth, "--no-deploy")...)

	id := wp3Str(created, "id")
	if id == "" {
		t.Fatalf("create with an api-key upstream auth: %v", created["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(id), &deleted)

	r := wp3Run(t, "M3b.2", "mcp-proxy", "get", id)
	if r.Code != 0 || strings.Contains(r.Stdout, "dr-e2e-synthetic-") || !strings.Contains(r.Stdout, `"api-key"`) {
		t.Fatal("get after create does not show the api-key credential masked")
	}

	wp3Confirm(t, "M3b.2", "mcp-proxy", "delete", id)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(id))

	oauth := wp3File(t, "create-oauth.json", map[string]any{"type": "elicitation-oauth", "authorizeUrl": "https://example.com/a",
		"tokenUrl": "https://example.com/t", "clientId": "dr-e2e-client", "clientSecret": wp3Synthetic("coauth")})
	if r := wp3Run(t, "M3b.2", append(m3bProxyBody(p+"oauth"), "--upstream-auth-file", oauth, "--no-deploy")...); r.Code != 7 {
		t.Fatalf("create with elicitation-oauth: exit %d, want 7 (server 400 data.invalid)", r.Code)
	}

	if _, b := rawGet(t, aim+"/mcp-proxies?page=0&perPage=50&q="+url.QueryEscape(p+"oauth")); strings.Contains(string(b), p+"oauth") {
		t.Fatal("a refused elicitation-oauth create left a proxy")
	}
}

func m3b4ExportImport(t *testing.T, id, secret string) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	r := runCLI(t, "M3b.4", CLIOpts{}, "gctl", "ai", "mcp-proxy", "export", id, "-o", "json")
	if r.Code != 0 || strings.Contains(r.Stdout, secret) {
		t.Fatalf("export: exit %d or the credential is not redacted", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	masked := filepath.Join(t.TempDir(), "masked.json")
	if err := os.WriteFile(masked, []byte(r.Stdout), 0o600); err != nil {
		t.Fatal(err)
	}

	if refused := wp3Run(t, "M3b.4", "mcp-proxy", "import", "-f", masked); refused.Code != 2 {
		t.Fatalf("import of a masked export: exit %d, want 2", refused.Code)
	}

	// Re-supply the secret, rename and move the copy.
	name := p + "imp"
	def := strings.ReplaceAll(r.Stdout, "********", secret)

	var env map[string]any
	if err := json.Unmarshal([]byte(def), &env); err != nil {
		t.Fatal("export is not JSON")
	}

	api, _ := env["api"].(map[string]any)
	api["name"] = name
	delete(api, "id")

	if ls, ok := api["listeners"].([]any); ok && len(ls) > 0 {
		l, _ := ls[0].(map[string]any)
		l["paths"] = []any{map[string]any{"path": "/" + name + "/"}}
	}

	if gm, ok := env["gamma"].(map[string]any); ok {
		delete(gm, "entityId")
	}

	file := wp3File(t, "import.json", env)

	countRaw := func() string {
		_, b := rawGet(t, aim+"/mcp-proxies?page=0&perPage=1")

		var pg struct {
			TotalElements int `json:"totalElements"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.TotalElements)
	}

	before := countRaw()

	plan := wp3OK(t, "M3b.4", "mcp-proxy", "import", "-f", file, "--dry-run")
	if plan["dryRun"] != true || countRaw() != before {
		t.Fatal("import --dry-run changed the proxy count or printed no plan")
	}

	imported := wp3OK(t, "M3b.4", "mcp-proxy", "import", "-f", file)
	iid := wp3Str(imported, "id")

	if iid == "" || imported["name"] != name {
		t.Fatalf("import: %v", imported["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(iid), &deleted)

	m3b4ImportRerunAndReimport(t, iid, name, file, env)

	wp3Confirm(t, "M3b.4", "mcp-proxy", "delete", iid)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(iid))
}

// M3b.6 and M3.1–M3.3 (read-only): existing objects are only read.
func TestM3b6_ReadOnlyLeaves(t *testing.T) {
	requireLive(t)

	aim := gammaBase + "/modules/aim"

	// M3.1: --all crosses a page boundary and agrees with the raw count.
	sandwich(t, func() string {
		_, b := rawGet(t, aim+"/mcp-proxies?page=0&perPage=1")

		var pg struct {
			TotalElements int `json:"totalElements"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.TotalElements)
	}, func() string {
		out := wp3OK(t, "M3.1", "mcp-proxy", "list", "--all")
		data, _ := out["data"].([]any)

		return strconv.Itoa(len(data))
	})

	// M3.1 (WP3 DoD a): walk the CLI pages at 4 per page, so the walk
	// crosses page boundaries, and compare the distinct ids with the raw
	// total (sandwich).
	sandwich(t, func() string {
		_, b := rawGet(t, aim+"/mcp-proxies?page=0&perPage=1")

		var pg struct {
			TotalElements int `json:"totalElements"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.TotalElements)
	}, func() string {
		seen := map[string]bool{}

		for page := 1; page <= 50; page++ {
			out := wp3OK(t, "M3.1", "mcp-proxy", "list", "--per-page", "4", "--page", strconv.Itoa(page))
			data, _ := out["data"].([]any)

			if len(data) == 0 {
				break
			}

			for _, d := range data {
				m, _ := d.(map[string]any)
				seen[wp3Str(m, "id")] = true
			}
		}

		return strconv.Itoa(len(seen))
	})

	list := wp3OK(t, "M3.1", "mcp-proxy", "list", "--all")
	data, _ := list["data"].([]any)

	var proxyID, studioID string

	for _, d := range data {
		m, _ := d.(map[string]any)
		if m["mode"] == "PROXY" && proxyID == "" {
			proxyID = wp3Str(m, "id")
		}

		if m["mode"] == "STUDIO" && studioID == "" {
			studioID = wp3Str(m, "id")
		}
	}

	if proxyID == "" || studioID == "" {
		t.Skip("external-drift: the stack has no PROXY-mode or no STUDIO-mode proxy to read")
	}

	// M3.2: the live scan of get (no deny-listed key holds a non-mask
	// string); non-secret keys stay readable.
	wp3OK(t, "M3.2", "mcp-proxy", "get", studioID)

	got := wp3OK(t, "M3.2", "mcp-proxy", "get", proxyID)
	_, rawProxy := rawGet(t, aim+"/mcp-proxies/"+url.PathEscape(proxyID))

	var rp map[string]any
	_ = json.Unmarshal(rawProxy, &rp)

	for _, k := range []string{"contextPath", "mode", "serverUrl", "mcpUrl"} {
		if got[k] != rp[k] {
			t.Fatalf("non-secret key %s differs from the raw read (masked or rewritten)", k)
		}
	}

	// M3.3: stats over a fixed past window equals the raw v2 count, never
	// from AIM /stats.
	from, to := "1764547200000", "1765065600000"
	sandwich(t, func() string {
		_, b := rawGet(t, v2Base+"/apis/"+url.PathEscape(proxyID)+"/analytics/requests-count?from="+from+"&to="+to)

		var c struct {
			Total int `json:"total"`
		}
		_ = json.Unmarshal(b, &c)

		return strconv.Itoa(c.Total)
	}, func() string {
		st := wp3OK(t, "M3.3", "mcp-proxy", "stats", proxyID, "--from", from, "--to", to)
		n, _ := st["requests"].(float64)

		return strconv.Itoa(int(n))
	})

	for _, rec := range requestsOf(t) {
		if strings.HasSuffix(rec.Path, "/stats") {
			t.Fatalf("stats called %s", rec.Path)
		}
	}

	wp3OK(t, "M3b.6", "mcp-proxy", "unavailable-tools", studioID)
	wp3OK(t, "M3b.6", "mcp-proxy", "human-approval", "get", proxyID)
	wp3OK(t, "M3b.6", "api-tool", "sources", "--all")

	// M3.6: mcp-server list and tools counts equal the raw counts.
	rawTotal := func(path string) string {
		_, b := rawGet(t, path)

		var pg struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.Pagination.TotalCount)
	}
	cliCount := func(args ...string) string {
		out := wp3OK(t, "M3.6", args...)

		return strconv.Itoa(wp3Len(out["data"]))
	}

	sandwich(t, func() string { return rawTotal(aim + "/catalog/mcp-servers?page=1&perPage=1") },
		func() string { return cliCount("mcp-server", "list", "--all") })

	servers := wp3OK(t, "M3b.6", "mcp-server", "list", "--per-page", "1")
	if sd, _ := servers["data"].([]any); len(sd) > 0 {
		first, _ := sd[0].(map[string]any)
		sid := wp3Str(first, "id")
		wp3OK(t, "M3.6", "mcp-server", "get", sid)
		sandwich(t, func() string {
			return rawTotal(aim + "/catalog/mcp-servers/" + url.PathEscape(sid) + "/tools?page=1&perPage=1")
		},
			func() string { return cliCount("mcp-server", "tools", sid, "--all") })
		wp3OK(t, "M3b.6", "mcp-server", "prompts", sid)
		wp3OK(t, "M3b.6", "mcp-server", "resources", sid)
	}

	sandwich(t, func() string {
		_, b := rawGet(t, aim+"/workflow-tools?page=1&perPage=1")

		var pg struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.Pagination.TotalCount)
	}, func() string {
		out := wp3OK(t, "M3b.6", "workflow-tool", "list", "--all")
		d, _ := out["data"].([]any)

		return strconv.Itoa(len(d))
	})

	for _, rec := range requestsOf(t) {
		if rec.Method != http.MethodGet {
			t.Fatalf("a read-only leaf sent %s %s", rec.Method, rec.Path)
		}
	}
}

// stackHostAlias is the host name the stack's containers use to reach this
// machine, where the in-test upstream listens (E2E_STACK_HOST_ALIAS; the
// Docker Desktop name by default).
func stackHostAlias() string {
	if h := os.Getenv("E2E_STACK_HOST_ALIAS"); h != "" {
		return h
	}

	return "host.docker.internal"
}

// wp3StdinOK runs `gctl ai … -o json` with stdin and requires exit 0.
func wp3StdinOK(t *testing.T, id, stdin string, args ...string) map[string]any {
	t.Helper()

	r := runCLIStdin(t, id, stdin, append(append([]string{"ai"}, args...), "-o", "json")...)
	if r.Code != 0 {
		first, _, _ := strings.Cut(r.Stderr, "\n")
		t.Fatalf("%s %v: exit %d: %.300s", id, args[:min(len(args), 3)], r.Code, first)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	m := map[string]any{}
	_ = json.Unmarshal([]byte(r.Stdout), &m)

	return m
}

// wp3ConfirmStdin is wp3Confirm for a leaf that reads a secret from stdin.
func wp3ConfirmStdin(t *testing.T, id, stdin string, args ...string) map[string]any {
	t.Helper()

	plan := wp3StdinOK(t, id, stdin, append(args, "--dry-run")...)

	token, _ := plan["confirmToken"].(string)
	if token == "" {
		t.Fatalf("%s: the dry run printed no confirm token", id)
	}

	return wp3StdinOK(t, id, stdin, append(args, "--confirm", token)...)
}

// M3b.7 (O-8, N-5): control-plane discovery end to end. The in-test upstream
// needs a header credential and is reached by the control plane through the
// stack's host alias: import WITHOUT --discover-locally (POST
// sources/_discover, then the source and the import) → the credential is
// stored, never printed → resync and test-connection succeed with the
// stored credential → a wrong new credential fails (exit 7) and the right
// one passes → delete (D) removes the server and its source. No Gravitee
// token ever reaches the upstream.
func TestM3b7_ControlPlaneDiscoveryResyncAndTestConnection(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	key := wp3Synthetic("upkey")

	up := mcpfake.New(mcpfake.Options{Name: p + "cp", Tools: 2, Prompts: 1, RequireHeader: "X-Api-Key", RequireValue: key})
	defer up.Close()

	endpoint := strings.Replace(up.URL, "127.0.0.1", stackHostAlias(), 1) + "/mcp"
	importArgs := []string{"mcp-server", "import", "--url", endpoint, "--name", p + "cp", "--auth-header-name", "X-Api-Key", "--auth-header-stdin"}

	// The dry run contacts nothing (SEC-WP3-03), in this mode too.
	if plan := wp3StdinOK(t, "M3b.7", key+"\n", append(importArgs, "--dry-run")...); plan["kind"] != "Plan" || len(up.Methods()) != 0 {
		t.Fatalf("import --dry-run: kind %v, %d upstream call(s)", plan["kind"], len(up.Methods()))
	}

	srv := wp3ConfirmStdin(t, "M3b.7", key+"\n", importArgs...)
	sid, src := wp3Str(srv, "id"), wp3Str(srv, "sourceId")

	if sid == "" || src == "" || srv["toolCount"] != float64(2) || srv["discovery"] != "by the control plane" || !strings.HasPrefix(wp3Str(srv, "name"), p) {
		t.Fatalf("import: id set %v, toolCount %v, discovery %v", sid != "", srv["toolCount"], srv["discovery"])
	}

	proxy.Register(sid)

	deleted := false
	wp3Cleanup(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid), &deleted)

	if !slices.Contains(up.Methods(), "tools/list") {
		t.Fatalf("the control plane did not discover the upstream: %v", up.Methods())
	}

	m3b7StoredCredential(t, sid, src, key)
	m3b7TestConnectionReruns(t, sid, up)
	m3b7ResyncReplaces(t, sid, up)

	for _, h := range up.AuthorizationHeaders() {
		if liveToken != "" && strings.Contains(h, liveToken) {
			t.Fatal("the Gravitee PAT reached the upstream")
		}
	}

	wp3Confirm(t, "M3b.7", "mcp-server", "delete", sid)
	deleted = true

	wp3Gone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid))
	wp3Gone(t, aim+"/catalog/sources/"+url.PathEscape(src))
}

// m3b7StoredCredential: the imported server reports its header credential as
// stored (never printed), and resync and test-connection reuse it; a wrong
// new credential fails (exit 7), the right one passes.
func m3b7StoredCredential(t *testing.T, sid, src, key string) {
	t.Helper()

	got := wp3OK(t, "M3b.7", "mcp-server", "get", sid)
	if ext, _ := got["extensions"].(map[string]any); ext["authHeaderName"] != "X-Api-Key" || ext["discoverySecretStored"] != true || strings.Contains(fmtJSON(got), key) {
		t.Fatalf("get: the stored credential is not reported as stored (header %v, stored %v) or is printed", ext["authHeaderName"], ext["discoverySecretStored"])
	}

	if out := wp3Confirm(t, "M3b.7", "mcp-server", "resync", sid); out["status"] != "resynced" || out["toolCount"] != float64(2) {
		t.Fatalf("resync: %v, toolCount %v", out["status"], out["toolCount"])
	}

	if out := wp3Confirm(t, "M3b.7", "mcp-server", "test-connection", "--server", sid); out["status"] != "reachable" || out["tools"] != float64(2) {
		t.Fatalf("test-connection with the stored credential: %v, tools %v", out["status"], out["tools"])
	}

	// test-connection is W (07 T8): it runs without a confirm token.
	if r := runCLIStdin(t, "M3b.7", wp3Synthetic("wrong")+"\n", "ai", "mcp-server", "test-connection", "--source", src,
		"--auth-header-stdin", "-o", "json"); r.Code != 7 {
		t.Fatalf("test-connection with a wrong credential: exit %d, want 7", r.Code)
	}

	if out := wp3ConfirmStdin(t, "M3b.7", key+"\n", "mcp-server", "test-connection", "--source", src, "--auth-header-stdin"); out["status"] != "reachable" {
		t.Fatalf("test-connection with the right new credential: %v", out["status"])
	}
}
