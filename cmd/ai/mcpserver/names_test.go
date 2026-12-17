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
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Completion r1s2 (spikes WP3-COMPL-7/8): catalog names, the import
// destination, and the unit-test classes of create, delete, get and import.

func named(id, name, source, kind string) string {
	b, _ := json.Marshal(map[string]any{"id": id, "sourceId": source, "sourceKind": kind, "entityId": "mcp-server." + slug(name),
		"slug": slug(name), "definition": map[string]any{"serverInfo": map[string]any{"name": name}}})

	return string(b)
}

func source(id, name string) string {
	b, _ := json.Marshal(map[string]any{"id": id, "sourceKind": "mcp.server", "definition": map[string]any{"type": "mcp-gateway", "name": name}})

	return string(b)
}

func TestSlugMatchesTheAIMSlugs(t *testing.T) {
	for in, want := range map[string]string{
		"dr-e2e-7e3fc2ed-X srv": "dr-e2e-7e3fc2ed-x-srv", // spike 7e3fc2ed
		"Weather":               "weather",
		"  My  Server!! ":       "my-server",
		"a__b":                  "a-b",
		"":                      "",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func createArgs(name string) []string {
	return []string{"create", "--name", name, "--source", "src1", "--url", "https://mcp.example.com/mcp"}
}

// A taken name (same slug, another case, another source) exits 6 before
// any write; the AIM answer would be a 500 (PG-WP3-3).
func TestCreateRefusesATakenNameBeforeAnyWrite(t *testing.T) {
	for _, name := range []string{"weather", "WEATHER", "Weather!"} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", page(named("s1", "Weather", "other-src", "manual")))

		for _, dry := range []bool{false, true} {
			args := createArgs(name)
			if dry {
				args = append(args, "--dry-run")
			}

			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 6 || len(s.Mutating()) != 0 {
				t.Fatalf("%q dry=%t: exit = %d, mutating %v", name, dry, code, s.Mutating())
			}
		}
	}

	// Negative: a different name creates.
	s := lists(mcpclitest.New()).On("GET", aimP+"/catalog/mcp-servers", page(named("s1", "Weather", "other-src", "manual"))).
		On("POST", aimP+"/catalog/mcp-servers", `{"id":"s9"}`).On("GET", aimP+"/catalog/mcp-servers/s9", serverIn("s9", "forecast", "src1"))

	if err := s.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...); err != nil {
		t.Fatal(err)
	}
}

// Route, read-back and errors of create.
func TestCreateRouteReadBackAndErrors(t *testing.T) {
	s := lists(mcpclitest.New()).On("POST", aimP+"/catalog/mcp-servers", `{"id":"s9"}`).
		On("GET", aimP+"/catalog/mcp-servers/s9", serverIn("s9", "forecast", "src1"))
	if err := s.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers?page=1&perPage=100", "POST "+aimP+"/catalog/mcp-servers",
		"GET "+aimP+"/catalog/mcp-servers/s9")

	// No id in the answer: the read-back cannot run (exit 6).
	noID := lists(mcpclitest.New()).On("POST", aimP+"/catalog/mcp-servers", `{}`)
	if code := mcpclitest.Code(noID.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...)); code != 6 {
		t.Fatalf("no id: exit = %d, want 6", code)
	}

	// The race: the name was taken between the check and the POST (500 with
	// the AIM message) is a conflict, not a transient error; any other 500
	// stays transient.
	race := lists(mcpclitest.New()).Fail("POST", aimP+"/catalog/mcp-servers", 500,
		`{"http_status":500,"message":"entityId [mcp-server.forecast] is already used by another MCP server"}`)
	if code := mcpclitest.Code(race.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...)); code != 6 {
		t.Fatalf("duplicate 500: exit = %d, want 6", code)
	}

	other := lists(mcpclitest.New()).Fail("POST", aimP+"/catalog/mcp-servers", 500, `{"http_status":500,"message":"boom"}`)
	if code := mcpclitest.Code(other.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...)); code != 9 {
		t.Fatalf("other 500: exit = %d, want 9", code)
	}

	invalid := lists(mcpclitest.New()).Fail("POST", aimP+"/catalog/mcp-servers", 400, `{"http_status":400,"message":"sourceId.manual"}`)
	if code := mcpclitest.Code(invalid.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...)); code != 7 {
		t.Fatalf("400: exit = %d, want 7", code)
	}

	masked := writeFile(t, "srv.json", `{"sourceId":"src1","definition":{"serverInfo":{"name":"x"}},"extensions":{"authHeaderValue":"********"}}`)
	none := mcpclitest.New()

	if code := mcpclitest.Code(none.Factory("json").Run(NewMCPServerCmd, "create", "-f", masked)); code != 2 || len(none.Calls()) != 0 {
		t.Fatalf("masked -f: exit = %d, calls %v", code, none.Calls())
	}
}

func importArgs(extra ...string) []string {
	return append([]string{"import", "--url", "https://mcp.example.com/mcp"}, extra...)
}

func discoverRoute(s *mcpclitest.Server) *mcpclitest.Server {
	return s.On("POST", aimP+"/catalog/sources/_discover", `{"serverInfo":{"name":"weather"},"tools":[{"name":"a"}],"prompts":[],"resources":[]}`)
}

// An existing source of the same exact name: AIM would answer 200 with THAT
// source and the import would replace its server (spike WP3-COMPL-7). The
// import refuses with exit 6 and writes nothing, on --dry-run too when
// --name is given, and after discovery when the name comes from the server.
func TestImportRefusesTheNameOfAnExistingSource(t *testing.T) {
	cases := map[string][]string{
		"--name, dry run":       importArgs("--name", "weather", "--dry-run"),
		"--name":                importArgs("--name", "weather"),
		"name from the server":  importArgs(),
		"name from the server2": importArgs("--yes"),
	}

	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			s := discoverRoute(mcpclitest.New()).On("GET", aimP+"/catalog/sources", page(source("src-old", "weather"))).
				On("GET", aimP+"/catalog/mcp-servers", page())

			code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...))
			for _, c := range s.Mutating() {
				if !strings.HasSuffix(c, "/_discover") {
					t.Fatalf("wrote %s", c)
				}
			}

			if code != 6 {
				t.Fatalf("exit = %d, want 6", code)
			}
		})
	}

	// Negative: the same name in another case is a different source (spike
	// 7e3fc2ed: "SRCA" next to "srca" answered 201).
	s := discoverRoute(importServer()).On("GET", aimP+"/catalog/sources", page(source("src-old", "Weather")))
	if err := s.Factory("json").Run(NewMCPServerCmd, importArgs("--name", "weather")...); err != nil {
		t.Fatal(err)
	}
}

// The source POST answers with a source that existed before (a race, or a
// name AIM matches in another way): nothing is imported into it and it is
// never deleted.
func TestImportNeverAdoptsOrDeletesAnExistingSource(t *testing.T) {
	s := discoverRoute(mcpclitest.New()).
		On("GET", aimP+"/catalog/sources", page(source("src-old", "other"))).
		On("GET", aimP+"/catalog/mcp-servers", page()).
		On("POST", aimP+"/catalog/sources", `{"id":"src-old"}`)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, importArgs("--name", "weather")...)); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}

	for _, c := range s.Mutating() {
		if strings.Contains(c, "imports/mcp-server") || strings.HasPrefix(c, "DELETE") {
			t.Fatalf("touched the existing source: %v", s.Mutating())
		}
	}
}

// W -> D (07 T9/T4): --source naming a source that already holds a server
// replaces that server; a source without one stays W.
func TestImportIntoASourceThatHoldsAServerIsDangerous(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Name: "weather", Tools: 2})
	defer up.Close()

	held := func() *mcpclitest.Server {
		return mcpclitest.New().
			On("GET", aimP+"/catalog/mcp-servers", page(named("s1", "weather", "src1", "mcp.server"), named("s2", "other", "src2", "mcp.server"))).
			On("POST", aimP+"/catalog/sources/src1/imports/mcp-server", `{"server":{"id":"s1"},"toolCount":2,"promptCount":0,"resourceCount":0}`).
			On("GET", aimP+"/catalog/mcp-servers/s1", server("s1"))
	}
	args := []string{"import", "--url", up.URL + "/mcp", "--discover-locally", "--source", "src1"}

	plan := mcpclitest.Plan(t, held(), NewMCPServerCmd, args...)
	if plan.Tier != "dangerous" || !strings.Contains(strings.Join(plan.Notes, " "), "REPLACES") || !strings.Contains(strings.Join(plan.Notes, " "), "s1") {
		t.Fatalf("plan = %+v", plan)
	}

	s := held()
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 2 || len(s.Mutating()) != 0 || len(up.Methods()) != 0 {
		t.Fatalf("without a token: exit = %d, mutating %v, upstream %v", code, s.Mutating(), up.Methods())
	}

	s = held()
	token := mcpclitest.Token(t, s, NewMCPServerCmd, args...)
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, append(args, "--confirm", token)...); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "reimported" || a["id"] != "s1" {
		t.Fatalf("action = %v", a)
	}

	for _, c := range s.Mutating() {
		if c == "POST "+aimP+"/catalog/sources" {
			t.Fatal("an import with --source created a source")
		}
	}

	// Negative: an empty named source stays W and the result says imported.
	empty := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", page(named("s2", "other", "src2", "mcp.server"))).
		On("POST", aimP+"/catalog/sources/src3/imports/mcp-server", `{"server":{"id":"s1"},"toolCount":2}`).
		On("GET", aimP+"/catalog/mcp-servers/s1", serverIn("s1", "weather", "src3"))
	wargs := []string{"import", "--url", up.URL + "/mcp", "--discover-locally", "--source", "src3"}

	if p := mcpclitest.Plan(t, empty, NewMCPServerCmd, wargs...); p.Tier != "write" {
		t.Fatalf("empty source tier = %s", p.Tier)
	}

	e = empty.Factory("json")
	if err := e.Run(NewMCPServerCmd, wargs...); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "imported" {
		t.Fatalf("action = %v", a)
	}
}

// The delete plan names the mcp.server source that goes with the server; a
// manual source is not named.
func TestDeleteNamesTheSourceCascade(t *testing.T) {
	for kind, want := range map[string]bool{"mcp.server": true, "mcp.manual": true, "manual": false} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", named("s1", "weather", "src1", kind)).
			On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page())

		plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "delete", "s1")
		if got := strings.Contains(strings.Join(plan.Notes, " "), "catalog source src1 is deleted with it"); got != want {
			t.Fatalf("%s: source note %t, want %t: %v", kind, got, want, plan.Notes)
		}
	}
}

// Delete: route, a read-back that still finds the server (exit 6), a
// missing server (exit 5, no DELETE).
func TestDeleteRouteReadBackAndMissing(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1"), server("s1"), "!404").
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page()).
		On("DELETE", aimP+"/catalog/mcp-servers/s1", ``)
	token := mcpclitest.Token(t, s, NewMCPServerCmd, "delete", "s1")
	s.Reset()

	if err := s.Factory("json").Run(NewMCPServerCmd, "delete", "s1", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers/s1", "GET "+aimP+"/catalog/mcp-servers/s1/tools?page=1&perPage=1",
		"GET "+aimP+"/catalog/mcp-servers/s1/prompts?page=1&perPage=1", "GET "+aimP+"/catalog/mcp-servers/s1/resources?page=1&perPage=1",
		"DELETE "+aimP+"/catalog/mcp-servers/s1", "GET "+aimP+"/catalog/mcp-servers/s1")

	still := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page()).
		On("DELETE", aimP+"/catalog/mcp-servers/s1", ``)
	token = mcpclitest.Token(t, still, NewMCPServerCmd, "delete", "s1")

	if code := mcpclitest.Code(still.Factory("json").Run(NewMCPServerCmd, "delete", "s1", "--confirm", token)); code != 6 {
		t.Fatalf("still there: exit = %d, want 6", code)
	}

	gone := mcpclitest.New().Fail("GET", aimP+"/catalog/mcp-servers/s1", 404, `{"message":"not found"}`)
	if code := mcpclitest.Code(gone.Factory("json").Run(NewMCPServerCmd, "delete", "s1", "--yes")); code != 5 || len(gone.Mutating()) != 0 {
		t.Fatalf("missing: exit = %d, mutating %v", code, gone.Mutating())
	}
}

// get: json and yaml carry equal data, -o id prints the id only, errors
// map to their exit codes with an empty stdout.
func TestGetOutputsAndErrors(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		Fail("GET", aimP+"/catalog/mcp-servers/s404", 404, `{"message":"not found"}`).
		Fail("GET", aimP+"/catalog/mcp-servers/s400", 400, `{"http_status":400,"message":"bad id"}`)

	docs := map[string]any{}

	for _, format := range []string{"json", "yaml", "id"} {
		e := s.Factory(format)
		if err := e.Run(NewMCPServerCmd, "get", "s1"); err != nil {
			t.Fatal(err)
		}

		var v any

		switch format {
		case "json":
			_ = json.Unmarshal(e.Out.Bytes(), &v)
		case "yaml":
			_ = yaml.Unmarshal(e.Out.Bytes(), &v)
		case "id":
			if e.Out.String() != "s1\n" {
				t.Fatalf("-o id = %q", e.Out.String())
			}
		}

		docs[format] = v
	}

	if docs["json"] == nil || !reflect.DeepEqual(roundTrip(docs["json"]), roundTrip(docs["yaml"])) {
		t.Fatal("json and yaml differ")
	}

	for id, want := range map[string]int{"s404": 5, "s400": 7, "a/b": 2} {
		e := s.Factory("json")
		if code := mcpclitest.Code(e.Run(NewMCPServerCmd, "get", id)); code != want || e.Out.Len() != 0 {
			t.Fatalf("get %s: exit = %d (want %d), stdout %q", id, code, want, e.Out.String())
		}
	}
}

// roundTrip normalises a decoded document (yaml decodes ints as int).
func roundTrip(v any) any {
	b, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(b, &out)

	return out
}

// Read-back (exit 6 after the write): a created server that does not show
// the requested name or source, and an import whose server is not in the
// source it was imported into.
func TestCreateAndImportReadBackMismatch(t *testing.T) {
	for name, srv := range map[string]string{
		"name":   serverIn("s9", "weather", "src1"),
		"source": serverIn("s9", "forecast", "src2"),
	} {
		s := lists(mcpclitest.New()).On("POST", aimP+"/catalog/mcp-servers", `{"id":"s9"}`).On("GET", aimP+"/catalog/mcp-servers/s9", srv)

		err := s.Factory("json").Run(NewMCPServerCmd, createArgs("forecast")...)
		if code := mcpclitest.Code(err); code != 6 || !strings.Contains(err.Error(), name) {
			t.Fatalf("create %s: exit = %d (%v), want 6", name, code, err)
		}
	}

	up := mcpfake.New(mcpfake.Options{Name: "weather", Tools: 1})
	defer up.Close()

	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", page()).
		On("POST", aimP+"/catalog/sources/src3/imports/mcp-server", `{"server":{"id":"s1"},"toolCount":1}`).
		On("GET", aimP+"/catalog/mcp-servers/s1", serverIn("s1", "weather", "src1"))

	err := s.Factory("json").Run(NewMCPServerCmd, "import", "--url", up.URL+"/mcp", "--discover-locally", "--source", "src3")
	if code := mcpclitest.Code(err); code != 6 || !strings.Contains(err.Error(), "sourceId") {
		t.Fatalf("import into src3 read back in src1: exit = %d (%v), want 6", code, err)
	}
}
