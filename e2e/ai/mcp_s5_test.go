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

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Completion r1s5 (a live probe): the workflow-tool leaves and
// mcp-studio set-upstream-auth go create -> read-back -> rerun -> refusal ->
// teardown live. Called from M3b.3 and M3b.5; M3b.8 is a studio over two
// catalog servers.

// mcpNotes joins the notes of a plan (fmtJSON would escape "->").
func mcpNotes(plan map[string]any) string {
	notes, _ := plan["notes"].([]any)
	out := make([]string, 0, len(notes))

	for _, n := range notes {
		s, _ := n.(string)
		out = append(out, s)
	}

	return strings.Join(out, "\n")
}

// mcpWorkflowRaw reads a workflow tool with the raw client.
func mcpWorkflowRaw(t *testing.T, id string) (int, map[string]any) {
	t.Helper()

	status, b := rawGet(t, gammaBase+"/modules/aim/workflow-tools/"+url.PathEscape(id))
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)

	return status, m
}

// m3b5WorkflowReadsAndCreateRefusals: get and list read the created tool
// back; a malformed id is exit 2, a missing one exit 5; the same create (and
// its upper-case name, the same entityId) is exit 6 before any write; a
// create that sets status or carries no draft is exit 2; a dry run writes
// nothing.
func m3b5WorkflowReadsAndCreateRefusals(t *testing.T, id, name, file string) {
	t.Helper()

	got := mcpOK(t, "M3b.5", "workflow-tool", "get", id)
	if mcpStr(got, "id") != id || mcpStr(got, "name") != name || mcpStr(got, "status") != "DRAFT" || mcpStr(got, "entityId") != "workflow-tool."+name {
		t.Fatalf("get after create: name %t, status %v", mcpStr(got, "name") == name, got["status"])
	}

	if !strings.Contains(fmtJSON(mcpOK(t, "M3b.5", "workflow-tool", "list", "--all")), id) {
		t.Fatal("list --all does not hold the created workflow tool")
	}

	mcpExit(t, "M3b.5", 2, "workflow-tool", "get", "not-a-uuid")
	mcpExit(t, "M3b.5", 5, "workflow-tool", "get", mcpMissingID)

	mcpRefused(t, "M3b.5", 6, "workflow-tool", "create", "--name", name, "--arazzo-file", file)
	mcpRefused(t, "M3b.5", 6, "workflow-tool", "create", "--name", runPrefix()+"WF", "--arazzo-file", file)
	mcpRefused(t, "M3b.5", 2, "workflow-tool", "create", "-f", mcpFile(t, "st.json", map[string]any{"name": runPrefix() + "wfs", "status": "ACTIVE", "draftArazzo": "arazzo: 1.1.0"}))
	mcpRefused(t, "M3b.5", 2, "workflow-tool", "create", "-f", mcpFile(t, "nd.json", map[string]any{"name": runPrefix() + "wfn"}))

	if plan := mcpOK(t, "M3b.5", "workflow-tool", "create", "--name", runPrefix()+"wfdry", "--arazzo-file", file, "--dry-run"); plan["tier"] != "write" ||
		!strings.Contains(mcpNotes(plan), "mcp-tool."+runPrefix()+"wfdry") {
		t.Fatalf("create --dry-run: tier %v", plan["tier"])
	}

	_, mark := mcpWrites(t, 0)
	mcpOK(t, "M3b.5", "workflow-tool", "create", "--name", runPrefix()+"wfdry", "--arazzo-file", file, "--dry-run")

	if n := mcpPersistingWrites(t, mark); n != 0 {
		t.Fatalf("create --dry-run made %d write(s)", n)
	}
}

// m3b5WorkflowSecond creates a second tool whose draft names a non-apim
// source (create does not validate, DeclarativeC): validate says invalid (exit 10),
// publish is exit 7 and publishes nothing; update refuses status, an empty
// draft and the first tool's name (exit 2/2/6, no write); a rename reads back
// with the entityId kept, and its rerun writes nothing. It returns its id.
func m3b5WorkflowSecond(t *testing.T, firstName string, arazzo map[string]any) string {
	t.Helper()

	p := runPrefix()
	bad, _ := json.Marshal(arazzo)
	badDoc := strings.ReplaceAll(string(bad), "apim://api/", "https://example.com/")
	file := mcpFile(t, "bad.arazzo.json", json.RawMessage(badDoc))

	if r := mcpRun(t, "M3b.5", "workflow-tool", "validate", "-f", file); r.Code != 10 || !strings.Contains(r.Stdout, `"valid": false`) {
		t.Fatalf("validate of a non-apim source: exit %d", r.Code)
	}

	created := mcpOK(t, "M3b.5", "workflow-tool", "create", "--name", p+"wf2", "--arazzo-file", file)
	id := mcpStr(created, "id")

	if id == "" || created["status"] != "created" {
		t.Fatalf("second create: %v", created["status"])
	}

	deleted := false
	mcpCleanup(t, gammaBase+"/modules/aim/workflow-tools/"+url.PathEscape(id), &deleted)

	// The server refuses the publish (400): exit 7, and nothing is published.
	mcpExit(t, "M3b.5", 7, "workflow-tool", "publish", id)

	if _, raw := mcpWorkflowRaw(t, id); raw["status"] != "DRAFT" || raw["publishedMcpToolId"] != nil {
		t.Fatalf("a refused publish changed the tool: status %v", raw["status"])
	}

	mcpRefused(t, "M3b.5", 2, "workflow-tool", "update", id, "-f", mcpFile(t, "s.json", map[string]any{"status": "ACTIVE"}))
	mcpRefused(t, "M3b.5", 2, "workflow-tool", "update", id, "-f", mcpFile(t, "e.json", map[string]any{"draftArazzo": ""}))
	mcpRefused(t, "M3b.5", 6, "workflow-tool", "update", id, "-f", mcpFile(t, "n.json", map[string]any{"name": firstName}))

	rename := mcpFile(t, "r.json", map[string]any{"name": p + "wf3"})
	if out := mcpOK(t, "M3b.5", "workflow-tool", "update", id, "-f", rename); out["status"] != "updated" || out["name"] != p+"wf3" {
		t.Fatalf("rename: %v", out["status"])
	}

	if _, raw := mcpWorkflowRaw(t, id); raw["name"] != p+"wf3" || raw["entityId"] != "workflow-tool."+p+"wf2" {
		t.Fatal("rename read-back: the name did not change or the entityId moved")
	}

	mcpIdempotent(t, "M3b.5", "workflow-tool", "update", id, "-f", rename)

	mcpDangerousPlan(t, "M3b.5", "workflow-tool", "delete", id)
	mcpConfirm(t, "M3b.5", "workflow-tool", "delete", id)
	deleted = true

	mcpGone(t, gammaBase+"/modules/aim/workflow-tools/"+url.PathEscape(id))
	mcpRefused(t, "M3b.5", 5, "workflow-tool", "delete", id)

	return id
}

// m3b5PublishedLifecycle runs on the published first tool: a republish runs
// again (same catalog tool, not idempotent by design); an update of a
// published tool keeps it ACTIVE and its catalog tool; a studio that serves
// the catalog tool blocks the delete (exit 6, nothing deleted); after the
// studio is deleted, the delete takes the catalog tool with it and a second
// delete is exit 5.
func m3b5PublishedLifecycle(t *testing.T, id, item string) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	if plan := mcpOK(t, "M3b.5", "workflow-tool", "publish", id, "--dry-run"); !strings.Contains(mcpNotes(plan), "republish: refreshes the catalog tool "+item) {
		t.Fatal("the republish plan does not name the catalog tool")
	}

	again := mcpOK(t, "M3b.5", "workflow-tool", "publish", id)
	if again["status"] != "published" || mcpStr(again, "publishedMcpToolId") != item || again["workflowStatus"] != "ACTIVE" {
		t.Fatalf("republish: %v, same catalog tool %t", again["status"], mcpStr(again, "publishedMcpToolId") == item)
	}

	desc := mcpFile(t, "pd.json", map[string]any{"description": "dr-e2e published, edited"})
	if plan := mcpOK(t, "M3b.5", "workflow-tool", "update", id, "-f", desc, "--dry-run"); !strings.Contains(mcpNotes(plan), "keeps the published version") {
		t.Fatal("the update plan of a published tool does not say the catalog tool keeps the published version")
	}

	mcpOK(t, "M3b.5", "workflow-tool", "update", id, "-f", desc)

	if _, raw := mcpWorkflowRaw(t, id); raw["status"] != "ACTIVE" || raw["publishedMcpToolId"] != item {
		t.Fatalf("update of a published tool: status %v", raw["status"])
	}

	st := mcpOK(t, "M3b.5", "mcp-studio", "create", "--name", p+"wfst", "--context-path", "/"+p+"wfst", "--tool", item)
	sid := mcpStr(st, "id")

	if sid == "" {
		t.Fatal("studio over the workflow tool: no id")
	}

	gone := false
	mcpCleanup(t, aim+"/mcp-proxies/"+url.PathEscape(sid), &gone)

	mcpRefused(t, "M3b.5", 2, "workflow-tool", "delete", id)

	plan := mcpOK(t, "M3b.5", "workflow-tool", "delete", id, "--dry-run")
	if !strings.Contains(mcpNotes(plan), item) {
		t.Fatal("the delete plan does not name the catalog tool")
	}

	_, mark := mcpWrites(t, 0)

	if r := mcpRun(t, "M3b.5", "workflow-tool", "delete", id, "--confirm", mcpStr(plan, "confirmToken")); r.Code != 6 || !strings.Contains(r.Stderr, "mcp-studio compose") {
		t.Fatalf("delete of a served workflow tool: exit %d, want 6 with the compose hint", r.Code)
	}

	if n, _ := mcpWrites(t, mark); n != 1 {
		t.Fatalf("the refused delete forwarded %d write(s), want the one DELETE", n)
	}

	if status, _ := mcpWorkflowRaw(t, id); status != http.StatusOK {
		t.Fatalf("the refused delete removed the tool: %d", status)
	}

	if status, _ := rawGet(t, aim+"/catalog/items/"+url.PathEscape(item)); status != http.StatusOK {
		t.Fatalf("the refused delete removed the catalog tool: %d", status)
	}

	mcpConfirm(t, "M3b.5", "mcp-proxy", "delete", sid)
	gone = true

	mcpConfirm(t, "M3b.5", "workflow-tool", "delete", id)
	mcpGone(t, aim+"/workflow-tools/"+url.PathEscape(id))
	mcpGone(t, aim+"/catalog/items/"+url.PathEscape(item))
	mcpRefused(t, "M3b.5", 5, "workflow-tool", "delete", id)
	mcpExit(t, "M3b.5", 5, "workflow-tool", "get", id)
}

// m3b3UpstreamAuthChecks (M3b.3, one catalog server): a bad shape is exit 2
// with no request at all; the plan names the type transition; without a
// token exit 2, no write; confirmed, a raw read shows the type and the
// header; a rerun plans again and still needs a token.
func m3b3UpstreamAuthChecks(t *testing.T, id, serverID string) {
	t.Helper()

	for _, bad := range []map[string]any{{"type": "bearer"}, {"type": "bogus"}, {"type": "basic", "username": "u"},
		{"type": "api-key", "apiKey": mcpSynthetic("x"), "apiKeyHedaer": "X-Typo"}} {
		before := len(requestsOf(t))

		if r := mcpRun(t, "M3b.3", "mcp-studio", "set-upstream-auth", id, "--server", serverID, "-f", mcpFile(t, "bad.json", bad)); r.Code != 2 {
			t.Fatalf("set-upstream-auth %v: exit %d, want 2", bad["type"], r.Code)
		}

		if n := len(requestsOf(t)) - before; n != 0 {
			t.Fatalf("a refused upstream auth shape sent %d request(s)", n)
		}
	}

	file := mcpFile(t, "ak.json", map[string]any{"type": "api-key", "apiKeyHeader": "X-Dr-E2e", "apiKey": mcpSynthetic("ak")})
	args := []string{"mcp-studio", "set-upstream-auth", id, "--server", serverID, "-f", file, "--no-deploy"}

	plan := mcpOK(t, "M3b.3", append(args, "--dry-run")...)
	if plan["tier"] != "dangerous" || !strings.Contains(mcpNotes(plan), "-> api-key") {
		t.Fatalf("plan: tier %v, no type transition", plan["tier"])
	}

	mcpRefused(t, "M3b.3", 2, args...)

	if out := mcpConfirm(t, "M3b.3", args...); out["upstreamAuthType"] != "api-key" {
		t.Fatalf("set-upstream-auth api-key: %v", out["status"])
	}

	if typ, header := m3b3RawAuth(t, id); typ != "api-key" || header != "X-Dr-E2e" {
		t.Fatalf("raw read-back: type %s, header %t", typ, header == "X-Dr-E2e")
	}

	// Not idempotent by design (secrets are write-only): the rerun plans the
	// same type as a replacement and needs a token again.
	if again := mcpOK(t, "M3b.3", append(args, "--dry-run")...); !strings.Contains(mcpNotes(again), "same type") {
		t.Fatal("the rerun plan does not say the stored values are replaced")
	}

	mcpRefused(t, "M3b.3", 2, args...)
}

// m3b3RawAuth returns the upstream auth type and api-key header of the
// first endpoint of a studio, read with the raw client.
func m3b3RawAuth(t *testing.T, id string) (string, string) {
	t.Helper()

	auths := m3b8RawAuths(t, id)
	for _, a := range auths {
		return a["type"], a["apiKeyHeader"]
	}

	return "", ""
}

// m3b8RawAuths maps each endpoint (by its first tool id) of a studio to its
// upstream auth type and api-key header, read with the raw client (no
// secret is kept).
func m3b8RawAuths(t *testing.T, id string) map[string]map[string]string {
	t.Helper()

	_, b := rawGet(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(id))

	var st struct {
		EndpointGroups []struct {
			Endpoints []struct {
				Configuration struct {
					Specification struct {
						Tools []struct {
							ID string `json:"id"`
						} `json:"tools"`
					} `json:"specification"`
					UpstreamAuth map[string]any `json:"upstreamAuth"`
				} `json:"configuration"`
			} `json:"endpoints"`
		} `json:"endpointGroups"`
	}

	_ = json.Unmarshal(b, &st)
	out := map[string]map[string]string{}

	for _, g := range st.EndpointGroups {
		for _, e := range g.Endpoints {
			c := e.Configuration
			if len(c.Specification.Tools) == 0 {
				continue
			}

			typ, _ := c.UpstreamAuth["type"].(string)
			if typ == "" {
				typ = "none"
			}

			header, _ := c.UpstreamAuth["apiKeyHeader"].(string)
			out[c.Specification.Tools[0].ID] = map[string]string{"type": typ, "apiKeyHeader": header}
		}
	}

	return out
}

// TestM3b8_StudioUpstreamAuthAcrossServers: a studio over two catalog
// servers. set-upstream-auth on one server changes only that server's
// endpoint: the other keeps its credential (read raw and by the CLI's
// read-back), for every change, including none.
func TestM3b8_StudioUpstreamAuthAcrossServers(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	servers, tools := []string{}, []string{}

	for i, n := range []string{"m8a", "m8b"} {
		// Different tool counts, so the two last tools have different names
		// (a studio refuses two tools with one effective name).
		up := mcpfake.New(mcpfake.Options{Name: p + n, Tools: i + 1})
		defer up.Close()

		srv := mcpOK(t, "M3b.8", "mcp-server", "import", "--url", up.URL+"/mcp", "--discover-locally", "--name", p+n)
		sid := mcpStr(srv, "id")

		if sid == "" || !strings.HasPrefix(mcpStr(srv, "name"), p) {
			t.Fatal("import: no id or not this run's name")
		}

		proxy.Register(sid)

		done := false
		mcpCleanup(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid), &done)

		list := mcpOK(t, "M3b.8", "mcp-server", "tools", sid, "--all")
		data, _ := list["data"].([]any)
		last, _ := data[len(data)-1].(map[string]any)

		servers = append(servers, sid)
		tools = append(tools, mcpStr(last, "id"))
	}

	name := p + "m8st"
	st := mcpOK(t, "M3b.8", "mcp-studio", "create", "--name", name, "--context-path", "/"+name, "--tool", tools[0], "--tool", tools[1])
	id := mcpStr(st, "id")

	if id == "" || st["tools"] != float64(2) {
		t.Fatalf("studio over two servers: tools %v", st["tools"])
	}

	deleted := false
	mcpCleanup(t, aim+"/mcp-proxies/"+url.PathEscape(id), &deleted)

	bearer := mcpFile(t, "b.json", map[string]any{"type": "bearer", "token": mcpSynthetic("m8b")})
	apiKey := mcpFile(t, "k.json", map[string]any{"type": "api-key", "apiKeyHeader": "X-M8", "apiKey": mcpSynthetic("m8k")})
	none := mcpFile(t, "n.json", map[string]any{"type": "none"})

	steps := []struct {
		server, file string
		want         [2]string
	}{
		{servers[0], bearer, [2]string{"bearer", "none"}},
		{servers[1], apiKey, [2]string{"bearer", "api-key"}},
		{servers[0], none, [2]string{"none", "api-key"}},
	}

	for i, s := range steps {
		plan := mcpOK(t, "M3b.8", "mcp-studio", "set-upstream-auth", id, "--server", s.server, "-f", s.file, "--no-deploy", "--dry-run")
		if !strings.Contains(mcpNotes(plan), "1 other server endpoint(s) keep their upstream auth") {
			t.Fatalf("step %d: the plan does not name the other server's endpoint", i)
		}

		out := mcpConfirm(t, "M3b.8", "mcp-studio", "set-upstream-auth", id, "--server", s.server, "-f", s.file, "--no-deploy")
		if out["otherEndpointsKept"] != float64(1) {
			t.Fatalf("step %d: otherEndpointsKept %v", i, out["otherEndpointsKept"])
		}

		auths := m3b8RawAuths(t, id)
		if auths[tools[0]]["type"] != s.want[0] || auths[tools[1]]["type"] != s.want[1] {
			t.Fatalf("step %d: raw types %s/%s, want %v", i, auths[tools[0]]["type"], auths[tools[1]]["type"], s.want)
		}
	}

	r := mcpRun(t, "M3b.8", "mcp-proxy", "get", id)
	if r.Code != 0 || strings.Contains(r.Stdout, "dr-e2e-synthetic-") {
		t.Fatalf("get: exit %d or a credential is not masked", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	mcpConfirm(t, "M3b.8", "mcp-proxy", "delete", id)
	deleted = true

	mcpGone(t, aim+"/mcp-proxies/"+url.PathEscape(id))

	for _, sid := range servers {
		mcpConfirm(t, "M3b.8", "mcp-server", "delete", sid)
		mcpGone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid))
	}
}
