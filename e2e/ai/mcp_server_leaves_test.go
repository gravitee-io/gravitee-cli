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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// mcp completion r1s3 (live): the mcp-server reads, tool leaves, update,
// resync and import-from-apis go create -> read-back -> rerun -> teardown,
// with the refusals of their tier (a live probe). Called from M3b.1,
// M3b.5 and M3b.7.

// mcpMissingID is a well-formed id no object has.
const mcpMissingID = "00000000-0000-4000-8000-00000000dead"

// mcpExit runs a read and requires exit want.
func mcpExit(t *testing.T, id string, want int, args ...string) {
	t.Helper()

	if r := mcpRun(t, id, args...); r.Code != want {
		t.Fatalf("%s %v: exit %d, want %d", id, args[:min(len(args), 4)], r.Code, want)
	}
}

// mcpToolNames returns name -> id and name -> description of a server's
// tools, read through the CLI.
func mcpToolNames(t *testing.T, id, sid string) (map[string]string, map[string]string) {
	t.Helper()

	out := mcpOK(t, id, "mcp-server", "tools", sid, "--all")
	data, _ := out["data"].([]any)
	ids, descs := map[string]string{}, map[string]string{}

	for _, d := range data {
		m, _ := d.(map[string]any)
		def, _ := m["definition"].(map[string]any)
		name, _ := def["name"].(string)
		desc, _ := def["description"].(string)
		ids[name], descs[name] = mcpStr(m, "id"), desc
	}

	return ids, descs
}

// m3b1ToolAddReadBackAndRerun: the added tool reads back by get and in the
// list; the same name again is exit 6 before any write; a dry run of a new
// tool writes nothing; a missing tool is exit 5.
func m3b1ToolAddReadBackAndRerun(t *testing.T, sid, t3, def, name string) {
	t.Helper()

	if ids, _ := mcpToolNames(t, "M3b.1", sid); len(ids) != 3 || ids[name] != t3 {
		t.Fatalf("tools after add: %d, the added one listed %t", len(ids), ids[name] == t3)
	}

	mcpRefused(t, "M3b.1", 6, "mcp-server", "tool", "add", sid, "-f", def)

	other := mcpFile(t, "tool4.json", map[string]any{"name": runPrefix() + "t4", "inputSchema": map[string]any{"type": "object"}})
	mcpRefused(t, "M3b.1", 0, "mcp-server", "tool", "add", sid, "-f", other, "--dry-run")

	mcpExit(t, "M3b.1", 5, "mcp-server", "tool", "get", sid, mcpMissingID)
}

// m3b1DeletedToolRerun: after tool delete, a second delete, get and update
// of that tool are exit 5 and write nothing.
func m3b1DeletedToolRerun(t *testing.T, sid, t3 string) {
	t.Helper()

	patch := mcpFile(t, "patch-gone.json", map[string]any{"description": "gone"})

	mcpRefused(t, "M3b.1", 5, "mcp-server", "tool", "delete", sid, t3, "--confirm", "gct1.0.0")
	mcpRefused(t, "M3b.1", 5, "mcp-server", "tool", "update", sid, t3, "-f", patch)
	mcpExit(t, "M3b.1", 5, "mcp-server", "tool", "get", sid, t3)
}

// m3b1ForeignTool: a tool of server sid named under server other (AIM
// answers that read with 200) is not found: get, update and delete exit 5
// and the tool is untouched.
func m3b1ForeignTool(t *testing.T, other, sid, toolID string) {
	t.Helper()

	patch := mcpFile(t, "patch-foreign.json", map[string]any{"description": "foreign"})

	mcpExit(t, "M3b.1", 5, "mcp-server", "tool", "get", other, toolID)
	mcpRefused(t, "M3b.1", 5, "mcp-server", "tool", "update", other, toolID, "-f", patch)
	mcpRefused(t, "M3b.1", 5, "mcp-server", "tool", "delete", other, toolID, "--dry-run")

	if got := mcpOK(t, "M3b.1", "mcp-server", "tool", "get", sid, toolID); mcpStr(got, "id") != toolID {
		t.Fatal("the tool of the other server changed")
	}
}

// m3b1ServerReads: list holds the run's server; prompts and resources show
// what the upstream reported (1 prompt, 0 resources); the child lists of a
// missing server are exit 5; export --out writes a 0600 file with no
// secret, and refuses to overwrite it without --force.
func m3b1ServerReads(t *testing.T, sid string) {
	t.Helper()

	list := mcpOK(t, "M3b.1", "mcp-server", "list", "--all")
	if !strings.Contains(fmtJSON(list["data"]), `"id":"`+sid+`"`) {
		t.Fatal("mcp-server list --all does not hold the run's server")
	}

	if pr := mcpOK(t, "M3b.1", "mcp-server", "prompts", sid); mcpLen(pr["data"]) != 1 || !strings.Contains(fmtJSON(pr), "prompt1") {
		t.Fatalf("prompts: %d, want 1", mcpLen(pr["data"]))
	}

	if rs := mcpOK(t, "M3b.1", "mcp-server", "resources", sid); mcpLen(rs["data"]) != 0 {
		t.Fatalf("resources: %d, want 0", mcpLen(rs["data"]))
	}

	for _, kind := range []string{"tools", "prompts", "resources"} {
		mcpExit(t, "M3b.1", 5, "mcp-server", kind, mcpMissingID)
	}

	out := filepath.Join(t.TempDir(), "server.json")
	mcpOK(t, "M3b.1", "mcp-server", "export", sid, "--out", out)

	data, err := os.ReadFile(out) //nolint:gosec // the test's own temp file
	if st, _ := os.Stat(out); err != nil || st.Mode().Perm() != 0o600 || !strings.Contains(string(data), `"tools"`) {
		t.Fatalf("export --out: %v", err)
	}

	assertNoSecrets(t, string(data), "")

	if liveToken != "" && strings.Contains(string(data), liveToken) {
		t.Fatal("the export file holds the PAT")
	}

	mcpExit(t, "M3b.1", 2, "mcp-server", "export", sid, "--out", out)
}

// m3b7ResyncReplaces: resync is dangerous (exit 2 without a token, nothing
// written); confirmed after the upstream grew to 3 tools it reports 3,
// keeps the upstream tools' ids, deletes a tool added here and overwrites a
// local edit; a rerun reports the same.
func m3b7ResyncReplaces(t *testing.T, sid string, up *mcpfake.Server) {
	t.Helper()

	p := runPrefix()

	ids, _ := mcpToolNames(t, "M3b.7", sid)
	for _, id := range ids {
		proxy.Register(id) // the upstream's tools of the run's server (names without the prefix)
	}

	hand := mcpStr(mcpOK(t, "M3b.7", "mcp-server", "tool", "add", sid, "-f",
		mcpFile(t, "hand.json", map[string]any{"name": p + "hand", "inputSchema": map[string]any{"type": "object"}})), "id")
	edit := mcpFile(t, "edit.json", map[string]any{"description": "local edit"})

	if out := mcpOK(t, "M3b.7", "mcp-server", "tool", "update", sid, ids["tool1"], "-f", edit); out["status"] != "updated" {
		t.Fatalf("local edit: %v", out["status"])
	}

	up.SetTools(3)

	mcpDangerousPlan(t, "M3b.7", "mcp-server", "resync", sid)

	if plan := mcpOK(t, "M3b.7", "mcp-server", "resync", sid, "--dry-run"); !strings.Contains(fmtJSON(plan["notes"]), "3 tool(s)") {
		t.Fatal("the resync plan does not count the server's 3 tools")
	}

	for run := 1; run <= 2; run++ {
		out := mcpConfirm(t, "M3b.7", "mcp-server", "resync", sid)
		if out["status"] != "resynced" || out["toolCount"] != float64(3) {
			t.Fatalf("resync %d: %v, toolCount %v", run, out["status"], out["toolCount"])
		}

		after, descs := mcpToolNames(t, "M3b.7", sid)
		if len(after) != 3 || after["tool1"] != ids["tool1"] || after["tool2"] != ids["tool2"] || after["tool3"] == "" || descs["tool1"] != "Tool 1" {
			t.Fatalf("resync %d read-back: %d tools, ids kept %t, local edit overwritten %t", run, len(after),
				after["tool1"] == ids["tool1"] && after["tool2"] == ids["tool2"], descs["tool1"] == "Tool 1")
		}

		mcpExit(t, "M3b.7", 5, "mcp-server", "tool", "get", sid, hand)
	}
}

// m3b5UpdateEscalates: a new endpoint repoints the server, so update is
// dangerous (exit 2 without a token, nothing written); confirmed, get shows
// the new endpoint; the same file again is unchanged with no write.
func m3b5UpdateEscalates(t *testing.T, sid string) {
	t.Helper()

	ep := mcpFile(t, "endpoint.json", map[string]any{"extensions": map[string]any{"endpoint": "https://example.com/mcp-moved"}})

	mcpDangerousPlan(t, "M3b.5", "mcp-server", "update", sid, "-f", ep)

	if out := mcpConfirm(t, "M3b.5", "mcp-server", "update", sid, "-f", ep); out["status"] != "updated" {
		t.Fatalf("update endpoint: %v", out["status"])
	}

	got := mcpOK(t, "M3b.5", "mcp-server", "get", sid)
	if ext, _ := got["extensions"].(map[string]any); ext["endpoint"] != "https://example.com/mcp-moved" {
		t.Fatal("get does not show the new endpoint")
	}

	mcpIdempotent(t, "M3b.5", "mcp-server", "update", sid, "-f", ep)
}

// m3b5FromAPIs: a dry run writes nothing; the import reports the tool ids,
// read back from the catalog, and their apim-api source; the server does
// not list them and does not own them (tool get under it is exit 5); the
// same request again is exit 6 and stores nothing.
func m3b5FromAPIs(t *testing.T, sid, req string, n int) {
	t.Helper()

	args := []string{"mcp-server", "tool", "import-from-apis", sid, "-f", req}

	if plan := mcpOK(t, "M3b.5", append(args, "--dry-run")...); !strings.Contains(fmtJSON(plan["notes"]), "not tools of this server") {
		t.Fatal("the import-from-apis plan does not say where the tools go")
	}

	out := mcpOK(t, "M3b.5", args...)
	toolIDs, _ := out["toolIds"].([]any)

	if out["tools"] != float64(n) || len(toolIDs) != n || mcpLen(out["sourceIds"]) != 1 || out["attachedToServer"] != false {
		t.Fatalf("import-from-apis: %v tool(s), %d id(s), %d source(s), attached %v", out["tools"], len(toolIDs), mcpLen(out["sourceIds"]), out["attachedToServer"])
	}

	first, _ := toolIDs[0].(string)

	if item := mcpOK(t, "M3b.5", "catalog", "item", "get", first); !strings.Contains(fmtJSON(item), first) {
		t.Fatal("catalog item get does not read the imported tool back")
	}

	if tools := mcpOK(t, "M3b.5", "mcp-server", "tools", sid, "--all"); mcpLen(tools["data"]) != 0 {
		t.Fatalf("the server lists %d tool(s) after import-from-apis, want 0 (AIM does not attach them)", mcpLen(tools["data"]))
	}

	mcpExit(t, "M3b.5", 5, "mcp-server", "tool", "get", sid, first)

	r := mcpRun(t, "M3b.5", args...)
	if r.Code != 6 || !strings.Contains(r.Stderr, "nothing was stored") {
		t.Fatalf("import-from-apis rerun: exit %d, want 6 (nothing stored)", r.Code)
	}

	if left := m3b5APISources(t); len(left) != 1 {
		t.Fatalf("apim-api sources of this run after the rerun: %d, want 1", len(left))
	}

	mcpOK(t, "M3b.5", "catalog", "item", "get", first)
}
