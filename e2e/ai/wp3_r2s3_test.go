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
)

// WP3 completion r2s3 (live, spike WP3-R2S3-1): AIM stores a tool renamed to
// another tool's name, a server renamed to another server's name and a bogus
// transport, and drops an unknown extensions key (PG-WP3-13/14). gctl refuses
// the first three before any write and reports the fourth after it.

// wp3ServerName reads a server's display name through the CLI.
func wp3ServerName(t *testing.T, id, sid string) string {
	t.Helper()

	got := wp3OK(t, id, "mcp-server", "get", sid)
	def, _ := got["definition"].(map[string]any)
	si, _ := def["serverInfo"].(map[string]any)
	name, _ := si["name"].(string)

	return name
}

// m3b1ToolRenameRefused: tool update of t3 to the name of an upstream tool
// (as given, upper case, as a slug) is exit 6 with no write; t3 keeps its
// name.
func m3b1ToolRenameRefused(t *testing.T, sid, t3 string) {
	t.Helper()

	ids, _ := wp3ToolNames(t, "M3b.1", sid)

	taken := ""
	for name, id := range ids {
		if id != t3 {
			taken = name
		}
	}

	if taken == "" {
		t.Fatal("no upstream tool to collide with")
	}

	for i, name := range []string{taken, strings.ToUpper(taken), strings.ToUpper(taken) + "!"} {
		patch := wp3File(t, "rename"+string(rune('a'+i))+".json", map[string]any{"name": name})
		wp3Refused(t, "M3b.1", 6, "mcp-server", "tool", "update", sid, t3, "-f", patch)
	}

	if now, _ := wp3ToolNames(t, "M3b.1", sid); now[runPrefix()+"t3"] != t3 || len(now) != len(ids) {
		t.Fatal("the refused renames changed the tools")
	}
}

// m3b1ServerUpdateChecks on the imported server sid while the import-entry
// server other exists: a rename to other's name (as given, upper case) is
// exit 6 and a bogus transport exit 2, both with no write; an extensions key
// AIM does not know is written, dropped by AIM and reported (exit 6); the
// server keeps its name and transport.
func m3b1ServerUpdateChecks(t *testing.T, sid, other string) {
	t.Helper()

	otherName, before := wp3ServerName(t, "M3b.1", other), wp3ServerName(t, "M3b.1", sid)

	for i, name := range []string{otherName, strings.ToUpper(otherName)} {
		patch := wp3File(t, "srename"+string(rune('a'+i))+".json", map[string]any{"definition": map[string]any{"serverInfo": map[string]any{"name": name}}})
		wp3Refused(t, "M3b.1", 6, "mcp-server", "update", sid, "-f", patch)
	}

	bogus := wp3File(t, "bogus.json", map[string]any{"extensions": map[string]any{"transport": "bogus"}})
	wp3Refused(t, "M3b.1", 2, "mcp-server", "update", sid, "-f", bogus)

	unknown := wp3File(t, "unknown.json", map[string]any{"extensions": map[string]any{"drE2eUnknownKey": "x"}})
	if r := wp3Run(t, "M3b.1", "mcp-server", "update", sid, "-f", unknown); r.Code != 6 || !strings.Contains(r.Stderr, "does not read back as sent") {
		t.Fatalf("update with an unknown extensions key: exit %d, want 6 (read-back)", r.Code)
	}

	_, raw := rawGet(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid))
	if strings.Contains(string(raw), "drE2eUnknownKey") {
		t.Fatal("AIM stored the unknown extensions key (the spike said it drops it)")
	}

	got := wp3OK(t, "M3b.1", "mcp-server", "get", sid)
	if ext, _ := got["extensions"].(map[string]any); ext["transport"] != "http" || wp3ServerName(t, "M3b.1", sid) != before {
		t.Fatalf("server after the refusals: transport %v, name kept %t", ext["transport"], wp3ServerName(t, "M3b.1", sid) == before)
	}
}

// m3b5ServerRename: a rename to a free name plans W with the kept entityId
// in a note, reads back (get shows the new name, the same entityId), reruns
// with no write, and renames back.
func m3b5ServerRename(t *testing.T, sid, name string) {
	t.Helper()

	entity := wp3Str(wp3OK(t, "M3b.5", "mcp-server", "get", sid), "entityId")
	renamed := wp3File(t, "renamed.json", map[string]any{"definition": map[string]any{"serverInfo": map[string]any{"name": name + "-v2"}}})

	plan := wp3OK(t, "M3b.5", "mcp-server", "update", sid, "-f", renamed, "--dry-run")
	if notes := wp3Notes(plan); plan["tier"] != "write" || !strings.Contains(notes, "is kept") || !strings.Contains(notes, name+"-v2") {
		t.Fatalf("rename plan: tier %v", plan["tier"])
	}

	if out := wp3OK(t, "M3b.5", "mcp-server", "update", sid, "-f", renamed); out["status"] != "updated" || out["name"] != name+"-v2" {
		t.Fatalf("rename: %v", out["status"])
	}

	if got := wp3OK(t, "M3b.5", "mcp-server", "get", sid); wp3Str(got, "entityId") != entity || wp3ServerName(t, "M3b.5", sid) != name+"-v2" {
		t.Fatalf("after the rename: entityId kept %t", wp3Str(got, "entityId") == entity)
	}

	wp3Idempotent(t, "M3b.5", "mcp-server", "update", sid, "-f", renamed)

	back := wp3File(t, "back.json", map[string]any{"definition": map[string]any{"serverInfo": map[string]any{"name": name}}})
	if out := wp3OK(t, "M3b.5", "mcp-server", "update", sid, "-f", back); out["name"] != name {
		t.Fatalf("rename back: %v", out["name"])
	}
}
