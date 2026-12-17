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

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/mcpcli"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r1s4 (spike WP3-COMPL-13b): the unit-test classes (route,
// refusal, read-back, errors, output) of the prompt and resource leaves,
// import-entry (with its W -> D escalation) and test-connection.

// child is a prompt or resource of server parent; ident is its name (uri
// for a resource).
func child(kind, id, parent, ident, desc string) string {
	key := "name"
	if kind == "resource" {
		key = "uri"
	}

	return `{"id":"` + id + `","sourceId":"src1","parentId":"` + parent + `","entityId":"mcp-` + kind + `.w.` + id +
		`","definition":{"` + key + `":"` + ident + `","name":"` + ident + `","description":"` + desc + `"}}`
}

var s4Kinds = map[string]struct{ plural, ident, other string }{
	"prompt":   {"prompts", "summarise", "SUMMARISE"},
	"resource": {"resources", "file:///a", "file:///a"},
}

func TestPromptAndResourceGetRoutesOutputsAndParent(t *testing.T) {
	for kind, k := range s4Kinds {
		path := aimP + "/catalog/mcp-servers/s1/" + k.plural + "/c1"

		for _, format := range []string{"json", "yaml", "table", "id"} {
			s := mcpclitest.New().On("GET", path, child(kind, "c1", "s1", k.ident, "d"))
			e := s.Factory(format)

			if err := e.Run(NewMCPServerCmd, kind, "get", "s1", "c1"); err != nil || e.Out.Len() == 0 {
				t.Fatalf("%s get -o %s: %v", kind, format, err)
			}

			mcpclitest.WantCalls(t, s, "GET "+path)
		}

		for name, body := range map[string]string{"another server": child(kind, "c1", "s2", k.ident, "d"), "missing": "!404"} {
			s := mcpclitest.New().On("GET", path, body)
			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, kind, "get", "s1", "c1")); code != 5 {
				t.Fatalf("%s get of a child of %s: exit %d, want 5", kind, name, code)
			}
		}
	}
}

func TestPromptAndResourceAddRouteRefusalsErrorsAndReadBack(t *testing.T) {
	for kind, k := range s4Kinds {
		def := writeFile(t, kind+".json", `{"name":"`+k.ident+`","uri":"`+k.ident+`","description":"d"}`)
		list := aimP + "/catalog/mcp-servers/s1/" + k.plural
		base := func() *mcpclitest.Server {
			return mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
				On("GET", list, page(child(kind, "c0", "s1", "other", "d")))
		}

		s := base().On("POST", list, `{"id":"c1"}`).On("GET", list+"/c1", child(kind, "c1", "s1", k.ident, "d"))
		e := s.Factory("json")

		if err := e.Run(NewMCPServerCmd, kind, "add", "s1", "-f", def); err != nil {
			t.Fatalf("%s add: %v", kind, err)
		}

		mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers/s1", "GET "+list+"?page=1&perPage=100", "POST "+list, "GET "+list+"/c1")

		if b := s.Body(t, "POST", list); b["sourceId"] != "src1" || b["parentId"] != "s1" {
			t.Fatalf("%s add body ids = %v %v", kind, b["sourceId"], b["parentId"])
		}

		if a := mcpclitest.Action(t, e); a["status"] != "created" || a["name"] != k.ident || a["server"] != "s1" {
			t.Fatalf("%s add action = %v", kind, a)
		}

		// A taken name (a prompt in any case) or uri is exit 6 before any
		// write, the dry run too (AIM would answer 500, PG-WP3-4).
		taken := base().On("GET", list, page(child(kind, "c0", "s1", k.other, "d")))
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			args := append([]string{kind, "add", "s1", "-f", def}, extra...)
			if code := mcpclitest.Code(taken.Factory("json").Run(NewMCPServerCmd, args...)); code != 6 || len(taken.Mutating()) != 0 {
				t.Fatalf("%s add of a taken %s %v: exit %d, mutating %v", kind, k.ident, extra, code, taken.Mutating())
			}
		}

		// A definition without its identity key is exit 2, no write.
		bare := writeFile(t, kind+"-bare.json", `{"description":"d"}`)
		if code := mcpclitest.Code(base().Factory("json").Run(NewMCPServerCmd, kind, "add", "s1", "-f", bare)); code != 2 {
			t.Fatalf("%s add without its key: exit %d, want 2", kind, code)
		}

		for post, want := range map[string]int{"!400": 7, "!500": 9, `{}`: 6} {
			failing := base().On("POST", list, post)
			if code := mcpclitest.Code(failing.Factory("json").Run(NewMCPServerCmd, kind, "add", "s1", "-f", def)); code != want {
				t.Fatalf("%s add answered %s: exit %d, want %d", kind, post, code, want)
			}
		}

		wrong := base().On("POST", list, `{"id":"c1"}`).On("GET", list+"/c1", child(kind, "c1", "s2", k.ident, "d"))
		if code := mcpclitest.Code(wrong.Factory("json").Run(NewMCPServerCmd, kind, "add", "s1", "-f", def)); code != 5 {
			t.Fatalf("%s add read back under another parent: exit %d, want 5", kind, code)
		}

		missing := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s9", "!404")
		if code := mcpclitest.Code(missing.Factory("json").Run(NewMCPServerCmd, kind, "add", "s9", "-f", def)); code != 5 || len(missing.Mutating()) != 0 {
			t.Fatalf("%s add to a missing server: exit %d", kind, code)
		}
	}
}

func TestPromptAndResourceUpdateRouteReadBackRerunAndErrors(t *testing.T) {
	patch := writeFile(t, "p.json", `{"description":"d2"}`)

	for kind, k := range s4Kinds {
		path := aimP + "/catalog/mcp-servers/s1/" + k.plural + "/c1"
		cur, upd := child(kind, "c1", "s1", k.ident, "d"), child(kind, "c1", "s1", k.ident, "d2")

		s := mcpclitest.New().On("GET", path, cur, upd).On("PUT", path, `{}`)
		e := s.Factory("json")

		if err := e.Run(NewMCPServerCmd, kind, "update", "s1", "c1", "-f", patch); err != nil || mcpclitest.Action(t, e)["status"] != "updated" {
			t.Fatalf("%s update: %v", kind, err)
		}

		if b := s.Body(t, "PUT", path); b["parentId"] != "s1" || b["sourceId"] != "src1" || b["entityId"] != "mcp-"+kind+".w.c1" {
			t.Fatalf("%s PUT body ids = %v %v %v", kind, b["parentId"], b["sourceId"], b["entityId"])
		}

		// The same patch on the updated child sends nothing.
		again := mcpclitest.New().On("GET", path, upd)
		e = again.Factory("json")

		if err := e.Run(NewMCPServerCmd, kind, "update", "s1", "c1", "-f", patch); err != nil || len(again.Mutating()) != 0 ||
			mcpclitest.Action(t, e)["status"] != "unchanged" {
			t.Fatalf("%s update rerun: %v, mutating %v", kind, err, again.Mutating())
		}

		stale := mcpclitest.New().On("GET", path, cur).On("PUT", path, `{}`)
		if code := mcpclitest.Code(stale.Factory("json").Run(NewMCPServerCmd, kind, "update", "s1", "c1", "-f", patch)); code != 6 {
			t.Fatalf("%s update without the change read back: exit %d, want 6", kind, code)
		}

		for status, want := range map[int]int{400: 7, 404: 5, 500: 9} {
			failing := mcpclitest.New().On("GET", path, cur).Fail("PUT", path, status, `{}`)
			if code := mcpclitest.Code(failing.Factory("json").Run(NewMCPServerCmd, kind, "update", "s1", "c1", "-f", patch)); code != want {
				t.Fatalf("%s PUT %d: exit %d, want %d", kind, status, code, want)
			}
		}

		foreign := mcpclitest.New().On("GET", path, child(kind, "c1", "s2", k.ident, "d")).On("PUT", path, `{}`)
		if code := mcpclitest.Code(foreign.Factory("json").Run(NewMCPServerCmd, kind, "update", "s1", "c1", "-f", patch)); code != 5 || len(foreign.Mutating()) != 0 {
			t.Fatalf("%s update of another server's child: exit %d, mutating %v", kind, code, foreign.Mutating())
		}

		dry := mcpclitest.New().On("GET", path, cur)
		if plan := mcpclitest.Plan(t, dry, NewMCPServerCmd, kind, "update", "s1", "c1", "-f", patch); plan.Tier != cmdmeta.TierWrite || len(dry.Mutating()) != 0 {
			t.Fatalf("%s update plan tier %s", kind, plan.Tier)
		}
	}
}

func TestPromptAndResourceDeleteConfirmationReadBackAndRerun(t *testing.T) {
	for kind, k := range s4Kinds {
		path := aimP + "/catalog/mcp-servers/s1/" + k.plural + "/c1"
		cur := child(kind, "c1", "s1", k.ident, "d")
		s := mcpclitest.New().On("GET", path, cur).On("DELETE", path, ``)

		plan := mcpclitest.Plan(t, s, NewMCPServerCmd, kind, "delete", "s1", "c1")
		if plan.Tier != cmdmeta.TierDangerous || len(s.Mutating()) != 0 {
			t.Fatalf("%s delete plan tier %s, mutating %v", kind, plan.Tier, s.Mutating())
		}

		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, kind, "delete", "s1", "c1")); code != 2 || len(s.Mutating()) != 0 {
			t.Fatalf("%s delete without a token: exit %d", kind, code)
		}

		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, kind, "delete", "s1", "c1", "--confirm", plan.ConfirmToken)); code != 6 {
			t.Fatalf("%s still there after the DELETE: exit %d, want 6", kind, code)
		}

		s.On("GET", path, cur, "!404")

		e := s.Factory("json")
		if err := e.Run(NewMCPServerCmd, kind, "delete", "s1", "c1", "--confirm", plan.ConfirmToken); err != nil ||
			mcpclitest.Action(t, e)["status"] != "deleted" {
			t.Fatalf("%s delete: %v", kind, err)
		}

		gone := mcpclitest.New().On("GET", path, "!404")
		if code := mcpclitest.Code(gone.Factory("json").Run(NewMCPServerCmd, kind, "delete", "s1", "c1", "--confirm", plan.ConfirmToken)); code != 5 || len(gone.Mutating()) != 0 {
			t.Fatalf("%s second delete: exit %d", kind, code)
		}

		foreign := mcpclitest.New().On("GET", path, child(kind, "c1", "s2", k.ident, "d")).On("DELETE", path, ``)
		if code := mcpclitest.Code(foreign.Factory("json").Run(NewMCPServerCmd, kind, "delete", "s1", "c1", "--confirm", "x")); code != 5 || len(foreign.Mutating()) != 0 {
			t.Fatalf("%s delete of another server's child: exit %d, mutating %v", kind, code, foreign.Mutating())
		}
	}
}

const entryDoc = `{"kind":"mcp-server","version":1,"entityId":"mcp-server.w","definition":{"serverInfo":{"name":"w","version":"1"}},
	"extensions":{"endpoint":"https://a.example.com","transport":"sse"},"tools":[{"name":"a","inputSchema":{"type":"object"}}],
	"prompts":[{"name":"p"}]}`

// manualServer is a server stored from an entry (an mcp.manual source).
func manualServer() string {
	return `{"id":"s7","entityId":"mcp-server.w","sourceId":"src7","sourceKind":"mcp.manual","definition":{"serverInfo":{"name":"w","version":"1"}}}`
}

// heldExport is the export of a server that holds entryDoc (with the keys
// the server derives).
const heldExport = `{"kind":"mcp-server","version":1,"entityId":"mcp-server.w","definition":{"serverInfo":{"name":"w","version":"1"},
	"capabilities":{"tools":{}},"protocolVersion":"2025-11-25"},"extensions":{"endpoint":"https://a.example.com","transport":"sse",
	"protocolVersions":["2025-11-25"]},"tools":[{"name":"a","inputSchema":{"type":"object"},"description":""}],"prompts":[{"name":"p","arguments":[]}],"resources":[]}`

func entryServer(list, export string) *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers", list).
		On("GET", aimP+"/catalog/mcp-servers/s7", manualServer()).
		On("GET", aimP+"/catalog/mcp-servers/s7/_export", export).
		On("GET", aimP+"/catalog/mcp-servers/s7/(tools|prompts|resources)", page(`{"id":"x"}`))
}

// A new entry: W, POST _import, the names read back from the export.
func TestImportEntryNewRouteAndReadBack(t *testing.T) {
	file := writeFile(t, "e.json", entryDoc)
	s := entryServer(page(server("s1")), heldExport).On("POST", aimP+"/catalog/mcp-servers/_import", `{"server":{"id":"s7"},"created":true,"toolCount":1,"promptCount":1}`)

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "import-entry", "-f", file)
	if plan.Tier != cmdmeta.TierWrite || plan.Items[0].Action != "create" || len(s.Mutating()) != 0 {
		t.Fatalf("plan %s %s, mutating %v", plan.Tier, plan.Items[0].Action, s.Mutating())
	}

	for _, format := range []string{"json", "yaml", "table", "id"} {
		e := s.Factory(format)
		if err := e.Run(NewMCPServerCmd, "import-entry", "-f", file); err != nil || !strings.Contains(e.Out.String(), "s7") {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	// The export does not list the entry's prompt: a read-back mismatch.
	short := entryServer(page(server("s1")), `{"tools":[{"name":"a"}]}`).On("POST", aimP+"/catalog/mcp-servers/_import", `{"server":{"id":"s7"},"created":true}`)
	if code := mcpclitest.Code(short.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", file)); code != 6 {
		t.Fatalf("names not read back: exit %d, want 6", code)
	}

	for answer, want := range map[string]int{"!409": 6, "!400": 7} {
		failing := entryServer(page(server("s1")), heldExport).On("POST", aimP+"/catalog/mcp-servers/_import", answer)
		if code := mcpclitest.Code(failing.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", file)); code != want {
			t.Fatalf("_import %s: exit %d, want %d", answer, code, want)
		}
	}

	dup := entryServer(page(server("s1")), heldExport).Fail("POST", aimP+"/catalog/mcp-servers/_import", 500,
		`{"message":"entityId [mcp-server.w] is already used by another MCP server"}`)
	if code := mcpclitest.Code(dup.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", file)); code != 6 {
		t.Fatalf("duplicate 500: exit %d, want 6", code)
	}
}

// An entry the server already holds sends nothing, not even _parse.
func TestImportEntryHeldIsUnchanged(t *testing.T) {
	file := writeFile(t, "e.json", entryDoc)
	s := entryServer(page(manualServer()), heldExport)
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "import-entry", "-f", file); err != nil || mcpclitest.Action(t, e)["status"] != "unchanged" || len(s.Mutating()) != 0 {
		t.Fatalf("held entry: %v, mutating %v, out %s", err, s.Mutating(), e.Out.String())
	}

	// Without an entityId the server is found by the slug of the name.
	noID := writeFile(t, "n.json", strings.Replace(entryDoc, `"entityId":"mcp-server.w",`, "", 1))
	if err := s.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", noID); err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("held entry without entityId: %v, mutating %v", err, s.Mutating())
	}
}

// An entry that changes a stored server replaces it: dangerous, exit 2
// without a token (no _import), the plan counts what it replaces; the
// confirmed run reports updated and must answer the same server.
func TestImportEntryReplacementIsDangerous(t *testing.T) {
	changed := writeFile(t, "c.json", strings.Replace(entryDoc, `"prompts":[{"name":"p"}]`, `"prompts":[]`, 1))
	export := strings.Replace(heldExport, `"prompts":[{"name":"p","arguments":[]}]`, `"prompts":[]`, 1)
	s := entryServer(page(manualServer()), heldExport)

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "import-entry", "-f", changed)
	notes := strings.Join(plan.Notes, " ")

	if plan.Tier != cmdmeta.TierDangerous || plan.Items[0].Action != "update" || plan.Items[0].ID != "s7" ||
		!strings.Contains(notes, "become the entry's 1, 0 and 0") || !strings.Contains(notes, "are lost") {
		t.Fatalf("plan %s %+v, notes %v", plan.Tier, plan.Items[0], plan.Notes)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", changed)); code != 2 {
		t.Fatalf("no token: exit %d, want 2", code)
	}

	for _, m := range s.Mutating() {
		if strings.HasSuffix(m, "/_import") {
			t.Fatalf("imported without a token: %v", s.Mutating())
		}
	}

	s.On("POST", aimP+"/catalog/mcp-servers/_import", `{"server":{"id":"s7"},"created":false,"toolCount":1}`).
		On("GET", aimP+"/catalog/mcp-servers/s7/_export", heldExport, export)

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "import-entry", "-f", changed, "--confirm", plan.ConfirmToken); err != nil || mcpclitest.Action(t, e)["status"] != "updated" {
		t.Fatalf("confirmed: %v %s", err, e.Out.String())
	}

	other := entryServer(page(manualServer()), heldExport).
		On("POST", aimP+"/catalog/mcp-servers/_import", `{"server":{"id":"s8"},"created":false}`)
	if code := mcpclitest.Code(other.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", changed, "--confirm", plan.ConfirmToken)); code != 6 {
		t.Fatalf("answer names another server: exit %d, want 6", code)
	}
}

// An entry that names a server of another source (AIM: 409) is exit 6
// before any write, _parse included.
func TestImportEntryRefusesAServerOfAnotherSource(t *testing.T) {
	file := writeFile(t, "e.json", strings.Replace(entryDoc, "mcp-server.w", "mcp-server.weather", 1))
	s := entryServer(page(server("s1")), heldExport)

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		args := append([]string{"import-entry", "-f", file}, extra...)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 6 || len(s.Mutating()) != 0 {
			t.Fatalf("%v: exit %d, mutating %v", extra, code, s.Mutating())
		}
	}
}

func TestEntryHeldComparison(t *testing.T) {
	entry := mcpcli.Object([]byte(entryDoc))

	for name, tc := range map[string]struct {
		export string
		held   bool
	}{
		"derived keys":               {heldExport, true},
		"another description":        {strings.Replace(heldExport, `"description":""`, `"description":"x"`, 1), false},
		"a prompt more":              {strings.Replace(heldExport, `{"name":"p","arguments":[]}`, `{"name":"p"},{"name":"q"}`, 1), false},
		"another endpoint":           {strings.Replace(heldExport, "https://a.example.com", "https://b.example.com", 1), false},
		"another entityId":           {strings.Replace(heldExport, `"entityId":"mcp-server.w"`, `"entityId":"mcp-server.v"`, 1), false},
		"a resource the entry lacks": {strings.Replace(heldExport, `"resources":[]`, `"resources":[{"uri":"file:///a"}]`, 1), false},
	} {
		if got := entryHeld(entry, mcpcli.Object([]byte(tc.export))); got != tc.held {
			t.Errorf("%s: held %t, want %t", name, got, tc.held)
		}
	}
}

func TestTestConnectionOutputsAndErrors(t *testing.T) {
	for _, format := range []string{"json", "yaml", "table", "id"} {
		s := testConnServer(map[string]any{"endpoint": "https://mcp.example.com/mcp"})
		e := s.Factory(format)

		if err := e.Run(NewMCPServerCmd, "test-connection", "--server", "s1"); err != nil || !strings.Contains(e.Out.String(), "src1") {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	for status, want := range map[int]int{400: 7, 500: 9} {
		s := testConnServer(map[string]any{"endpoint": "https://mcp.example.com/mcp"}).
			Fail("POST", aimP+"/catalog/sources/src1/imports/mcp-server/_test-connection", status, `{"technicalCode":"mcp.discovery.unauthorized"}`)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "test-connection", "--server", "s1")); code != want {
			t.Errorf("_test-connection %d: exit %d, want %d", status, code, want)
		}
	}

	missing := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s9", "!404")
	if code := mcpclitest.Code(missing.Factory("json").Run(NewMCPServerCmd, "test-connection", "--server", "s9")); code != 5 || len(missing.Mutating()) != 0 {
		t.Fatalf("missing server: exit %d", code)
	}
}
