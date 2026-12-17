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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r1s3 (spikes WP3-COMPL-11/12): the unit-test classes (route,
// refusal, read-back, errors, output) of list, tools, prompts, resources,
// export, update, resync and the tool leaves get, add, update, delete and
// import-from-apis.

func tool(id, parent, name string) string {
	return `{"id":"` + id + `","sourceId":"src1","parentId":"` + parent + `","entityId":"mcp-tool.w.` + name +
		`","definition":{"name":"` + name + `","description":"Echo","inputSchema":{"type":"object"}}}`
}

// Routes and outputs of the reads, and the server read the child lists
// make first.
func TestReadLeavesRoutesAndOutputs(t *testing.T) {
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers", page(server("s1"))).
		On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page(tool("c1", "s1", "echo"))).
		On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool("c1", "s1", "echo")).
		On("GET", aimP+"/catalog/mcp-servers/s1/_export", `{"kind":"mcp-server","version":1,"tools":[{"name":"echo"}]}`)

	cases := map[string][]string{
		"list":      {"list", "--page", "2", "--per-page", "5"},
		"tools":     {"tools", "s1", "--page", "2", "--per-page", "5"},
		"prompts":   {"prompts", "s1"},
		"resources": {"resources", "s1"},
		"tool get":  {"tool", "get", "s1", "c1"},
		"export":    {"export", "s1"},
	}
	want := map[string][]string{
		"list":      {"GET " + aimP + "/catalog/mcp-servers?page=2&perPage=5"},
		"tools":     {"GET " + aimP + "/catalog/mcp-servers/s1", "GET " + aimP + "/catalog/mcp-servers/s1/tools?page=2&perPage=5"},
		"prompts":   {"GET " + aimP + "/catalog/mcp-servers/s1", "GET " + aimP + "/catalog/mcp-servers/s1/prompts?page=1&perPage=10"},
		"resources": {"GET " + aimP + "/catalog/mcp-servers/s1", "GET " + aimP + "/catalog/mcp-servers/s1/resources?page=1&perPage=10"},
		"tool get":  {"GET " + aimP + "/catalog/mcp-servers/s1/tools/c1"},
		"export":    {"GET " + aimP + "/catalog/mcp-servers/s1/_export"},
	}

	for name, args := range cases {
		for _, format := range []string{"json", "yaml", "table", "id"} {
			if name == "export" && format == "id" {
				continue // a document, not an object with an id
			}

			s.Reset()

			e := s.Factory(format)
			if err := e.Run(NewMCPServerCmd, args...); err != nil {
				t.Fatalf("%s -o %s: %v", name, format, err)
			}

			if format == "json" {
				mcpclitest.WantCalls(t, s, want[name]...)
			}

			if strings.Contains(e.Out.String(), canary) || e.Out.Len() == 0 {
				t.Fatalf("%s -o %s output = %q", name, format, e.Out.String())
			}
		}
	}

	for _, args := range [][]string{{"tools", "s1", "--page", "0"}, {"list", "--per-page", "0"}} {
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 2 {
			t.Fatalf("%v: exit %d, want 2", args, code)
		}
	}
}

// AIM lists the children of a missing server as an empty page: the CLI
// reads the server first and answers exit 5 without the list call.
func TestChildListsOfAMissingServerAreNotFound(t *testing.T) {
	for _, kind := range []string{"tools", "prompts", "resources"} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s9", "!404").
			On("GET", aimP+"/catalog/mcp-servers/s9/"+kind, page())

		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, kind, "s9")); code != 5 || len(s.Calls()) != 1 {
			t.Fatalf("%s of a missing server: exit %d, calls %v", kind, code, s.Calls())
		}
	}
}

// A child read under another server's path answers 200 on AIM: get, update
// and delete refuse a child whose parent is not the named server (exit 5,
// no write), and a catalog API tool (no parent) is not a server tool.
func TestChildOfAnotherServerIsNotFound(t *testing.T) {
	patch := writeFile(t, "p.json", `{"description":"x"}`)

	for name, body := range map[string]string{
		"another server": tool("c1", "s2", "echo"),
		"API tool":       `{"id":"c1","sourceId":"as1","sourceKind":"apim.api","definition":{"name":"getThing"}}`,
		"missing":        "!404",
	} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", body).
			On("PUT", aimP+"/catalog/mcp-servers/s1/tools/c1", `{}`).On("DELETE", aimP+"/catalog/mcp-servers/s1/tools/c1", ``)

		for _, args := range [][]string{
			{"tool", "get", "s1", "c1"}, {"tool", "update", "s1", "c1", "-f", patch}, {"tool", "delete", "s1", "c1", "--dry-run"},
			{"tool", "delete", "s1", "c1", "--confirm", "x"},
		} {
			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 5 || len(s.Mutating()) != 0 {
				t.Fatalf("%s %v: exit %d, mutating %v", name, args, code, s.Mutating())
			}
		}
	}
}

// tool add: route and body, a taken name refused before any write (dry run
// too), AIM errors, and the read-back.
func TestToolAddRouteRefusalsErrorsAndReadBack(t *testing.T) {
	def := writeFile(t, "t.json", `{"name":"Echo","inputSchema":{"type":"object"}}`)
	base := func() *mcpclitest.Server {
		return mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
			On("GET", aimP+"/catalog/mcp-servers/s1/tools", page(tool("c0", "s1", "other")))
	}

	s := base().On("POST", aimP+"/catalog/mcp-servers/s1/tools", `{"id":"c1"}`).
		On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool("c1", "s1", "Echo"))
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "tool", "add", "s1", "-f", def); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers/s1", "GET "+aimP+"/catalog/mcp-servers/s1/tools?page=1&perPage=100",
		"POST "+aimP+"/catalog/mcp-servers/s1/tools", "GET "+aimP+"/catalog/mcp-servers/s1/tools/c1")

	if a := mcpclitest.Action(t, e); a["status"] != "created" || a["name"] != "Echo" || a["server"] != "s1" {
		t.Fatalf("action = %v", a)
	}

	// A taken name (any case, same slug) is exit 6 before any write.
	for _, taken := range []string{"echo", "ECHO", "echo!"} {
		s := base().On("GET", aimP+"/catalog/mcp-servers/s1/tools", page(tool("c0", "s1", taken)))
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			args := append([]string{"tool", "add", "s1", "-f", def}, extra...)
			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 6 || len(s.Mutating()) != 0 {
				t.Fatalf("taken %q %v: exit %d, mutating %v", taken, extra, code, s.Mutating())
			}
		}
	}

	// A resource is matched by its uri, exactly.
	res := writeFile(t, "r.json", `{"uri":"file:///a","name":"a"}`)
	r := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/resources", page(`{"id":"r0","parentId":"s1","definition":{"uri":"file:///a"}}`))

	if code := mcpclitest.Code(r.Factory("json").Run(NewMCPServerCmd, "resource", "add", "s1", "-f", res)); code != 6 || len(r.Mutating()) != 0 {
		t.Fatalf("taken uri: exit %d", code)
	}

	for name, tc := range map[string]struct {
		post string
		code int
	}{
		"409 race":           {"!409", 6},
		"400":                {"!400", 7},
		"no id in an answer": {`{}`, 6},
	} {
		s := base().On("POST", aimP+"/catalog/mcp-servers/s1/tools", tc.post)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "tool", "add", "s1", "-f", def)); code != tc.code {
			t.Fatalf("%s: exit %d, want %d", name, code, tc.code)
		}
	}

	// The read-back must name the server as parent.
	wrong := base().On("POST", aimP+"/catalog/mcp-servers/s1/tools", `{"id":"c1"}`).
		On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool("c1", "s2", "Echo"))
	if code := mcpclitest.Code(wrong.Factory("json").Run(NewMCPServerCmd, "tool", "add", "s1", "-f", def)); code != 5 {
		t.Fatalf("read-back under another parent: exit %d, want 5", code)
	}

	missing := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s9", "!404")
	if code := mcpclitest.Code(missing.Factory("json").Run(NewMCPServerCmd, "tool", "add", "s9", "-f", def)); code != 5 || len(missing.Mutating()) != 0 {
		t.Fatalf("missing server: exit %d", code)
	}
}

// tool update: the PUT body keeps the ids, a missing read-back change is a
// mismatch, AIM errors map to their exits.
func TestToolUpdateRouteReadBackAndErrors(t *testing.T) {
	patch := writeFile(t, "p.json", `{"description":"Echo 2"}`)
	cur := tool("c1", "s1", "echo")
	upd := strings.Replace(cur, `"Echo"`, `"Echo 2"`, 1)

	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur, upd).On("PUT", aimP+"/catalog/mcp-servers/s1/tools/c1", `{}`)
	if err := s.Factory("json").Run(NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", patch); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "PUT", aimP+"/catalog/mcp-servers/s1/tools/c1")
	if b["parentId"] != "s1" || b["sourceId"] != "src1" || b["entityId"] != "mcp-tool.w.echo" {
		t.Fatalf("PUT body ids = %v %v %v", b["parentId"], b["sourceId"], b["entityId"])
	}

	stale := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur).On("PUT", aimP+"/catalog/mcp-servers/s1/tools/c1", `{}`)
	if code := mcpclitest.Code(stale.Factory("json").Run(NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", patch)); code != 6 {
		t.Fatalf("no change read back: exit %d, want 6", code)
	}

	for status, want := range map[int]int{400: 7, 404: 5, 500: 9} {
		failing := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur).Fail("PUT", aimP+"/catalog/mcp-servers/s1/tools/c1", status, `{}`)
		if code := mcpclitest.Code(failing.Factory("json").Run(NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", patch)); code != want {
			t.Fatalf("PUT %d: exit %d, want %d", status, code, want)
		}
	}

	// The dry run plans a W update and writes nothing.
	dry := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur)

	plan := mcpclitest.Plan(t, dry, NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", patch)
	if plan.Tier != cmdmeta.TierWrite || len(plan.Items) != 1 || plan.Items[0].Method != "PUT" || len(dry.Mutating()) != 0 ||
		strings.Contains(strings.Join(plan.Notes, " "), "no change") {
		t.Fatalf("plan = %+v", plan)
	}
}

// tool delete: a confirm token, the DELETE, the 404 read-back; a child that
// is still there is a mismatch; a second delete is exit 5.
func TestToolDeleteConfirmationReadBackAndRerun(t *testing.T) {
	cur := tool("c1", "s1", "echo")
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur).On("DELETE", aimP+"/catalog/mcp-servers/s1/tools/c1", ``)

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "tool", "delete", "s1", "c1")
	if plan.Tier != cmdmeta.TierDangerous || len(s.Mutating()) != 0 {
		t.Fatalf("plan tier %s, mutating %v", plan.Tier, s.Mutating())
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "tool", "delete", "s1", "c1")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("no token: exit %d", code)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "tool", "delete", "s1", "c1", "--confirm", plan.ConfirmToken)); code != 6 {
		t.Fatalf("still there after the DELETE: exit %d, want 6", code)
	}

	s.On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur, "!404")

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "tool", "delete", "s1", "c1", "--confirm", plan.ConfirmToken); err != nil || mcpclitest.Action(t, e)["status"] != "deleted" {
		t.Fatalf("delete: %v", err)
	}

	gone := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", "!404")
	if code := mcpclitest.Code(gone.Factory("json").Run(NewMCPServerCmd, "tool", "delete", "s1", "c1", "--confirm", plan.ConfirmToken)); code != 5 || len(gone.Mutating()) != 0 {
		t.Fatalf("second delete: exit %d", code)
	}
}

func fromAPIs(t *testing.T, body string) string {
	t.Helper()

	return writeFile(t, "apis.json", body)
}

const fromAPIsOK = `{"sources":[{"apiId":"a1","apiName":"A"}],"tools":[{"apiId":"a1","definition":{"name":"getThing"}},{"apiId":"a1","definition":{"name":"putThing"}}]}`

// import-from-apis: the request is checked before any call, the plan says
// the tools do not join the server, the result lists their ids and sources
// read back from the catalog, a 409 is exit 6.
func TestImportFromAPIsChecksPlanAndReadBack(t *testing.T) {
	for name, body := range map[string]string{
		"no tools":         `{"sources":[{"apiId":"a1","apiName":"A"}],"tools":[]}`,
		"no sources":       `{"tools":[{"apiId":"a1"}]}`,
		"unknown apiId":    `{"sources":[{"apiId":"a1","apiName":"A"}],"tools":[{"apiId":"a2"}]}`,
		"tool with no api": `{"sources":[{"apiId":"a1","apiName":"A"}],"tools":[{"definition":{}}]}`,
	} {
		s := mcpclitest.New()
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "tool", "import-from-apis", "s1", "-f", fromAPIs(t, body))); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%s: exit %d, calls %v", name, code, s.Calls())
		}
	}

	ok := fromAPIs(t, fromAPIsOK)
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("POST", aimP+"/catalog/mcp-servers/s1/tools/_importFromApis", `{"data":[{"id":"t1","sourceId":"as1"},{"id":"t2","sourceId":"as1"}]}`).
		On("GET", aimP+"/catalog/items/(t1|t2)", `{"id":"t"}`)

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "tool", "import-from-apis", "s1", "-f", ok)
	if notes := strings.Join(plan.Notes, " "); !strings.Contains(notes, "2 tool(s)") || !strings.Contains(notes, "not tools of this server") || len(s.Mutating()) != 0 {
		t.Fatalf("plan notes %v, mutating %v", plan.Notes, s.Mutating())
	}

	s.Reset()

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "tool", "import-from-apis", "s1", "-f", ok); err != nil {
		t.Fatal(err)
	}

	a := mcpclitest.Action(t, e)
	if a["tools"] != float64(2) || mcpclitest.Len(a["toolIds"]) != 2 || mcpclitest.Len(a["sourceIds"]) != 1 || a["attachedToServer"] != false {
		t.Fatalf("action = %v", a)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers/s1", "POST "+aimP+"/catalog/mcp-servers/s1/tools/_importFromApis",
		"GET "+aimP+"/catalog/items/t1", "GET "+aimP+"/catalog/items/t2")

	for name, tc := range map[string]struct {
		setup func(*mcpclitest.Server)
		code  int
	}{
		"409 already exists": {func(s *mcpclitest.Server) {
			s.Fail("POST", aimP+"/catalog/mcp-servers/s1/tools/_importFromApis", 409, `{"code":"mcp-tool.already-exists","message":"x"}`)
		}, 6},
		"400": {func(s *mcpclitest.Server) {
			s.Fail("POST", aimP+"/catalog/mcp-servers/s1/tools/_importFromApis", 400, `{}`)
		}, 7},
		"read-back not found": {func(s *mcpclitest.Server) { s.On("GET", aimP+"/catalog/items/(t1|t2)", "!404") }, 6},
		"answer without tools": {func(s *mcpclitest.Server) {
			s.On("POST", aimP+"/catalog/mcp-servers/s1/tools/_importFromApis", `{"data":[]}`)
		}, 6},
		"missing server": {func(s *mcpclitest.Server) { s.On("GET", aimP+"/catalog/mcp-servers/s1", "!404") }, 5},
	} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
			On("POST", aimP+"/catalog/mcp-servers/s1/tools/_importFromApis", `{"data":[{"id":"t1","sourceId":"as1"}]}`).
			On("GET", aimP+"/catalog/items/(t1|t2)", `{"id":"t"}`)
		tc.setup(s)

		err := s.Factory("json").Run(NewMCPServerCmd, "tool", "import-from-apis", "s1", "-f", ok)
		if code := mcpclitest.Code(err); code != tc.code {
			t.Fatalf("%s: exit %d (%v), want %d", name, code, err, tc.code)
		}

		if name == "409 already exists" && !strings.Contains(err.Error(), "nothing was stored") {
			t.Fatalf("409 message = %v", err)
		}
	}
}

// resync is dangerous: no write without a token, the plan counts what the
// server holds and says local changes are lost, the confirmed run posts to
// the server's source and reads the tool count back.
func TestResyncIsDangerousCountsAndReadsBack(t *testing.T) {
	cur := func() *mcpclitest.Server {
		return mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
			On("GET", aimP+"/catalog/mcp-servers/s1/tools", page(`{"id":"a"}`, `{"id":"b"}`)).
			On("GET", aimP+"/catalog/mcp-servers/s1/(prompts|resources)", page())
	}

	s := cur().On("POST", aimP+"/catalog/sources/src1/imports/mcp-server/resync", `{"toolCount":2,"promptCount":0,"resourceCount":0}`)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "resync", "s1")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("no token: exit %d, mutating %v", code, s.Mutating())
	}

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "resync", "s1")
	notes := strings.Join(plan.Notes, " ")

	if plan.Tier != cmdmeta.TierDangerous || !strings.Contains(notes, "2 tool(s)") || !strings.Contains(notes, "added or edited here are lost") ||
		plan.Items[0].Path != aim("catalog", "sources", "src1", "imports", "mcp-server", "resync") {
		t.Fatalf("plan = %+v", plan)
	}

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "resync", "s1", "--confirm", plan.ConfirmToken); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "resynced" || a["toolCount"] != float64(2) {
		t.Fatalf("action = %v", a)
	}

	// The server lists 2 tools after a resync that reported 3: mismatch.
	bad := cur().On("POST", aimP+"/catalog/sources/src1/imports/mcp-server/resync", `{"toolCount":3}`)
	if code := mcpclitest.Code(bad.Factory("json").Run(NewMCPServerCmd, "resync", "s1", "--confirm", plan.ConfirmToken)); code != 6 {
		t.Fatalf("count mismatch: exit %d, want 6", code)
	}

	// An unreachable upstream (400) is exit 7; a missing server exit 5.
	down := cur().Fail("POST", aimP+"/catalog/sources/src1/imports/mcp-server/resync", 400, `{"technicalCode":"discover.failed"}`)
	if code := mcpclitest.Code(down.Factory("json").Run(NewMCPServerCmd, "resync", "s1", "--confirm", plan.ConfirmToken)); code != 7 {
		t.Fatalf("upstream down: exit %d, want 7", code)
	}

	gone := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", "!404")
	if code := mcpclitest.Code(gone.Factory("json").Run(NewMCPServerCmd, "resync", "s1", "--dry-run")); code != 5 || len(gone.Mutating()) != 0 {
		t.Fatalf("missing server: exit %d", code)
	}
}

// update: route, read-back and errors (the escalation is in review_test).
func TestUpdateRouteReadBackAndErrors(t *testing.T) {
	plain := `{"id":"s1","sourceId":"src1","entityId":"e","definition":{"serverInfo":{"name":"weather","version":"1"}},"extensions":{"endpoint":"https://a.example.com","transport":"http"}}`
	patch := writeFile(t, "p.json", `{"definition":{"description":"new"}}`)
	after := strings.Replace(plain, `"version":"1"}`, `"version":"1"},"description":"new"`, 1)

	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain, after).On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "update", "s1", "-f", patch)
	if plan.Tier != cmdmeta.TierWrite || len(s.Mutating()) != 0 {
		t.Fatalf("plan tier %s, mutating %v", plan.Tier, s.Mutating())
	}

	s = mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain, after).On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)
	if err := s.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", patch); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers/s1", "PUT "+aimP+"/catalog/mcp-servers/s1",
		"GET "+aimP+"/catalog/mcp-servers/s1", "GET "+aimP+"/catalog/mcp-servers/s1")

	stale := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain).On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)
	if code := mcpclitest.Code(stale.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", patch)); code != 6 {
		t.Fatalf("no change read back: exit %d, want 6", code)
	}

	for status, want := range map[int]int{400: 7, 404: 5} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain).Fail("PUT", aimP+"/catalog/mcp-servers/s1", status, `{}`)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", patch)); code != want {
			t.Fatalf("PUT %d: exit %d, want %d", status, code, want)
		}
	}
}

// export --out: a new 0600 file, an existing one refused without --force,
// a missing server exit 5.
func TestExportOutAndErrors(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "server.json")
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/_export", `{"kind":"mcp-server","extensions":{"authHeaderValue":"`+canary+`"}}`)

	if err := s.Factory("json").Run(NewMCPServerCmd, "export", "s1", "--out", out); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(out)
	if st, _ := os.Stat(out); err != nil || st.Mode().Perm() != 0o600 || strings.Contains(string(data), canary) {
		t.Fatalf("export file: %v, leaks %t", err, strings.Contains(string(data), canary))
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "export", "s1", "--out", out)); code != 2 {
		t.Fatalf("existing file: exit %d, want 2", code)
	}

	if err := s.Factory("json").Run(NewMCPServerCmd, "export", "s1", "--out", out, "--force"); err != nil {
		t.Fatal(err)
	}

	gone := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s9/_export", "!404")
	if code := mcpclitest.Code(gone.Factory("json").Run(NewMCPServerCmd, "export", "s9")); code != 5 {
		t.Fatalf("missing server: exit %d", code)
	}
}

// The leaf metadata of the session's leaves (the tiers the golden pins).
func TestSessionLeafTiers(t *testing.T) {
	root := NewMCPServerCmd(nil)

	for path, want := range map[string][2]string{
		"list": {cmdmeta.TierRead, cmdmeta.TierRead}, "tools": {cmdmeta.TierRead, cmdmeta.TierRead},
		"prompts": {cmdmeta.TierRead, cmdmeta.TierRead}, "resources": {cmdmeta.TierRead, cmdmeta.TierRead},
		"export": {cmdmeta.TierRead, cmdmeta.TierRead}, "tool get": {cmdmeta.TierRead, cmdmeta.TierRead},
		"tool add": {cmdmeta.TierWrite, cmdmeta.TierWrite}, "tool update": {cmdmeta.TierWrite, cmdmeta.TierWrite},
		"tool import-from-apis": {cmdmeta.TierWrite, cmdmeta.TierWrite}, "update": {cmdmeta.TierWrite, cmdmeta.TierDangerous},
		"tool delete": {cmdmeta.TierDangerous, cmdmeta.TierDangerous}, "resync": {cmdmeta.TierDangerous, cmdmeta.TierDangerous},
	} {
		c, _, err := root.Find(strings.Fields(path))
		if err != nil || cmdmeta.Tier(c) != want[0] || cmdmeta.MaxTierOf(c) != want[1] {
			t.Errorf("%s: tier %s/%s, want %v (%v)", path, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), want, err)
		}
	}
}
