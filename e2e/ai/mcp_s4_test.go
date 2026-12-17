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
	"net/url"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// mcp completion r1s4 (live): prompt and resource leaves, import-entry (its
// W -> D escalation and its unchanged rerun), test-connection reruns, and
// the studio create/compose refusals and tiers go create -> read-back ->
// rerun -> teardown (a live probe). Called from M3b.1, M3b.3, M3b.5 and
// M3b.7.

// m3b5ChildLeaves: a prompt or resource is added (read back by get, the same
// name or uri again exit 6 before any write), updated (read back, rerun 0
// writes), never found under another server path (exit 5, 0 writes), and
// deleted (exit 2 without a token, raw 404 after, a second delete exit 5).
func m3b5ChildLeaves(t *testing.T, sid, kind string, def map[string]any) {
	t.Helper()

	aim := gammaBase + "/modules/aim"
	plural := kind + "s"
	key := "name"

	if kind == "resource" {
		key = "uri"
	}

	add := mcpFile(t, kind+".json", def)

	out := mcpOK(t, "M3b.5", "mcp-server", kind, "add", sid, "-f", add)
	cid := mcpStr(out, "id")

	if cid == "" || out["status"] != "created" || out["name"] != def[key] || out["server"] != sid {
		t.Fatalf("%s add: %v", kind, out["status"])
	}

	got := mcpOK(t, "M3b.5", "mcp-server", kind, "get", sid, cid)
	if d, _ := got["definition"].(map[string]any); d[key] != def[key] || got["parentId"] != sid {
		t.Fatalf("%s get after add: %s and parent read back %t", kind, key, got["parentId"] == sid)
	}

	mcpRefused(t, "M3b.5", 6, "mcp-server", kind, "add", sid, "-f", add)
	m3b5ChildRename(t, sid, kind, cid, def)

	if kind == "prompt" {
		name, _ := def["name"].(string)
		upper := map[string]any{"name": strings.ToUpper(name), "description": "same name"}
		mcpRefused(t, "M3b.5", 6, "mcp-server", kind, "add", sid, "-f", mcpFile(t, kind+"-upper.json", upper))
	}

	upd := mcpFile(t, kind+"-upd.json", map[string]any{"description": "updated " + kind})
	if out := mcpOK(t, "M3b.5", "mcp-server", kind, "update", sid, cid, "-f", upd); out["status"] != "updated" {
		t.Fatalf("%s update: %v", kind, out["status"])
	}

	if d, _ := mcpOK(t, "M3b.5", "mcp-server", kind, "get", sid, cid)["definition"].(map[string]any); d["description"] != "updated "+kind {
		t.Fatalf("%s get after update: the description is not read back", kind)
	}

	mcpIdempotent(t, "M3b.5", "mcp-server", kind, "update", sid, cid, "-f", upd)

	// AIM answers the child under any server path.
	mcpExit(t, "M3b.5", 5, "mcp-server", kind, "get", mcpMissingID, cid)
	mcpRefused(t, "M3b.5", 5, "mcp-server", kind, "update", mcpMissingID, cid, "-f", upd)
	mcpRefused(t, "M3b.5", 5, "mcp-server", kind, "delete", mcpMissingID, cid, "--dry-run")

	mcpRefused(t, "M3b.5", 2, "mcp-server", kind, "delete", sid, cid)
	mcpConfirm(t, "M3b.5", "mcp-server", kind, "delete", sid, cid)
	mcpGone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid)+"/"+plural+"/"+url.PathEscape(cid))

	mcpRefused(t, "M3b.5", 5, "mcp-server", kind, "delete", sid, cid, "--confirm", "gct1.0.0")
	mcpExit(t, "M3b.5", 5, "mcp-server", kind, "get", sid, cid)
}

// m3b1ImportEntry: the renamed export of the run's server is imported
// (read back by get), the same entry again is unchanged with 0 writes, an
// entry without one of its tools replaces the server (dangerous: exit 2
// without a token, confirmed: updated, same id, the tool gone; rerun
// unchanged), and an entry naming the run's imported server (an mcp.server
// source) is exit 6 before any write. It returns the entry server's id and
// its own mcp.manual catalog source.
func m3b1ImportEntry(t *testing.T, export map[string]any, sid string) (string, string) {
	t.Helper()

	p := runPrefix()
	name := p + "entry"

	export["entityId"] = "mcp-server." + name

	if d, ok := export["definition"].(map[string]any); ok {
		if si, ok := d["serverInfo"].(map[string]any); ok {
			si["name"] = name
		}
	}

	file := mcpFile(t, "entry.json", export)
	entry := mcpOK(t, "M3b.1", "mcp-server", "import-entry", "-f", file)

	eid := mcpStr(entry, "id")
	if eid == "" || entry["status"] != "imported" || entry["name"] != name {
		t.Fatalf("import-entry: %v", entry["status"])
	}

	proxy.Register(eid)

	done := false
	mcpCleanup(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(eid), &done)

	got := mcpOK(t, "M3b.1", "mcp-server", "get", eid)
	if got["sourceKind"] != "mcp.manual" || got["entityId"] != "mcp-server."+name || mcpStr(got, "sourceId") == "" {
		t.Fatalf("get of the entry server: sourceKind %v", got["sourceKind"])
	}

	if plan := mcpOK(t, "M3b.1", "mcp-server", "delete", eid, "--dry-run"); !strings.Contains(fmtJSON(plan["notes"]), mcpStr(got, "sourceId")) {
		t.Fatal("the delete plan does not name the entry's mcp.manual source")
	}

	mcpIdempotent(t, "M3b.1", "mcp-server", "import-entry", "-f", file)

	tools, _ := export["tools"].([]any)
	if len(tools) < 2 {
		t.Fatalf("the export lists %d tool(s), want 2 or more", len(tools))
	}

	export["tools"] = tools[:len(tools)-1]
	fewer := mcpFile(t, "entry-fewer.json", export)

	mcpDangerousPlan(t, "M3b.1", "mcp-server", "import-entry", "-f", fewer)

	if out := mcpConfirm(t, "M3b.1", "mcp-server", "import-entry", "-f", fewer); out["status"] != "updated" || mcpStr(out, "id") != eid {
		t.Fatalf("import-entry replacement: %v, same id %t", out["status"], mcpStr(out, "id") == eid)
	}

	if ids, _ := mcpToolNames(t, "M3b.1", eid); len(ids) != len(tools)-1 {
		t.Fatalf("tools after the replacement: %d, want %d", len(ids), len(tools)-1)
	}

	mcpIdempotent(t, "M3b.1", "mcp-server", "import-entry", "-f", fewer)

	// The run's imported server lives in an mcp.server source: AIM refuses
	// (409), gctl before any write.
	srv := mcpOK(t, "M3b.1", "mcp-server", "get", sid)
	export["entityId"] = srv["entityId"]
	mcpRefused(t, "M3b.1", 6, "mcp-server", "import-entry", "-f", mcpFile(t, "entry-foreign.json", export))

	return eid, mcpStr(got, "sourceId")
}

// m3b1ImportEntryByAIMSlug: an entry without an entityId whose name has a
// '_' (AIM keeps it in the slug; gctl's own slug would make it a dash) is
// imported, then the same name with one tool fewer must plan as a
// replacement (dangerous, exit 2 without a token, nothing written), never as
// a plain create. The server is deleted (its mcp.manual source goes with
// it).
func m3b1ImportEntryByAIMSlug(t *testing.T, export map[string]any) {
	t.Helper()

	name := runPrefix() + "u_s"

	delete(export, "entityId")

	if d, ok := export["definition"].(map[string]any); ok {
		if si, ok := d["serverInfo"].(map[string]any); ok {
			si["name"] = name
		}
	}

	entry := mcpOK(t, "M3b.1", "mcp-server", "import-entry", "-f", mcpFile(t, "entry-us.json", export))

	eid := mcpStr(entry, "id")
	if eid == "" || entry["status"] != "imported" {
		t.Fatalf("import-entry %q: %v", name, entry["status"])
	}

	proxy.Register(eid)

	done := false
	mcpCleanup(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(eid), &done)

	got := mcpOK(t, "M3b.1", "mcp-server", "get", eid)
	t.Logf("AIM keys %q as entityId %v, slug %v", name, got["entityId"], got["slug"])

	tools, _ := export["tools"].([]any)
	if len(tools) < 2 {
		t.Fatalf("the export lists %d tool(s), want 2 or more", len(tools))
	}

	export["tools"] = tools[:len(tools)-1]
	mcpDangerousPlan(t, "M3b.1", "mcp-server", "import-entry", "-f", mcpFile(t, "entry-us-fewer.json", export))

	if ids, _ := mcpToolNames(t, "M3b.1", eid); len(ids) != len(tools) {
		t.Fatalf("tools after the refused replacement: %d, want %d", len(ids), len(tools))
	}

	mcpConfirm(t, "M3b.1", "mcp-server", "delete", eid)
	done = true

	mcpGone(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(eid))
}

// m3b7TestConnectionReruns: test-connection stores nothing, so a dry run
// sends no write and no upstream call, and a second run answers the same
// with the server's stored credential and tools unchanged.
func m3b7TestConnectionReruns(t *testing.T, sid string, up *mcpfake.Server) {
	t.Helper()

	calls := len(up.Methods())

	if plan := mcpOK(t, "M3b.7", "mcp-server", "test-connection", "--server", sid, "--dry-run"); plan["tier"] != "write" || len(up.Methods()) != calls {
		t.Fatalf("test-connection --dry-run: tier %v, %d upstream call(s)", plan["tier"], len(up.Methods())-calls)
	}

	mcpRefused(t, "M3b.7", 0, "mcp-server", "test-connection", "--server", sid, "--dry-run")

	before, _ := mcpToolNames(t, "M3b.7", sid)

	for i := 0; i < 2; i++ {
		if out := mcpOK(t, "M3b.7", "mcp-server", "test-connection", "--server", sid); out["status"] != "reachable" || out["server"] != sid {
			t.Fatalf("test-connection run %d: %v", i+1, out["status"])
		}
	}

	got := mcpOK(t, "M3b.7", "mcp-server", "get", sid)
	if ext, _ := got["extensions"].(map[string]any); ext["authHeaderName"] != "X-Api-Key" || ext["discoverySecretStored"] != true {
		t.Fatal("test-connection changed the stored credential")
	}

	if after, _ := mcpToolNames(t, "M3b.7", sid); len(after) != len(before) {
		t.Fatalf("test-connection changed the tools: %d -> %d", len(before), len(after))
	}
}

// m3b3StudioRefusals: create reads back by mcp-proxy get; a tool the catalog
// does not hold is exit 2 for create and compose (AIM would store it); a
// keyless create plans dangerous and writes nothing without a token.
func m3b3StudioRefusals(t *testing.T, id, name string, toolIDs []string) {
	t.Helper()

	got := mcpOK(t, "M3b.3", "mcp-proxy", "get", id)
	if got["name"] != name || got["mode"] != "STUDIO" || got["contextPath"] != "/"+name || got["fgaEnabled"] != false {
		t.Fatalf("get after studio create: mode %v, fga %v", got["mode"], got["fgaEnabled"])
	}

	p := runPrefix()

	mcpRefused(t, "M3b.3", 2, "mcp-studio", "create", "--name", p+"st2", "--context-path", "/"+p+"st2", "--tool", mcpMissingID)
	mcpRefused(t, "M3b.3", 2, "mcp-studio", "compose", id, "--add", mcpMissingID)
	mcpDangerousPlan(t, "M3b.3", "mcp-studio", "create", "--name", p+"stk", "--context-path", "/"+p+"stk", "--tool", toolIDs[0],
		"--plan-security", "keyless")
}

// m3b3ComposeWithFGAOn: with FGA on, removing and adding a tool stay W (no
// token), each read back, and the same set again writes nothing.
func m3b3ComposeWithFGAOn(t *testing.T, id string, toolIDs []string) {
	t.Helper()

	if out := mcpOK(t, "M3b.3", "mcp-studio", "compose", id, "--remove", toolIDs[1]); out["tools"] != float64(1) || out["removed"] != float64(1) {
		t.Fatalf("compose --remove: %v tools", out["tools"])
	}

	if plan := mcpOK(t, "M3b.3", "mcp-studio", "compose", id, "--add", toolIDs[1], "--dry-run"); plan["tier"] != "write" {
		t.Fatalf("compose --add with FGA on: tier %v, want write", plan["tier"])
	}

	if out := mcpOK(t, "M3b.3", "mcp-studio", "compose", id, "--add", toolIDs[1]); out["tools"] != float64(2) {
		t.Fatalf("compose --add with FGA on: %v tools", out["tools"])
	}

	mcpIdempotent(t, "M3b.3", "mcp-studio", "compose", id, "--tool", toolIDs[0], "--tool", toolIDs[1])
}
