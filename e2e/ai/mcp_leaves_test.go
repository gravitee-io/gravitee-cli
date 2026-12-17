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
	"slices"
	"strings"
	"testing"
)

// WP3 completion r1s2 (live): every leaf of the session goes create ->
// read-back -> rerun -> teardown, with the refusals and escalations of its
// tier. Called from M3b.1, M3b.2/M3b.4 and M3b.5.

// wp3NonPersisting are the documented non-persisting POSTs (fence_wp3).
var wp3NonPersisting = []string{"/_verify/paths", "/_import/preview", "/catalog/sources/_discover", "/mcp-servers/_parse"}

// wp3PersistingWrites counts this test's forwarded writes from index from,
// leaving out the documented non-persisting POSTs.
func wp3PersistingWrites(t *testing.T, from int) int {
	t.Helper()

	recs := requestsOf(t)
	n := 0

	for _, r := range recs[min(from, len(recs)):] {
		if r.Method == http.MethodGet || r.Blocked || slices.ContainsFunc(wp3NonPersisting, func(s string) bool { return strings.HasSuffix(r.Path, s) }) {
			continue
		}

		n++
	}

	return n
}

// wp3Refused runs a write that must exit want and persist nothing.
func wp3Refused(t *testing.T, id string, want int, args ...string) {
	t.Helper()

	_, mark := wp3Writes(t, 0)

	if r := wp3Run(t, id, args...); r.Code != want {
		first, _, _ := strings.Cut(r.Stderr, "\n")
		t.Fatalf("%s %v: exit %d, want %d: %.200s", id, args[:min(len(args), 3)], r.Code, want, first)
	}

	if n := wp3PersistingWrites(t, mark); n != 0 {
		t.Fatalf("%s %v: %d persisting write(s) after a refusal", id, args[:min(len(args), 3)], n)
	}
}

// wp3DangerousPlan requires a dry run whose plan is dangerous, and a run
// without a token to exit 2 and persist nothing.
func wp3DangerousPlan(t *testing.T, id string, args ...string) {
	t.Helper()

	if plan := wp3OK(t, id, append(args, "--dry-run")...); plan["tier"] != "dangerous" {
		t.Fatalf("%s %v --dry-run: tier %v, want dangerous", id, args[:min(len(args), 3)], plan["tier"])
	}

	wp3Refused(t, id, 2, args...)
}

// m3b2HumanApproval: enable -> get true -> rerun 0 writes -> disable (D)
// refused without a token -> confirmed -> get false -> rerun 0 writes.
func m3b2HumanApproval(t *testing.T, id string) {
	t.Helper()

	if ha := wp3OK(t, "M3b.2", "mcp-proxy", "human-approval", "get", id); ha["enabled"] != false {
		t.Fatalf("human approval starts %v", ha["enabled"])
	}

	if out := wp3OK(t, "M3b.2", "mcp-proxy", "human-approval", "enable", id); out["enabled"] != true || out["status"] != "human-approval-enabled" {
		t.Fatalf("human-approval enable: %v", out)
	}

	if ha := wp3OK(t, "M3b.2", "mcp-proxy", "human-approval", "get", id); ha["enabled"] != true {
		t.Fatalf("get after enable: %v", ha["enabled"])
	}

	wp3Idempotent(t, "M3b.2", "mcp-proxy", "human-approval", "enable", id)
	wp3Refused(t, "M3b.2", 2, "mcp-proxy", "human-approval", "disable", id)

	if out := wp3Confirm(t, "M3b.2", "mcp-proxy", "human-approval", "disable", id); out["enabled"] != false || out["status"] != "human-approval-disabled" {
		t.Fatalf("human-approval disable: %v", out)
	}

	if ha := wp3OK(t, "M3b.2", "mcp-proxy", "human-approval", "get", id); ha["enabled"] != false {
		t.Fatalf("get after disable: %v", ha["enabled"])
	}

	// A disable of a disabled proxy needs no token and writes nothing.
	wp3Idempotent(t, "M3b.2", "mcp-proxy", "human-approval", "disable", id)
}

// m3b2ProtocolVersions: set --section protocol-versions -> get shows the
// set -> rerun (same set, any order) 0 writes.
func m3b2ProtocolVersions(t *testing.T, id string) {
	t.Helper()

	pv := wp3File(t, "pv.json", map[string]any{"supportedProtocolVersions": []string{"2025-11-25", "2025-06-18"}})

	if out := wp3OK(t, "M3b.2", "mcp-proxy", "set", id, "--section", "protocol-versions", "-f", pv); out["status"] != "updated" {
		t.Fatalf("set protocol-versions: %v", out["status"])
	}

	got := wp3OK(t, "M3b.2", "mcp-proxy", "get", id)

	vs, _ := got["supportedProtocolVersions"].([]any)
	if len(vs) != 2 || !slices.Contains(vs, any("2025-06-18")) || !slices.Contains(vs, any("2025-11-25")) {
		t.Fatalf("get after set protocol-versions: %v", vs)
	}

	reordered := wp3File(t, "pv2.json", map[string]any{"supportedProtocolVersions": []string{"2025-06-18", "2025-11-25"}})
	wp3Idempotent(t, "M3b.2", "mcp-proxy", "set", id, "--section", "protocol-versions", "-f", reordered)
}

// m3b2Duplicate: duplicate -> get the copy (new path, the source's name)
// -> rerun on the same path exit 6, nothing written -> delete the copy.
func m3b2Duplicate(t *testing.T, id, name string) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	args := []string{"mcp-proxy", "duplicate", id, "--context-path", "/" + p + "dup"}

	dup := wp3OK(t, "M3b.2", args...)

	dupID := wp3Str(dup, "id")
	if dupID == "" || dupID == id || dup["sourceId"] != id || dup["status"] != "duplicated" {
		t.Fatalf("duplicate: %v", dup)
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(dupID), &deleted)

	got := wp3OK(t, "M3b.2", "mcp-proxy", "get", dupID)
	if got["contextPath"] != "/"+p+"dup" || got["name"] != name {
		t.Fatalf("get of the copy: contextPath %v, name kept %t", got["contextPath"], got["name"] == name)
	}

	wp3Refused(t, "M3b.2", 6, args...)

	wp3Confirm(t, "M3b.2", "mcp-proxy", "delete", dupID)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(dupID))
}

// m3bKeylessEscalations (07 T7, W -> D live): a keyless proxy (created with
// a token, never deployed) makes its duplicate and the import of its export
// dangerous; nothing is written without a token. Then it is deleted.
func m3bKeylessEscalations(t *testing.T) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	create := append(m3bProxyBody(p+"kl"), "--plan-security", "keyless", "--no-deploy")

	wp3DangerousPlan(t, "M3b.2", create...)

	kl := wp3Confirm(t, "M3b.2", create...)

	kid := wp3Str(kl, "id")
	if kid == "" {
		t.Fatalf("keyless create: %v", kl["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(kid), &deleted)

	wp3DangerousPlan(t, "M3b.2", "mcp-proxy", "duplicate", kid, "--context-path", "/"+p+"kldup")

	r := runCLI(t, "M3b.4", CLIOpts{}, "gctl", "ai", "mcp-proxy", "export", kid, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("export of the keyless proxy: exit %d", r.Code)
	}

	file := wp3File(t, "kl-import.json", m3bRenamedExport(t, r.Stdout, p+"klimp"))
	wp3DangerousPlan(t, "M3b.4", "mcp-proxy", "import", "-f", file)

	wp3Confirm(t, "M3b.2", "mcp-proxy", "delete", kid)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(kid))
}

// m3bRenamedExport turns an export into an importable copy named name.
func m3bRenamedExport(t *testing.T, export, name string) map[string]any {
	t.Helper()

	var env map[string]any
	if err := json.Unmarshal([]byte(export), &env); err != nil {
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

	return env
}

// m3b4ImportRerunAndReimport: the imported copy reads back by name; the
// same file again exits 6 (mcp.proxy.already_exists) with nothing stored;
// reimport (D) is refused without a token, then a changed description reads
// back, and a second reimport of the same file runs again (not idempotent
// by design: every confirmed run sends the whole definition).
func m3b4ImportRerunAndReimport(t *testing.T, iid, name, file string, env map[string]any) {
	t.Helper()

	if got := wp3OK(t, "M3b.4", "mcp-proxy", "get", iid); got["name"] != name {
		t.Fatalf("get of the import: name kept %t", got["name"] == name)
	}

	wp3Refused(t, "M3b.4", 6, "mcp-proxy", "import", "-f", file)
	wp3Refused(t, "M3b.4", 2, "mcp-proxy", "reimport", iid, "-f", file)

	api, _ := env["api"].(map[string]any)
	api["description"] = "dr-e2e reimported"
	changed := wp3File(t, "reimport.json", env)

	for range 2 {
		if out := wp3Confirm(t, "M3b.4", "mcp-proxy", "reimport", iid, "-f", changed); out["status"] != "reimported" {
			t.Fatalf("reimport: %v", out["status"])
		}

		if got := wp3OK(t, "M3b.4", "mcp-proxy", "get", iid); got["description"] != "dr-e2e reimported" {
			t.Fatal("get after reimport does not show the new description")
		}
	}
}

// m3b1ServerImportRerun: the server reads back with get; an import under the
// same name without --source exits 6 and stores nothing (AIM would hand
// back the existing source and replace its server); with --source the plan
// is dangerous, a run without a token stores nothing, and the confirmed
// re-import replaces the same server (status reimported, same id).
func m3b1ServerImportRerun(t *testing.T, upURL, sid, sourceID, name string) {
	t.Helper()

	if got := wp3OK(t, "M3b.1", "mcp-server", "get", sid); wp3Str(got, "id") != sid || wp3Str(got, "sourceId") != sourceID ||
		!strings.Contains(fmtJSON(got), name) {
		t.Fatalf("get after import: %v", wp3Str(got, "id"))
	}

	base := []string{"mcp-server", "import", "--url", upURL, "--discover-locally", "--name", name}
	wp3Refused(t, "M3b.1", 6, base...)

	again := append(base, "--source", sourceID)
	wp3DangerousPlan(t, "M3b.1", again...)

	out := wp3Confirm(t, "M3b.1", again...)
	if out["status"] != "reimported" || wp3Str(out, "id") != sid || out["toolCount"] != float64(2) {
		t.Fatalf("re-import into the source: status %v, same id %t, tools %v", out["status"], wp3Str(out, "id") == sid, out["toolCount"])
	}
}

// m3b1DeleteServer: delete (D) is refused without a token, its plan names
// the mcp.server source that goes with the server, then the server and its
// source are gone and get exits 5.
func m3b1DeleteServer(t *testing.T, sid, sourceID string) {
	t.Helper()

	aim := gammaBase + "/modules/aim"

	wp3Refused(t, "M3b.1", 2, "mcp-server", "delete", sid)

	if plan := wp3OK(t, "M3b.1", "mcp-server", "delete", sid, "--dry-run"); !strings.Contains(fmtJSON(plan["notes"]), "catalog source "+sourceID) {
		t.Fatal("the delete plan does not name the mcp.server source that goes with the server")
	}

	wp3Confirm(t, "M3b.1", "mcp-server", "delete", sid)

	wp3Gone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid))
	wp3Gone(t, aim+"/catalog/sources/"+url.PathEscape(sourceID))

	if r := wp3Run(t, "M3b.1", "mcp-server", "get", sid); r.Code != 5 {
		t.Fatalf("get after delete: exit %d, want 5", r.Code)
	}
}

// m3b5CreateRerun: the created server reads back; a second create
// of the same name exits 6 before any write (AIM would answer 500,
// PG-WP3-3); delete is refused without a token.
func m3b5CreateRerun(t *testing.T, sid, sourceID, name string) {
	t.Helper()

	if got := wp3OK(t, "M3b.5", "mcp-server", "get", sid); wp3Str(got, "sourceId") != sourceID || !strings.Contains(fmtJSON(got), name) {
		t.Fatalf("get after create: source matches %t", wp3Str(got, "sourceId") == sourceID)
	}

	wp3Refused(t, "M3b.5", 6, "mcp-server", "create", "--name", name, "--source", sourceID, "--url", "https://example.com/mcp")
	wp3Refused(t, "M3b.5", 6, "mcp-server", "create", "--name", strings.ToUpper(name), "--source", sourceID, "--url", "https://example.com/mcp")
	wp3Refused(t, "M3b.5", 2, "mcp-server", "delete", sid)
}

// m3b5OwnSource creates the run's own mcp.server catalog source for the
// hand-made server (never a manual source: that kind is an environment
// singleton, and a create answers 200 with the existing one, WP5 incident).
// It refuses to continue unless the answer is a source this run made.
func m3b5OwnSource(t *testing.T, name string) string {
	t.Helper()

	aim := gammaBase + "/modules/aim"

	before := map[string]bool{}

	_, list := rawGet(t, aim+"/catalog/sources?page=1&perPage=200")

	var page struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	if err := json.Unmarshal(list, &page); err != nil || page.Pagination.TotalCount > len(page.Data) {
		t.Fatalf("catalog sources: cannot read all %d", page.Pagination.TotalCount)
	}

	for _, s := range page.Data {
		before[s.ID] = true
	}

	status, out := rawDoJSON(t, http.MethodPost, aim+"/catalog/sources",
		map[string]any{"sourceKind": "mcp.server", "definition": map[string]any{"type": "mcp-gateway", "name": name}})

	var src struct {
		ID         string `json:"id"`
		SourceKind string `json:"sourceKind"`
		Definition struct {
			Name string `json:"name"`
		} `json:"definition"`
	}

	if status != http.StatusCreated || json.Unmarshal(out, &src) != nil || src.ID == "" || before[src.ID] ||
		src.SourceKind != "mcp.server" || src.Definition.Name != name {
		t.Fatalf("own mcp.server source: %d, new %t", status, src.ID != "" && !before[src.ID])
	}

	t.Cleanup(func() {
		// Deleting its server already removed it (cascade): 404 is fine.
		code, _ := rawDoJSON(t, http.MethodDelete, aim+"/catalog/sources/"+url.PathEscape(src.ID), nil)
		t.Logf("delete own mcp.server source: %d", code)
	})

	return src.ID
}
