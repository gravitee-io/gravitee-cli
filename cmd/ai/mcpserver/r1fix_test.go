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

package mcpserver

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion round 1 fixer: regression tests for SEC-WP3C1-01..03.

// storedEntryServer is a server stored from an entry whose AIM slug is not
// gctl's slug of its name.
func storedEntryServer(id, name, aimSlug string) string {
	return `{"id":"` + id + `","entityId":"mcp-server.` + aimSlug + `","slug":"` + aimSlug + `","sourceId":"src7","sourceKind":"mcp.manual",` +
		`"definition":{"serverInfo":{"name":"` + name + `","version":"1"}}}`
}

// entryNamed is entryDoc without an entityId, under another name.
func entryNamed(t *testing.T, name string) string {
	t.Helper()

	doc := strings.Replace(entryDoc, `"entityId":"mcp-server.w",`, "", 1)

	return writeFile(t, "e.json", strings.Replace(doc, `"name":"w"`, `"name":"`+name+`"`, 1))
}

// SEC-WP3C1-01: an entry without an entityId whose AIM slug differs from
// gctl's guess ('_' kept, non-ASCII kept) is still found, so the
// replacement is dangerous: exit 2 without a token and no _import.
func TestImportEntryFindsTheServerAIMWouldReplace(t *testing.T) {
	for _, tc := range []struct{ name, aimSlug string }{{"my_srv", "my_srv"}, {"Météo", "météo"}, {"MY_SRV", "my_srv"}} {
		stored := storedEntryServer("s7", strings.ToLower(tc.name), tc.aimSlug)
		s := entryServer(page(stored), heldExport)
		file := entryNamed(t, tc.name)

		plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "import-entry", "-f", file)
		if plan.Tier != cmdmeta.TierDangerous || plan.Items[0].Action != "update" || plan.Items[0].ID != "s7" {
			t.Fatalf("%q: plan %s %+v", tc.name, plan.Tier, plan.Items[0])
		}

		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", file)); code != 2 {
			t.Fatalf("%q without a token: exit %d, want 2", tc.name, code)
		}

		for _, m := range s.Mutating() {
			if strings.HasSuffix(m, "/_import") {
				t.Fatalf("%q imported without a token: %v", tc.name, s.Mutating())
			}
		}
	}
}

// SEC-WP3C1-01: two servers that both answer to the entry's name are exit 6
// before any write (the CLI cannot tell which one AIM replaces).
func TestImportEntryRefusesAnAmbiguousName(t *testing.T) {
	s := entryServer(page(storedEntryServer("s7", "my_srv", "my_srv"), storedEntryServer("s8", "my srv", "my-srv")), heldExport)

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		args := append([]string{"import-entry", "-f", entryNamed(t, "my_srv")}, extra...)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 6 || len(s.Mutating()) != 0 {
			t.Fatalf("%v: exit %d, mutating %v", extra, code, s.Mutating())
		}
	}
}

// SEC-WP3C1-01: a run planned as a new server whose answer says created
// false (AIM replaced a server the plan did not name) is exit 6, never
// "updated" with exit 0.
func TestImportEntryPlannedAsNewThatReplacesIsAMismatch(t *testing.T) {
	file := entryNamed(t, "fresh")
	s := entryServer(page(server("s1")), heldExport).
		On("POST", aimP+"/catalog/mcp-servers/_import", `{"server":{"id":"s7"},"created":false,"toolCount":1}`)

	if plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "import-entry", "-f", file); plan.Tier != cmdmeta.TierWrite {
		t.Fatalf("plan tier %s, want write", plan.Tier)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", file)); code != 6 {
		t.Fatalf("created:false without a target: exit %d, want 6", code)
	}
}

// truncatedServers is a server list cut at the fetch cap.
func truncatedServers() string {
	items := make([]string, 0, 10001)
	for range 10001 {
		items = append(items, `{"id":"x","sourceId":"other","entityId":"mcp-server.x"}`)
	}

	return `{"data":[` + strings.Join(items, ",") + `],"pagination":{"page":1,"perPage":10001,"totalCount":20000}}`
}

// SEC-WP3C1-03: a server list cut at the fetch cap cannot prove a source
// holds no server or a name is free: refused (exit 8), no write.
func TestTruncatedServerListIsRefused(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", truncatedServers())
	f := s.Factory("json").F

	for name, call := range map[string]func() error{
		"serversOfSource": func() error { _, err := serversOfSource(f, "src1"); return err },
		"takenServer":     func() error { _, err := takenServer(f, "weather"); return err },
		"entryTarget":     func() error { _, err := entryTarget(f, map[string]any{"entityId": "mcp-server.w"}); return err },
	} {
		if code := clierr.Classify(call()).Code; code != clierr.CodeUnsupported {
			t.Fatalf("%s: code %d, want %d", name, code, clierr.CodeUnsupported)
		}
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", writeFile(t, "e.json", entryDoc))); code != 8 ||
		len(s.Mutating()) != 0 {
		t.Fatalf("import-entry over a truncated list: exit %d, mutating %v", code, s.Mutating())
	}
}

// SEC-WP3C1-02: a server id that is unsafe to paste into a shell never
// reaches a hint; a plain id still does.
func TestHintsNeverCarryAnUnsafeServerID(t *testing.T) {
	const bad = `x'; rm -rf ~ #`

	hint := func(err error) string { return clierr.Classify(err).Hint }

	if h := hint(requireFreeSourceName(map[string]string{bad: "n"}, "n")); strings.Contains(h, bad) || !strings.Contains(h, "<sourceId>") {
		t.Fatalf("source hint = %q", h)
	}

	if h := hint(requireFreeSourceName(map[string]string{"src-1": "n"}, "n")); !strings.Contains(h, "--source src-1") {
		t.Fatalf("plain source hint = %q", h)
	}

	if h := hint(foreignTarget(map[string]any{"id": bad, "sourceKind": "mcp.server"})); strings.Contains(h, bad) || !strings.Contains(h, "<serverId>") {
		t.Fatalf("foreign target hint = %q", h)
	}

	child := `{"id":"` + strings.ReplaceAll(bad, `'`, `'`) + `","parentId":"s1","definition":{"name":"a"}}`
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools", page(child))

	if h := hint(requireFreeChild(s.Factory("json").F, "s1", gamma.MCPTools, "a", "")); strings.Contains(h, bad) || !strings.Contains(h, "<toolId>") {
		t.Fatalf("child hint = %q", h)
	}
}
