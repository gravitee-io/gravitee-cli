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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

func proxyWith(mode, serverURL, authType string, extra map[string]any) string {
	m := map[string]any{
		"id": "p1", "name": "weather", "mode": mode, "serverUrl": serverURL, "contextPath": "/weather",
		"supportedProtocolVersions": []string{"2025-11-25"}, "endpointProtocolVersions": []string{"2025-11-25"},
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": map[string]any{
			"upstreamAuth": map[string]any{"type": authType, "token": canary}}}}}},
	}
	for k, v := range extra {
		m[k] = v
	}

	b, _ := json.Marshal(m)

	return string(b)
}

func connServer(mode string) *mcpclitest.Server {
	return newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyWith(mode, "https://mcp.example.com/mcp", "passthrough", nil)).
		On("PUT", aimP+"/mcp-proxies/p1/connection", `{}`).
		On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
}

func TestSetConnectionIsDangerousAndKeepsTheServerURL(t *testing.T) {
	s := connServer("PROXY")
	conn := writeFile(t, "conn.json", `{"upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)
	t.Cleanup(aicmd.ResetSecrets)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set-connection", "p1", "-f", conn)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}

	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn)
	s.On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "https://mcp.example.com/mcp", "passthrough", nil),
		proxyWith("PROXY", "https://mcp.example.com/mcp", "bearer", nil))

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "set-connection", "p1", "-f", conn, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "PUT", aimP+"/mcp-proxies/p1/connection")
	if b["serverUrl"] != "https://mcp.example.com/mcp" {
		t.Fatalf("PUT body serverUrl = %v", b["serverUrl"])
	}

	a := mcpclitest.Action(t, e)
	if a["upstreamAuthType"] != "bearer" || a["status"] != "connection-updated" || strings.Contains(e.Out.String(), "rotated-token") {
		t.Fatalf("action = %v", a)
	}
}

func TestSetConnectionOnAStudioIsExit8(t *testing.T) {
	s := connServer("STUDIO")
	conn := writeFile(t, "conn.json", `{"upstreamAuth":{"type":"none"}}`)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set-connection", "p1", "-f", conn)); code != 8 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}
}

func TestSetConnectionReadBackMismatchIsExit6(t *testing.T) {
	s := connServer("PROXY")
	conn := writeFile(t, "conn.json", `{"upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)
	t.Cleanup(aicmd.ResetSecrets)
	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set-connection", "p1", "-f", conn, "--confirm", token)); code != 6 {
		t.Fatalf("exit = %d, want 6 (the read-back still shows passthrough)", code)
	}
}

// proxyWithoutAuth is a PROXY whose endpoint stores no upstreamAuth, as AIM
// 4.14.3 stores {type: none} and {type: passthrough} (spike 9013794b).
func proxyWithoutAuth() string {
	b, _ := json.Marshal(map[string]any{
		"id": "p1", "name": "weather", "mode": "PROXY", "serverUrl": "https://mcp.example.com/mcp", "contextPath": "/weather",
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": map[string]any{}}}}},
	})

	return string(b)
}

// TestSetConnectionNoneAndPassthroughReadBackAsNone: the server answers 200
// and stores no upstreamAuth for either type on a proxy; the read-back must
// accept that (it was exit 6 after a successful write), and the passthrough
// plan says it is stored as none.
func TestSetConnectionNoneAndPassthroughReadBackAsNone(t *testing.T) {
	for _, typ := range []string{"none", "passthrough"} {
		t.Run(typ, func(t *testing.T) {
			s := connServer("PROXY")
			conn := writeFile(t, "conn.json", `{"upstreamAuth":{"type":"`+typ+`"}}`)

			plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn)
			if notes := strings.Join(plan.Notes, " "); (typ == "passthrough") != strings.Contains(notes, "stored as none") ||
				strings.Contains(notes, "as it came") {
				t.Fatalf("notes %v", plan.Notes)
			}

			token := mcpclitest.Token(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn)
			s.On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "https://mcp.example.com/mcp", "passthrough", nil), proxyWithoutAuth())

			e := s.Factory("json")
			if err := e.Run(NewMCPProxyCmd, "set-connection", "p1", "-f", conn, "--confirm", token); err != nil {
				t.Fatal(err)
			}

			if a := mcpclitest.Action(t, e); a["upstreamAuthType"] != "none" || a["status"] != "connection-updated" {
				t.Fatalf("action = %v", a)
			}
		})
	}
}

func TestSetConnectionBearerOverNoneIsStillAMismatch(t *testing.T) {
	s := connServer("PROXY")
	s.On("GET", aimP+"/mcp-proxies/p1", proxyWithoutAuth())
	conn := writeFile(t, "conn.json", `{"upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)
	t.Cleanup(aicmd.ResetSecrets)
	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set-connection", "p1", "-f", conn, "--confirm", token)); code != 6 {
		t.Fatalf("exit = %d, want 6 (the read-back stores no credential)", code)
	}
}

func TestSetSectionUnchangedSendsNoPut(t *testing.T) {
	s := newServer().On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil))
	f := writeFile(t, "ep.json", `{"contextPath":"weather"}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "set", "p1", "--section", "entrypoints", "-f", f); err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("err %v, mutating %v", err, s.Mutating())
	}

	if mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("out = %s", e.Out.String())
	}

	v := writeFile(t, "v.json", `{"supportedProtocolVersions":["2025-11-25"]}`)
	if err := s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "protocol-versions", "-f", v); err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("versions: err %v, mutating %v", err, s.Mutating())
	}
}

func TestSetSectionPutsDeploysAndReadsBack(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil),
			proxyWith("PROXY", "u", "none", map[string]any{"contextPath": "/weather2"})).
		On("PUT", aimP+"/mcp-proxies/p1/entrypoints", `{}`).
		On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	f := writeFile(t, "ep.json", `{"contextPath":"/weather2","ignored":"x"}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "set", "p1", "--section", "entrypoints", "-f", f); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/p1", "GET "+aimP+"/deployable/p1/general", "PUT "+aimP+"/mcp-proxies/p1/entrypoints",
		"POST "+v2P+"/apis/p1/deployments", "GET "+aimP+"/deployable/p1/general", "GET "+aimP+"/mcp-proxies/p1")

	if b := s.Body(t, "PUT", aimP+"/mcp-proxies/p1/entrypoints"); len(b) != 1 || b["contextPath"] != "/weather2" {
		t.Fatalf("PUT body = %v", b)
	}
}

func TestSetSectionRefusals(t *testing.T) {
	f := writeFile(t, "ep.json", `{"contextPath":"/w2"}`)
	none := writeFile(t, "none.json", `{"other":1}`)

	for name, args := range map[string][]string{
		"connection is not a set section": {"set", "p1", "--section", "connection", "-f", f},
		"no section key":                  {"set", "p1", "--section", "entrypoints", "-f", none},
	} {
		s := newServer().On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil))
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%s: exit = %d, calls %v", name, code, s.Calls())
		}
	}

	// The PUT succeeded but the read-back does not show the change.
	s := newServer().On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil)).
		On("PUT", aimP+"/mcp-proxies/p1/entrypoints", `{}`).On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "entrypoints", "-f", f)); code != 6 {
		t.Fatalf("read-back mismatch exit = %d, want 6", code)
	}
}

func hitlServer(licensed, enabled, managed bool) *mcpclitest.Server {
	features := `[]`
	if licensed {
		features = `["gamma-aim-hitl"]`
	}

	cur, _ := json.Marshal(map[string]bool{"enabled": enabled, "managedByAutomation": managed})
	next, _ := json.Marshal(map[string]bool{"enabled": !enabled, "managedByAutomation": managed})

	return newServer().
		On("GET", aimP+"/_settings", `{"features":[],"licensedFeatures":`+features+`}`).
		On("GET", aimP+"/mcp-proxies/p1/human-approval", string(cur), string(next)).
		On("PUT", aimP+"/mcp-proxies/p1/human-approval", `{"enabled":true,"deployment":"DEPLOYED"}`).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
}

func TestHumanApprovalEnable(t *testing.T) {
	s := hitlServer(true, false, false)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "human-approval", "enable", "p1"); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "PUT", aimP+"/mcp-proxies/p1/human-approval"); b["enabled"] != true {
		t.Fatalf("PUT body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["enabled"] != true || a["status"] != "human-approval-enabled" || a["deploymentState"] != "DEPLOYED" {
		t.Fatalf("action = %v", a)
	}
}

func TestHumanApprovalRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		s    *mcpclitest.Server
		args []string
		code int
	}{
		"no licence":           {hitlServer(false, false, false), []string{"human-approval", "enable", "p1"}, 8},
		"managed by apply":     {hitlServer(true, false, true), []string{"human-approval", "enable", "p1"}, 6},
		"disable is dangerous": {hitlServer(true, true, false), []string{"human-approval", "disable", "p1"}, 2},
	} {
		if code := mcpclitest.Code(tc.s.Factory("json").Run(NewMCPProxyCmd, tc.args...)); code != tc.code || len(tc.s.Mutating()) != 0 {
			t.Fatalf("%s: exit = %d (want %d), mutating %v", name, code, tc.code, tc.s.Mutating())
		}
	}

	s := hitlServer(true, true, false)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "human-approval", "enable", "p1"); err != nil || len(s.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("already enabled: err %v, mutating %v", err, s.Mutating())
	}
}

func TestHumanApprovalGetPrintsTheFlags(t *testing.T) {
	s := hitlServer(true, true, false)
	e := s.Factory("table")

	if err := e.Run(NewMCPProxyCmd, "human-approval", "get", "p1"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(e.Out.String(), "ENABLED") || !strings.Contains(e.Out.String(), "true") {
		t.Fatalf("table = %q", e.Out.String())
	}
}

// V-WP3R1-04: the help and the plan say only what AIM stores for a
// passthrough connection; they make no claim about gateway forwarding,
// which no test proves.
func TestSetConnectionPassthroughTextClaimsOnlyWhatIsStored(t *testing.T) {
	long := setConnectionLong(t)
	for _, text := range []string{long, passthroughNote} {
		if strings.Contains(text, "as it came") || strings.Contains(text, "forwards the caller") {
			t.Fatalf("unproved forwarding claim: %q", text)
		}
	}

	if !strings.Contains(long, "stored as none") || !strings.Contains(passthroughNote, "not checked") {
		t.Fatalf("help %q / note %q", long, passthroughNote)
	}
}

func setConnectionLong(t *testing.T) string {
	t.Helper()

	c, _, err := NewMCPProxyCmd(mcpclitest.New().Factory("json").F).Find([]string{"set-connection"})
	if err != nil {
		t.Fatal(err)
	}

	return c.Long
}
