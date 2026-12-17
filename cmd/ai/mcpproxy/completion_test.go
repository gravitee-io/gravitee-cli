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

package mcpproxy

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r1s2: the 05 §4.2 unit-test classes the import, reimport,
// duplicate, set, export and human-approval leaves still lacked (route,
// refusal, read-back, errors, output), and the spike WP3-COMPL-7 mapping of
// a second import to exit 6.

// Import: the exact route of a confirmed run, the read-back of an answer
// without an id (exit 6), and mcp.proxy.already_exists (a second import of
// the same file) is a conflict on the preview and on the import.
func TestImportRouteReadBackAndAlreadyExists(t *testing.T) {
	def := writeFile(t, "def.json", `{"api":{"name":"weather"}}`)
	s := importServer()

	if err := s.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "POST "+aimP+"/mcp-proxies/_import/preview", "POST "+aimP+"/mcp-proxies/_import/definition",
		"GET "+aimP+"/mcp-proxies/p7", "GET "+aimP+"/deployable/p7/general")

	noID := newServer().On("POST", aimP+"/mcp-proxies/_import/preview", `{"name":"weather","mode":"PROXY"}`).
		On("POST", aimP+"/mcp-proxies/_import/definition", `{}`)
	if code := mcpclitest.Code(noID.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 6 {
		t.Fatalf("no id: exit = %d, want 6", code)
	}

	exists := `{"http_status":400,"message":"MCP proxy already exists","technicalCode":"mcp.proxy.already_exists"}`

	preview := newServer().Fail("POST", aimP+"/mcp-proxies/_import/preview", 400, exists)
	if code := mcpclitest.Code(preview.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 6 || len(preview.Mutating()) != 1 {
		t.Fatalf("preview already_exists: exit = %d, mutating %v", code, preview.Mutating())
	}

	race := newServer().On("POST", aimP+"/mcp-proxies/_import/preview", `{"name":"weather","mode":"PROXY"}`).
		Fail("POST", aimP+"/mcp-proxies/_import/definition", 400, exists)
	if code := mcpclitest.Code(race.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 6 {
		t.Fatalf("import already_exists: exit = %d, want 6", code)
	}

	other := newServer().Fail("POST", aimP+"/mcp-proxies/_import/preview", 400, `{"http_status":400,"message":"bad","technicalCode":"data.invalid"}`)
	if code := mcpclitest.Code(other.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 7 {
		t.Fatalf("other 400: exit = %d, want 7", code)
	}
}

// Reimport: route of a confirmed run, a missing proxy (exit 5 before any
// preview or write), and the observed state in the result.
func TestReimportRouteAndMissingProxy(t *testing.T) {
	def := writeFile(t, "def.json", `{"api":{"name":"weather","description":"new"}}`)
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyKeys("p1", map[string]any{"description": "new"})).
		On("POST", aimP+"/mcp-proxies/p1/_import/preview", `{"name":"weather","mode":"PROXY"}`).
		On("PUT", aimP+"/mcp-proxies/p1/_import/definition", `{"id":"p1"}`).
		On("GET", aimP+"/deployable/p1/general", general("NEED_REDEPLOY"))
	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "reimport", "p1", "-f", def)
	s.Reset()

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "reimport", "p1", "-f", def, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/p1", "POST "+aimP+"/mcp-proxies/p1/_import/preview",
		"PUT "+aimP+"/mcp-proxies/p1/_import/definition", "GET "+aimP+"/mcp-proxies/p1", "GET "+aimP+"/deployable/p1/general")

	if a := mcpclitest.Action(t, e); a["deploymentState"] != "NEED_REDEPLOY" || a["name"] != "weather" {
		t.Fatalf("action = %v", a)
	}

	gone := newServer().Fail("GET", aimP+"/mcp-proxies/p1", 404, `{"message":"not found"}`)
	if code := mcpclitest.Code(gone.Factory("json").Run(NewMCPProxyCmd, "reimport", "p1", "-f", def, "--yes")); code != 5 || len(gone.Mutating()) != 0 {
		t.Fatalf("missing: exit = %d, mutating %v", code, gone.Mutating())
	}
}

func dupServer(free bool, planType string) *mcpclitest.Server {
	ok := `{"ok":true}`
	if !free {
		ok = `{"ok":false}`
	}

	return newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false)).
		On("GET", v2P+"/apis/p1/plans", `{"data":[{"id":"pl1","status":"PUBLISHED","security":{"type":"`+planType+`"}}]}`).
		On("POST", aimP+"/mcp-proxies/_verify/paths", ok).
		On("POST", aimP+"/mcp-proxies/p1/_duplicate", `{"id":"p2"}`).
		On("GET", aimP+"/mcp-proxies/p2", proxyKeys("p2", map[string]any{"contextPath": "/copy/"})).
		On("GET", aimP+"/deployable/p2/general", general("NEED_REDEPLOY"))
}

// proxyKeys is proxyJSON (PROXY mode) with some keys replaced: the
// read-back fixtures of import, reimport and duplicate.
func proxyKeys(id string, kv map[string]any) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(proxyJSON(id, "PROXY", false)), &m)

	for k, v := range kv {
		m[k] = v
	}

	b, _ := json.Marshal(m)

	return string(b)
}

// Read-back (exit 6 after the write): an import whose proxy does not show
// the definition's name, a reimport whose proxy does not show its
// description, and a duplicate that is not at the requested path. A
// trailing slash on the stored path is not a mismatch (dupServer).
func TestImportReimportDuplicateReadBackMismatch(t *testing.T) {
	def := writeFile(t, "def.json", `{"api":{"name":"other"}}`)
	if code := mcpclitest.Code(importServer().Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 6 {
		t.Fatalf("import name: exit = %d, want 6", code)
	}

	redef := writeFile(t, "redef.json", `{"api":{"name":"weather","description":"new"}}`)
	re := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false)).
		On("POST", aimP+"/mcp-proxies/p1/_import/preview", `{"name":"weather","mode":"PROXY"}`).
		On("PUT", aimP+"/mcp-proxies/p1/_import/definition", `{"id":"p1"}`).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))

	token := mcpclitest.Token(t, re, NewMCPProxyCmd, "reimport", "p1", "-f", redef)

	err := re.Factory("json").Run(NewMCPProxyCmd, "reimport", "p1", "-f", redef, "--confirm", token)
	if code := mcpclitest.Code(err); code != 6 || !strings.Contains(err.Error(), "description") {
		t.Fatalf("reimport description: exit = %d (%v), want 6", code, err)
	}

	dup := dupServer(true, "JWT").On("GET", aimP+"/mcp-proxies/p2", proxyJSON("p2", "PROXY", false))
	if code := mcpclitest.Code(dup.Factory("json").Run(NewMCPProxyCmd, "duplicate", "p1", "--context-path", "/copy")); code != 6 {
		t.Fatalf("duplicate path: exit = %d, want 6", code)
	}

	for _, c := range dup.Mutating() {
		if strings.HasPrefix(c, "DELETE") {
			t.Fatalf("duplicate mismatch deleted something: %v", dup.Mutating())
		}
	}
}

// Duplicate: refusals (no --context-path, a taken path) make no write; the
// route of a run; an API-key source stays write (the negative fixture of
// the keyless escalation).
func TestDuplicateRefusalsRouteAndTier(t *testing.T) {
	none := newServer()
	if code := mcpclitest.Code(none.Factory("json").Run(NewMCPProxyCmd, "duplicate", "p1")); code != 2 || len(none.Calls()) != 0 {
		t.Fatalf("no --context-path: exit = %d, calls %v", code, none.Calls())
	}

	taken := dupServer(false, "API_KEY")
	if code := mcpclitest.Code(taken.Factory("json").Run(NewMCPProxyCmd, "duplicate", "p1", "--context-path", "/copy")); code != 6 {
		t.Fatalf("taken path: exit = %d, want 6", code)
	}

	for _, c := range taken.Mutating() {
		if strings.Contains(c, "_duplicate") {
			t.Fatal("duplicated onto a taken path")
		}
	}

	if p := mcpclitest.Plan(t, dupServer(true, "API_KEY"), NewMCPProxyCmd, "duplicate", "p1", "--context-path", "/copy"); p.Tier != "write" {
		t.Fatalf("api-key source tier = %s", p.Tier)
	}

	s := dupServer(true, "API_KEY")
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "duplicate", "p1", "--context-path", "/copy", "--version", "2"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/p1", "POST "+aimP+"/mcp-proxies/_verify/paths", "GET "+v2P+"/apis/p1/plans",
		"POST "+aimP+"/mcp-proxies/p1/_duplicate", "GET "+aimP+"/mcp-proxies/p2", "GET "+aimP+"/deployable/p2/general")

	if b := s.Body(t, "POST", aimP+"/mcp-proxies/p1/_duplicate"); b["version"] != "2" || b["name"] != nil {
		t.Fatalf("body = %v (the duplicate request has no name)", b)
	}

	if a := mcpclitest.Action(t, e); a["deploymentState"] != "NEED_REDEPLOY" {
		t.Fatalf("action = %v", a)
	}
}

// set --section protocol-versions: the PUT carries only the section keys,
// version lists compare as sets (reordering is no change), and the
// read-back must show the new set.
func TestSetProtocolVersions(t *testing.T) {
	versions := writeFile(t, "v.json", `{"supportedProtocolVersions":["2025-06-18","2025-11-25"],"other":1}`)
	after := proxyWith("PROXY", "u", "none", map[string]any{"supportedProtocolVersions": []string{"2025-11-25", "2025-06-18"}})
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil), after).
		On("PUT", aimP+"/mcp-proxies/p1/protocol-versions", `{}`).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "set", "p1", "--section", "protocol-versions", "-f", versions, "--no-deploy"); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "PUT", aimP+"/mcp-proxies/p1/protocol-versions"); len(b) != 1 || mcpclitest.Len(b["supportedProtocolVersions"]) != 2 {
		t.Fatalf("PUT body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "updated" || a["section"] != "protocol-versions" {
		t.Fatalf("action = %v", a)
	}

	// Reordered list: unchanged, no write.
	same := newServer().On("GET", aimP+"/mcp-proxies/p1", after)
	if err := same.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "protocol-versions", "-f", versions); err != nil || len(same.Mutating()) != 0 {
		t.Fatalf("reordered: err %v, mutating %v", err, same.Mutating())
	}

	// The read-back still shows the old set: exit 6.
	stale := newServer().On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil)).
		On("PUT", aimP+"/mcp-proxies/p1/protocol-versions", `{}`).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	if code := mcpclitest.Code(stale.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "protocol-versions", "-f", versions, "--no-deploy")); code != 6 {
		t.Fatalf("stale read-back: exit = %d, want 6", code)
	}
}

// export: json and yaml carry equal data; a missing proxy is exit 5 with an
// empty stdout.
func TestExportOutputsAndMissing(t *testing.T) {
	s := newServer().On("GET", aimP+"/mcp-proxies/p1/_export", `{"api":{"name":"weather"},"plans":[{"name":"Default"}],"gamma":{"mode":"PROXY"}}`).
		Fail("GET", aimP+"/mcp-proxies/p9/_export", 404, `{"message":"not found"}`)

	docs := map[string]any{}

	for _, format := range []string{"json", "yaml"} {
		e := s.Factory(format)
		if err := e.Run(NewMCPProxyCmd, "export", "p1"); err != nil {
			t.Fatal(err)
		}

		var v any
		if format == "json" {
			_ = json.Unmarshal(e.Out.Bytes(), &v)
		} else {
			_ = yaml.Unmarshal(e.Out.Bytes(), &v)
		}

		b, _ := json.Marshal(v)

		var norm any
		_ = json.Unmarshal(b, &norm)
		docs[format] = norm
	}

	if docs["json"] == nil || !reflect.DeepEqual(docs["json"], docs["yaml"]) {
		t.Fatalf("json and yaml differ: %v / %v", docs["json"], docs["yaml"])
	}

	e := s.Factory("json")
	if code := mcpclitest.Code(e.Run(NewMCPProxyCmd, "export", "p9")); code != 5 || e.Out.Len() != 0 {
		t.Fatalf("missing: exit = %d, stdout %q", code, e.Out.String())
	}
}

// human-approval disable (T2, D): the route and body of a confirmed run, an
// already-disabled proxy needs no token and makes no write, and a read-back
// that still shows it on is exit 6.
func TestHumanApprovalDisableConfirmedUnchangedAndReadBack(t *testing.T) {
	token := mcpclitest.Token(t, hitlServer(true, true, false), NewMCPProxyCmd, "human-approval", "disable", "p1")
	s := hitlServer(true, true, false)

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "human-approval", "disable", "p1", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/p1/human-approval", "GET "+aimP+"/deployable/p1/general",
		"PUT "+aimP+"/mcp-proxies/p1/human-approval", "GET "+aimP+"/mcp-proxies/p1/human-approval", "GET "+aimP+"/deployable/p1/general")

	if b := s.Body(t, "PUT", aimP+"/mcp-proxies/p1/human-approval"); b["enabled"] != false {
		t.Fatalf("PUT body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "human-approval-disabled" || a["enabled"] != false {
		t.Fatalf("action = %v", a)
	}

	off := hitlServer(true, false, false)
	e = off.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "human-approval", "disable", "p1"); err != nil || len(off.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("already off: err %v, mutating %v", err, off.Mutating())
	}

	stuck := newServer().
		On("GET", aimP+"/mcp-proxies/p1/human-approval", `{"enabled":true,"managedByAutomation":false}`).
		On("PUT", aimP+"/mcp-proxies/p1/human-approval", `{"enabled":true}`).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	token = mcpclitest.Token(t, stuck, NewMCPProxyCmd, "human-approval", "disable", "p1")

	if code := mcpclitest.Code(stuck.Factory("json").Run(NewMCPProxyCmd, "human-approval", "disable", "p1", "--confirm", token)); code != 6 {
		t.Fatalf("stuck read-back: exit = %d, want 6", code)
	}
}

// human-approval enable: the exact route (licence read first, then the
// state, the PUT and the read-back), and get in json, yaml and as an error.
func TestHumanApprovalEnableRouteAndGetOutputs(t *testing.T) {
	s := hitlServer(true, false, false)
	if err := s.Factory("json").Run(NewMCPProxyCmd, "human-approval", "enable", "p1"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/_settings", "GET "+aimP+"/mcp-proxies/p1/human-approval", "GET "+aimP+"/deployable/p1/general",
		"PUT "+aimP+"/mcp-proxies/p1/human-approval", "GET "+aimP+"/mcp-proxies/p1/human-approval", "GET "+aimP+"/deployable/p1/general")

	g := newServer().On("GET", aimP+"/mcp-proxies/p1/human-approval", `{"enabled":true,"managedByAutomation":false}`).
		Fail("GET", aimP+"/mcp-proxies/p9/human-approval", 404, `{"message":"not found"}`)

	for _, format := range []string{"json", "yaml"} {
		e := g.Factory(format)
		if err := e.Run(NewMCPProxyCmd, "human-approval", "get", "p1"); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(e.Out.String(), "enabled") || !strings.Contains(e.Out.String(), "true") {
			t.Fatalf("%s = %q", format, e.Out.String())
		}
	}

	e := g.Factory("json")
	if code := mcpclitest.Code(e.Run(NewMCPProxyCmd, "human-approval", "get", "p9")); code != 5 || e.Out.Len() != 0 {
		t.Fatalf("missing: exit = %d", code)
	}
}
