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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func fgaServer(mode string, fga bool) *mcpclitest.Server {
	const state = "DEPLOYED"

	return newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", mode, fga), proxyJSON("p1", mode, !fga)).
		On("GET", aimP+"/deployable/p1/general", general(state), general("DEPLOYED")).
		On("PUT", aimP+"/mcp-studios/p1/fga", `{}`).
		On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", v2P+"/apis/p1/plans", plansJSON("JWT"))
}

// plansJSON is a v2 plan page with one PUBLISHED plan per security type.
func plansJSON(types ...string) string {
	out := []string{}
	for _, t := range types {
		out = append(out, `{"status":"PUBLISHED","security":{"type":"`+t+`"}}`)
	}

	return `{"data":[` + strings.Join(out, ",") + `]}`
}

// The FGA sequence: PUT fga → POST deployments → GET general, and governed
// comes from the observed state.
func TestFgaEnableSequenceAndGoverned(t *testing.T) {
	s := fgaServer("STUDIO", false)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/mcp-proxies/p1", "GET "+aimP+"/deployable/p1/general", "GET "+v2P+"/apis/p1/plans",
		"PUT "+aimP+"/mcp-studios/p1/fga", "POST "+v2P+"/apis/p1/deployments",
		"GET "+aimP+"/deployable/p1/general", "GET "+aimP+"/mcp-proxies/p1")

	if b := s.Body(t, "PUT", aimP+"/mcp-studios/p1/fga"); b["enabled"] != true {
		t.Fatalf("PUT body = %v", b)
	}

	a := mcpclitest.Action(t, e)
	if a["status"] != "fga-enabled" || a["fgaEnabled"] != true || a["governed"] != true || a["deploymentState"] != "DEPLOYED" {
		t.Fatalf("action = %v", a)
	}
}

func TestFgaNoDeployIsNotGoverned(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "STUDIO", false), proxyJSON("p1", "STUDIO", true)).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"), general("NEED_REDEPLOY")).
		On("PUT", aimP+"/mcp-studios/p1/fga", `{}`).
		On("GET", v2P+"/apis/p1/plans", plansJSON("JWT"))
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1", "--no-deploy"); err != nil {
		t.Fatal(err)
	}

	for _, c := range s.Calls() {
		if strings.Contains(c, "/deployments") {
			t.Fatalf("--no-deploy deployed: %v", s.Calls())
		}
	}

	if a := mcpclitest.Action(t, e); a["governed"] != false || !strings.Contains(e.Err.String(), "Warning") {
		t.Fatalf("action %v, stderr %q", a, e.Err.String())
	}
}

// On a PROXY-mode proxy FGA goes through the API flows: dangerous, so a run
// without a token is exit 2 and writes nothing.
func TestFgaOnAProxyModeProxyNeedsAToken(t *testing.T) {
	s := fgaServer("PROXY", false).On("GET", defP1, `{"id":"p1","flows":[]}`)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "fga", "enable", "p1")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}
}

func TestFgaAlreadyEnabledAndDeployedIsUnchanged(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "STUDIO", true)).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED")).
		On("GET", v2P+"/apis/p1/plans", plansJSON("OAUTH2"))
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1"); err != nil || len(s.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("err %v, mutating %v", err, s.Mutating())
	}
}

func TestFgaDisableIsDangerous(t *testing.T) {
	s := fgaServer("STUDIO", true)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "fga", "disable", "p1")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}

	s = fgaServer("STUDIO", true).On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "STUDIO", true))
	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "fga", "disable", "p1")
	s.On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "STUDIO", true), proxyJSON("p1", "STUDIO", false))

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "fga", "disable", "p1", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["fgaEnabled"] != false || a["governed"] != false || a["status"] != "fga-disabled" {
		t.Fatalf("action = %v", a)
	}
}

func createServer(free bool) *mcpclitest.Server {
	ok := `{"ok":false}`
	if free {
		ok = `{"ok":true}`
	}

	return newServer().
		On("POST", aimP+"/mcp-proxies/_verify/paths", ok).
		On("POST", aimP+"/mcp-proxies", `{"id":"p9"}`).
		On("GET", aimP+"/mcp-proxies/p9", proxyJSON("p9", "PROXY", false)).
		On("GET", aimP+"/deployable/p9/general", general("DEPLOYED"))
}

func TestCreateVerifiesThePathCreatesAndReadsBack(t *testing.T) {
	s := createServer(true)
	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"upstream-token-0123456789"}`)
	t.Cleanup(aicmd.ResetSecrets)

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "create", "--name", "weather", "--context-path", "weather",
		"--server-url", "https://mcp.example.com/mcp", "--upstream-auth-file", auth); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "POST "+aimP+"/mcp-proxies/_verify/paths", "POST "+aimP+"/mcp-proxies",
		"GET "+aimP+"/mcp-proxies/p9", "GET "+aimP+"/deployable/p9/general")

	b := s.Body(t, "POST", aimP+"/mcp-proxies")
	plans, _ := b["plans"].([]any)
	plan, _ := plans[0].(map[string]any)
	sec, _ := plan["security"].(map[string]any)

	if b["mode"] != "PROXY" || b["contextPath"] != "/weather" || sec["type"] != "API_KEY" || b["deploy"] != true {
		t.Fatalf("create body = %v", b)
	}

	if aicmd.ScrubString("x upstream-token-0123456789 y") == "x upstream-token-0123456789 y" {
		t.Fatal("the upstream token from the auth file was not registered with the scrubber")
	}

	if a := mcpclitest.Action(t, e); a["id"] != "p9" || a["status"] != "created" || a["deploymentState"] != "DEPLOYED" {
		t.Fatalf("action = %v", a)
	}
}

func TestCreateRefusals(t *testing.T) {
	masked := writeFile(t, "masked.json", `{"type":"bearer","token":"********"}`)

	cases := map[string]struct {
		args []string
		code int
		free bool
	}{
		"missing flags":   {[]string{"create", "--name", "x"}, 2, true},
		"masked auth":     {[]string{"create", "--name", "x", "--context-path", "/x", "--server-url", "https://e.example.com", "--upstream-auth-file", masked}, 2, true},
		"bad security":    {[]string{"create", "--name", "x", "--context-path", "/x", "--server-url", "https://e.example.com", "--plan-security", "none"}, 2, true},
		"path taken":      {[]string{"create", "--name", "x", "--context-path", "/x", "--server-url", "https://e.example.com"}, 6, false},
		"file plus flags": {[]string{"create", "-f", masked, "--name", "x"}, 2, true},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := createServer(tc.free)

			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, tc.args...)); code != tc.code {
				t.Fatalf("exit = %d, want %d", code, tc.code)
			}

			for _, c := range s.Mutating() {
				if c == "POST "+aimP+"/mcp-proxies" {
					t.Fatalf("created despite the refusal: %v", s.Calls())
				}
			}
		})
	}
}

// Review : a create that opens a KEYLESS plan is dangerous, an API-key
// create stays write.
func TestCreateKeylessPlanEscalatesToDangerous(t *testing.T) {
	s := createServer(true)
	args := []string{"create", "--name", "x", "--context-path", "/x", "--server-url", "https://e.example.com", "--plan-security", "keyless"}

	plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, args...)
	if !strings.Contains(strings.Join(plan.Notes, " "), "KEYLESS") || plan.Tier != "dangerous" {
		t.Fatalf("plan = %+v", plan)
	}

	s.Reset()

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, args...)); code != 2 || len(s.Mutating()) != 1 {
		t.Fatalf("keyless create without a token: exit = %d, mutating %v (only the path check may run)", code, s.Mutating())
	}

	if plan := mcpclitest.Plan(t, createServer(true), NewMCPProxyCmd, "create", "--name", "x", "--context-path", "/x",
		"--server-url", "https://e.example.com"); plan.Tier != "write" {
		t.Fatalf("api-key create tier = %s", plan.Tier)
	}
}

func importServer() *mcpclitest.Server {
	return newServer().
		On("POST", aimP+"/mcp-proxies/_import/preview", `{"name":"weather","mode":"PROXY","contextPath":"/w","toolCount":0,"upstreamAuthProvided":true}`).
		On("POST", aimP+"/mcp-proxies/_import/definition", `{"id":"p7"}`).
		On("GET", aimP+"/mcp-proxies/p7", proxyJSON("p7", "PROXY", false)).
		On("GET", aimP+"/deployable/p7/general", general("DEPLOYED"))
}

func TestImportDryRunPreviewsAndStoresNothing(t *testing.T) {
	s := importServer()
	def := writeFile(t, "def.json", `{"api":{"name":"weather"},"gamma":{"upstreamAuth":{"type":"bearer","token":"real-token-abcdef0123"}}}`)
	t.Cleanup(aicmd.ResetSecrets)

	plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "import", "-f", def)

	mcpclitest.WantCalls(t, s, "POST "+aimP+"/mcp-proxies/_import/preview")

	if !strings.Contains(strings.Join(plan.Notes, " "), "upstream auth provided: true") {
		t.Fatalf("plan notes = %v", plan.Notes)
	}

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "import", "-f", def); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["id"] != "p7" || a["status"] != "imported" {
		t.Fatalf("action = %v", a)
	}
}

func TestImportRefusesAMaskedExport(t *testing.T) {
	s := importServer()
	def := writeFile(t, "def.json", `{"gamma":{"upstreamAuth":{"type":"bearer","token":"********"}}}`)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 2 || len(s.Calls()) != 0 {
		t.Fatalf("exit = %d, calls %v", code, s.Calls())
	}
}

func TestReimportIsDangerousAndPreviews(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false)).
		On("POST", aimP+"/mcp-proxies/p1/_import/preview", `{"name":"weather","mode":"PROXY"}`).
		On("PUT", aimP+"/mcp-proxies/p1/_import/definition", `{"id":"p1"}`).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	def := writeFile(t, "def.json", `{"api":{"name":"weather"}}`)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "reimport", "p1", "-f", def)); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	for _, c := range s.Mutating() {
		if strings.HasPrefix(c, "PUT") {
			t.Fatalf("reimport wrote without a token: %v", s.Calls())
		}
	}

	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "reimport", "p1", "-f", def)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "reimport", "p1", "-f", def, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "reimported" {
		t.Fatalf("action = %v", a)
	}
}

func TestDuplicateChecksThePathAndReadsTheCopy(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false)).
		On("GET", v2P+"/apis/p1/plans", `{"data":[{"id":"pl1","status":"PUBLISHED","security":{"type":"API_KEY"}}]}`).
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-proxies/p1/_duplicate", `{"id":"p2"}`).
		On("GET", aimP+"/mcp-proxies/p2", proxyKeys("p2", map[string]any{"contextPath": "/copy"})).
		On("GET", aimP+"/deployable/p2/general", general("DEPLOYED"))
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "duplicate", "p1", "--context-path", "copy"); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "POST", aimP+"/mcp-proxies/p1/_duplicate"); b["contextPath"] != "/copy" {
		t.Fatalf("body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["id"] != "p2" || a["sourceId"] != "p1" || a["status"] != "duplicated" {
		t.Fatalf("action = %v", a)
	}
}
