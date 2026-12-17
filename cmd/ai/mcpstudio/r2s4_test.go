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

package mcpstudio

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r2s4 (spike WP3-R2S4-1, PG-WP3-15): create checks prompts,
// resources, effective tool names, the tools/list filter and every upstream
// credential before any write, and reads all of them back; compose checks
// the names of its next set and that prompts and resources are kept.

// full is a studio after a create with every option: tools, prompts,
// resources, the filter and server srv1's upstream bearer.
func full(name string, filter bool, prompts, resources []string, auth map[string]any) string {
	ids := func(xs []string) []any {
		out := []any{}
		for _, x := range xs {
			out = append(out, map[string]any{"id": x, "name": "n-" + x})
		}

		return out
	}

	cfg := map[string]any{"specification": map[string]any{"tools": ids([]string{"t1"}), "prompts": ids(prompts), "resources": ids(resources)}}
	if auth != nil {
		cfg["upstreamAuth"] = auth
	}

	b, _ := json.Marshal(map[string]any{"id": "st1", "name": name, "mode": "STUDIO", "fgaEnabled": true, "filterToolsList": filter,
		"contextPath": "/tb", "description": "d",
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": cfg}}}}})

	return string(b)
}

// fullServer answers a create of tool t1, prompt p1, resource r1 and an
// upstream bearer for catalog server srv1 (whose tool t1 is).
func fullServer(readBack string) *mcpclitest.Server {
	return newFake().
		On("GET", aimP+"/catalog/items/p1", `{"kind":"mcp-prompt"}`).
		On("GET", aimP+"/catalog/items/r1", `{"kind":"mcp-resource"}`).
		On("GET", aimP+"/catalog/mcp-servers/srv1", `{"id":"srv1"}`).
		On("GET", aimP+"/catalog/mcp-servers/srv1/tools", `{"data":[{"id":"t1"}],"pagination":{"totalCount":1}}`).
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-studios", `{"id":"st1"}`).
		On("GET", aimP+"/mcp-proxies/st1", readBack).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

var bearer = map[string]any{"type": "bearer", "token": "********", "apiKeyHeader": "X-API-Key"}

func fullArgs(t *testing.T) []string {
	t.Helper()

	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"CANARY-UPSTREAM-r2s4"}`)

	return []string{"create", "--name", "tb", "--context-path", "/tb", "--description", "d", "--tool", "t1", "--prompt", "p1",
		"--resource", "r1", "--fga", "--filter-tools-list", "--upstream-auth-file", auth, "--upstream-auth-server", "srv1"}
}

func TestCreateWithPromptsResourcesAndAuthReadsEverythingBack(t *testing.T) {
	s := fullServer(full("tb", true, []string{"p1"}, []string{"r1"}, bearer))
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, fullArgs(t)...); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "POST", aimP+"/mcp-studios")
	spec, _ := b["specification"].(map[string]any)

	if mcpclitest.Len(spec["promptIds"]) != 1 || mcpclitest.Len(spec["resourceIds"]) != 1 || mcpclitest.Len(b["upstreamAuth"]) != 1 {
		t.Fatalf("body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "created" {
		t.Fatalf("action = %v", a)
	}

	if strings.Contains(e.Out.String()+e.Err.String(), "CANARY-UPSTREAM-r2s4") {
		t.Fatal("the upstream secret was printed")
	}
}

func TestCreateReadBackMismatchesAreExit6(t *testing.T) {
	for name, readBack := range map[string]string{
		"prompt dropped":   full("tb", true, nil, []string{"r1"}, bearer),
		"resource dropped": full("tb", true, []string{"p1"}, nil, bearer),
		"other name":       full("other", true, []string{"p1"}, []string{"r1"}, bearer),
		"filter off":       full("tb", false, []string{"p1"}, []string{"r1"}, bearer),
		"no auth":          full("tb", true, []string{"p1"}, []string{"r1"}, nil),
		"secret not kept":  full("tb", true, []string{"p1"}, []string{"r1"}, map[string]any{"type": "bearer"}),
	} {
		s := fullServer(readBack)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, fullArgs(t)...)); code != 6 {
			t.Errorf("%s: exit %d, want 6", name, code)
		}
	}

	// description and FGA are read back too.
	for name, patch := range map[string]map[string]any{"description": {"description": "x"}, "fga": {"fgaEnabled": false}} {
		m := map[string]any{}
		_ = json.Unmarshal([]byte(full("tb", true, []string{"p1"}, []string{"r1"}, bearer)), &m)

		for k, v := range patch {
			m[k] = v
		}

		b, _ := json.Marshal(m)
		if code := mcpclitest.Code(fullServer(string(b)).Factory("json").Run(NewMCPStudioCmd, fullArgs(t)...)); code != 6 {
			t.Errorf("%s: exit %d, want 6", name, code)
		}
	}
}

func TestCreateRefusesBeforeAnyWrite(t *testing.T) {
	bad := writeFile(t, "bad.json", `{"type":"bearer"}`)
	ok := writeFile(t, "ok.json", `{"type":"bearer","token":"CANARY-UPSTREAM-r2s4"}`)
	noServer := writeFile(t, "ns.json", `{"name":"tb","contextPath":"/tb","specification":{"tools":[{"id":"t1"}]},`+
		`"upstreamAuth":[{"upstreamAuth":{"type":"none"}}]}`)
	fileFilter := writeFile(t, "ff.json", `{"name":"tb","contextPath":"/tb","specification":{"tools":[{"id":"t1"}]},"filterToolsList":true}`)

	base := []string{"create", "--name", "tb", "--context-path", "/tb", "--tool", "t1"}

	for name, tc := range map[string]struct {
		args []string
		s    *mcpclitest.Server
		hint string
	}{
		"filter without fga":    {append(base, "--filter-tools-list"), fullServer(""), "nothing to filter"},
		"filter without fga -f": {[]string{"create", "-f", fileFilter}, fullServer(""), "nothing to filter"},
		"missing prompt":        {append(base, "--prompt", "p9"), fullServer("").On("GET", aimP+"/catalog/items/p9", "!404"), "mcp-server prompts"},
		"tool as a prompt":      {append(base, "--prompt", "t1"), fullServer(""), ""},
		"missing resource":      {append(base, "--resource", "r9"), fullServer("").On("GET", aimP+"/catalog/items/r9", "!404"), "mcp-server resources"},
		"prompt as a resource":  {append(base, "--resource", "p1"), fullServer(""), ""},
		"auth without its secret": {append(base, "--upstream-auth-file", bad, "--upstream-auth-server", "srv1"), fullServer(""),
			"without token"},
		"auth for an unserved server": {append(base, "--upstream-auth-file", ok, "--upstream-auth-server", "srv2"),
			fullServer("").On("GET", aimP+"/catalog/mcp-servers/srv2", `{"id":"srv2"}`).
				On("GET", aimP+"/catalog/mcp-servers/srv2/tools", `{"data":[{"id":"t7"}],"pagination":{"totalCount":1}}`), ""},
		"auth for a missing server": {append(base, "--upstream-auth-file", ok, "--upstream-auth-server", "srv9"),
			fullServer("").On("GET", aimP+"/catalog/mcp-servers/srv9", "!404"), "catalog MCP SERVER id"},
		"-f entry without a server": {[]string{"create", "-f", noServer}, fullServer(""), ""},
		"two tools one name": {append(base, "--tool", "t2"), fullServer("").
			On("GET", aimP+"/catalog/items/t[12]", `{"kind":"mcp-tool","definition":{"name":"tool1"}}`), "alias"},
	} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			err := tc.s.Factory("json").Run(NewMCPStudioCmd, append(append([]string{}, tc.args...), extra...)...)
			if code := mcpclitest.Code(err); code != 2 || len(tc.s.Mutating()) != 0 {
				t.Fatalf("%s %v: exit %d, mutating %v", name, extra, code, tc.s.Mutating())
			}

			if h := clierr.Classify(err).Hint; !strings.Contains(h, tc.hint) {
				t.Fatalf("%s: hint %q, want %q", name, h, tc.hint)
			}
		}
	}

	// An alias in -f makes two tools of one name servable.
	aliased := writeFile(t, "al.json", `{"name":"tb","contextPath":"/tb","specification":{"tools":[{"id":"t1"},{"id":"t2","alias":"other"}]}}`)
	s := fullServer(created(false, "tb", "/tb", "t1", "t2")).
		On("GET", aimP+"/catalog/items/t[12]", `{"kind":"mcp-tool","definition":{"name":"tool1"}}`)

	if err := s.Factory("json").Run(NewMCPStudioCmd, "create", "-f", aliased); err != nil {
		t.Fatalf("aliased create: %v", err)
	}
}

func TestComposeChecksNamesAndKeepsPromptsAndResources(t *testing.T) {
	// t2 has the name the served t1 has (n-t1): exit 2, no write.
	s := composeServer(true, []string{"t1"}, []string{"t1", "t2"}).
		On("GET", aimP+"/catalog/items/t2", `{"kind":"mcp-tool","definition":{"name":"n-t1"}}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("same name: exit %d, mutating %v", code, s.Mutating())
	}

	// Replacing t1 by a tool of its name is fine (t1 leaves the set).
	r := composeServer(true, []string{"t1"}, []string{"t2"}).
		On("GET", aimP+"/catalog/items/t2", `{"kind":"mcp-tool","definition":{"name":"n-t1"}}`)
	if err := r.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--tool", "t2"); err != nil {
		t.Fatalf("replace: %v", err)
	}

	// The read-back after the PUT lost the studio's prompt: exit 6.
	d := composeServer(true, []string{"t1"}, nil).
		On("GET", aimP+"/mcp-proxies/st1", studio(true, "bearer", "t1"), created(true, "toolbelt", "/tb", "t1", "t2"))
	if code := mcpclitest.Code(d.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2")); code != 6 {
		t.Fatalf("prompt dropped: exit %d, want 6", code)
	}
}

func TestUniqueToolNames(t *testing.T) {
	names := map[string]string{"a": "x", "b": "x", "c": "y"}

	for _, tc := range []struct {
		ids     []string
		aliases map[string]string
		ok      bool
	}{
		{[]string{"a", "c"}, nil, true},
		{[]string{"a", "b"}, nil, false},
		{[]string{"a", "b"}, map[string]string{"b": "z"}, true},
		{[]string{"a", "c"}, map[string]string{"c": "x"}, false},
		{[]string{"a", "d"}, nil, true}, // d has no known name
	} {
		if err := uniqueToolNames(tc.ids, tc.aliases, names, nil); (err == nil) != tc.ok {
			t.Errorf("%v %v: %v", tc.ids, tc.aliases, err)
		}
	}

	// compose: a pair of served tools is not judged again, an added one is.
	if err := uniqueToolNames([]string{"a", "b", "c"}, nil, names, []string{"c"}); err != nil {
		t.Errorf("served pair: %v", err)
	}

	if err := uniqueToolNames([]string{"a", "c", "b"}, nil, names, []string{"b"}); err == nil {
		t.Error("added b next to a: no error")
	}
}

// The upstreamAuth entries of -f get the checks of the flags: a server id
// and an object, and the shape of the type; no request before the refusal.
func TestCreateFileUpstreamAuthEntriesAreChecked(t *testing.T) {
	for name, tc := range map[string]struct{ entry, want string }{
		"no server":        {`{"upstreamAuth":{"type":"none"}}`, "catalogSourceId"},
		"no auth":          {`{"catalogSourceId":"srv1"}`, "catalogSourceId"},
		"bearer, no token": {`{"catalogSourceId":"srv1","upstreamAuth":{"type":"bearer"}}`, "needs token"},
	} {
		f := writeFile(t, "e.json", `{"name":"tb","contextPath":"/tb","specification":{"tools":[{"id":"t1"}]},"upstreamAuth":[`+tc.entry+`]}`)
		s := fullServer("")

		err := s.Factory("json").Run(NewMCPStudioCmd, "create", "-f", f)
		if mcpclitest.Code(err) != 2 || !strings.Contains(err.Error(), tc.want) || len(s.Mutating()) != 0 {
			t.Fatalf("%s: %v, mutating %v", name, err, s.Mutating())
		}

		for _, c := range s.Calls() {
			if strings.Contains(c, "mcp-servers") {
				t.Fatalf("%s: the server was read before the entry was checked: %v", name, s.Calls())
			}
		}
	}
}

// An API_KEY plan of -f without a security configuration is exit 2 before
// any request (AIM answers 500, PG-WP3-16); with one it goes through.
func TestCreateFileAPIKeyPlanNeedsAConfiguration(t *testing.T) {
	body := `{"name":"tb","contextPath":"/tb","specification":{"tools":[{"id":"t1"}]},"plans":[{"name":"Default","security":%s}]}`

	s := fullServer("")
	err := s.Factory("json").Run(NewMCPStudioCmd, "create", "-f", writeFile(t, "p.json", strings.Replace(body, "%s", `{"type":"API_KEY"}`, 1)))

	if mcpclitest.Code(err) != 2 || len(s.Calls()) != 0 || !strings.Contains(clierr.Classify(err).Hint, "HEADER") {
		t.Fatalf("no configuration: %v, calls %v", err, s.Calls())
	}

	for _, sec := range []string{`{"type":"API_KEY","configuration":{"source":"HEADER"}}`, `{"type":"KEYLESS"}`} {
		ok := fullServer(created(false, "tb", "/tb", "t1"))
		if err := ok.Factory("json").Run(NewMCPStudioCmd, "create", "-f", writeFile(t, "p.json", strings.Replace(body, "%s", sec, 1)), "--dry-run"); err != nil {
			t.Fatalf("%s: %v", sec, err)
		}
	}
}
