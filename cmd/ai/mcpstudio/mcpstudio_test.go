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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	aimP = mcpclitest.AIM
	v2P  = mcpclitest.V2
)

func studio(fga bool, authType string, tools ...string) string {
	ts := []any{}
	for _, t := range tools {
		ts = append(ts, map[string]any{"id": t, "name": "n-" + t})
	}

	cfg := map[string]any{"specification": map[string]any{"tools": ts, "prompts": []any{map[string]any{"id": "pr1"}}, "resources": []any{}}}
	if authType != "" {
		cfg["upstreamAuth"] = map[string]any{"type": authType, "token": "CANARY-UPSTREAM-studio"}
	}

	b, _ := json.Marshal(map[string]any{"id": "st1", "name": "toolbelt", "mode": "STUDIO", "fgaEnabled": fga, "contextPath": "/tb",
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": cfg}}}}})

	return string(b)
}

// created is a studio as AIM answers right after a create: the request's
// name, context path, FGA and tools, no prompt or resource.
func created(fga bool, name, ctx string, tools ...string) string {
	ts := []any{}
	for _, t := range tools {
		ts = append(ts, map[string]any{"id": t, "name": "n-" + t})
	}

	b, _ := json.Marshal(map[string]any{"id": "st1", "name": name, "mode": "STUDIO", "fgaEnabled": fga, "contextPath": ctx,
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": map[string]any{
			"specification": map[string]any{"tools": ts, "prompts": []any{}, "resources": []any{}}}}}}}})

	return string(b)
}

const deployed = `{"deploymentState":"DEPLOYED"}`

// newFake answers every catalog item read as an MCP tool (the tool check of
// create and compose, spike WP3-COMPL-14b).
func newFake() *mcpclitest.Server {
	return mcpclitest.New().On("GET", aimP+"/catalog/items/[^/]+", `{"kind":"mcp-tool"}`)
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestCreateBuildsTheStudioAndChecksTheToolSet(t *testing.T) {
	s := newFake().
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-studios", `{"id":"st1"}`).
		On("GET", aimP+"/mcp-proxies/st1", created(true, "toolbelt", "/tb", "t1", "t2")).
		On("GET", aimP+"/deployable/st1/general", deployed)
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, "create", "--name", "toolbelt", "--context-path", "tb", "--tool", "t1", "--tool", "t2", "--fga"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/items/t1", "GET "+aimP+"/catalog/items/t2",
		"POST "+aimP+"/mcp-proxies/_verify/paths", "POST "+aimP+"/mcp-studios",
		"GET "+aimP+"/mcp-proxies/st1", "GET "+aimP+"/deployable/st1/general")

	b := s.Body(t, "POST", aimP+"/mcp-studios")
	if b["fgaEnabled"] != true || b["contextPath"] != "/tb" || mcpclitest.Len(b["supportedProtocolVersions"]) != 1 {
		t.Fatalf("body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["tools"] != float64(2) || a["fgaEnabled"] != true || a["status"] != "created" {
		t.Fatalf("action = %v", a)
	}
}

func TestCreateReadBackWithMissingToolsIsExit6(t *testing.T) {
	s := newFake().
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-studios", `{"id":"st1"}`).
		On("GET", aimP+"/mcp-proxies/st1", created(false, "x", "/x", "t1")).
		On("GET", aimP+"/deployable/st1/general", deployed)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "create", "--name", "x", "--context-path", "/x", "--tool", "t1", "--tool", "t2")); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

func TestCreateNotesFGAOffAndRefusesBadInput(t *testing.T) {
	s := newFake().On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`)
	plan := mcpclitest.Plan(t, s, NewMCPStudioCmd, "create", "--name", "x", "--context-path", "/x", "--tool", "t1", "--plan-security", "keyless")

	notes := strings.Join(plan.Notes, " ")
	if !strings.Contains(notes, "FGA is off") || !strings.Contains(notes, "KEYLESS") {
		t.Fatalf("notes = %v", plan.Notes)
	}

	masked := writeFile(t, "a.json", `{"type":"bearer","token":"********"}`)

	for _, args := range [][]string{
		{"create", "--name", "x", "--context-path", "/x"},
		{"create", "--name", "x", "--context-path", "/x", "--tool", "t1", "--upstream-auth-file", masked, "--upstream-auth-server", "s1"},
		{"create", "--name", "x", "--context-path", "/x", "--tool", "t1", "--upstream-auth-server", "s1"},
	} {
		s := newFake()
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%v: exit = %d, calls %v", args, code, s.Calls())
		}
	}
}

func composeServer(fga bool, before, after []string) *mcpclitest.Server {
	return newFake().
		On("GET", aimP+"/mcp-proxies/st1", studio(fga, "bearer", before...), studio(fga, "bearer", after...)).
		On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

// Adding a tool while FGA is off escalates to dangerous (T7): exit 2 without
// a token, then the confirmed run PUTs, redeploys and reads back.
func TestComposeAddEscalatesWhenFGAIsOff(t *testing.T) {
	s := composeServer(false, []string{"t1"}, []string{"t1", "t2"})

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}

	s = composeServer(false, []string{"t1"}, []string{"t1", "t2"}).On("GET", aimP+"/mcp-proxies/st1", studio(false, "bearer", "t1"))
	plan := mcpclitest.Plan(t, s, NewMCPStudioCmd, "compose", "st1", "--add", "t2")

	if plan.Tier != "dangerous" {
		t.Fatalf("plan tier = %s, want dangerous", plan.Tier)
	}

	s.On("GET", aimP+"/mcp-proxies/st1", studio(false, "bearer", "t1"), studio(false, "bearer", "t1", "t2"))

	e := s.Factory("json")
	if err := e.Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2", "--confirm", plan.ConfirmToken); err != nil {
		t.Fatal(err)
	}

	spec, _ := s.Body(t, "PUT", aimP+"/mcp-studios/st1/specification")["specification"].(map[string]any)
	if mcpclitest.Len(spec["tools"]) != 2 || mcpclitest.Len(spec["promptIds"]) != 1 {
		t.Fatalf("specification = %v (prompts must be kept)", spec)
	}

	if a := mcpclitest.Action(t, e); a["tools"] != float64(2) || a["added"] != float64(1) {
		t.Fatalf("action = %v", a)
	}
}

func TestComposeWithFGAOnStaysWrite(t *testing.T) {
	s := composeServer(true, []string{"t1"}, []string{"t1", "t2"})
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/st1", "GET "+aimP+"/catalog/items/t2", "GET "+aimP+"/deployable/st1/general", "PUT "+aimP+"/mcp-studios/st1/specification",
		"POST "+v2P+"/apis/st1/deployments", "GET "+aimP+"/deployable/st1/general", "GET "+aimP+"/mcp-proxies/st1")
}

func TestComposeRemoveOnFGAOffStaysWrite(t *testing.T) {
	s := composeServer(false, []string{"t1", "t2"}, []string{"t1"})

	if err := s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--remove", "t2"); err != nil {
		t.Fatalf("remove needs no token: %v", err)
	}
}

// The read-back must show the new set: a PUT that the server accepts but
// does not apply (the 4.3-alpha no-op) is exit 6.
func TestComposeTrustsTheReadBackNotThePutStatus(t *testing.T) {
	s := composeServer(true, []string{"t1"}, []string{"t1"})

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2")); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

func TestComposeSameSetIsUnchangedAndProxyModeIsExit8(t *testing.T) {
	s := composeServer(false, []string{"t1"}, []string{"t1"})
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, "compose", "st1", "--tool", "t1"); err != nil || len(s.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("err %v, mutating %v", err, s.Mutating())
	}

	p := newFake().On("GET", aimP+"/mcp-proxies/p1", `{"id":"p1","mode":"PROXY"}`)
	if code := mcpclitest.Code(p.Factory("json").Run(NewMCPStudioCmd, "compose", "p1", "--add", "t2")); code != 8 || len(p.Mutating()) != 0 {
		t.Fatalf("PROXY mode exit = %d", code)
	}

	for _, args := range [][]string{{"compose", "st1"}, {"compose", "st1", "--tool", "a", "--add", "b"}, {"compose", "st1", "--remove", "t1"}} {
		s := composeServer(false, []string{"t1"}, []string{"t1"})
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, args...)); code != 2 || len(s.Mutating()) != 0 {
			t.Fatalf("%v: exit = %d", args, code)
		}
	}
}

func TestSetUpstreamAuthIsDangerousKeepsToolsAndReadsBack(t *testing.T) {
	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"new-upstream-token-0123456789"}`)
	t.Cleanup(aicmd.ResetSecrets)

	s := upstreamAuthServer().
		On("GET", aimP+"/mcp-proxies/st1", studio(true, "passthrough", "t1")).
		On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}

	token := mcpclitest.Token(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth)
	s.On("GET", aimP+"/mcp-proxies/st1", studio(true, "passthrough", "t1"), studio(true, "bearer", "t1"))

	e := s.Factory("json")
	if err := e.Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "PUT", aimP+"/mcp-studios/st1/specification")
	ua, _ := b["upstreamAuth"].([]any)
	entry, _ := ua[0].(map[string]any)
	spec, _ := b["specification"].(map[string]any)

	if entry["catalogSourceId"] != "srv1" || mcpclitest.Len(spec["tools"]) != 1 {
		t.Fatalf("PUT body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["upstreamAuthType"] != "bearer" || strings.Contains(e.Out.String(), "new-upstream-token") {
		t.Fatalf("action = %v", a)
	}
}

// TestSetUpstreamAuthNoneReadsBackAnAbsentAuth: AIM 4.14.3 stores no
// upstreamAuth object for {type: none} (spike 9013794b), so the read-back
// must take an absent one as none (it was exit 6 after a successful write);
// an absent one is still a mismatch for any other type.
func TestSetUpstreamAuthNoneReadsBackAnAbsentAuth(t *testing.T) {
	files := map[string]string{"none": `{"type":"none"}`, "api-key": `{"type":"api-key","apiKeyHeader":"X-Api-Key","apiKey":"new-upstream-key-0123456789"}`}

	for typ, want := range map[string]int{"none": 0, "api-key": 6} {
		t.Run(typ, func(t *testing.T) {
			auth := writeFile(t, "auth.json", files[typ])
			t.Cleanup(aicmd.ResetSecrets)

			s := upstreamAuthServer().
				On("GET", aimP+"/mcp-proxies/st1", studio(true, "passthrough", "t1")).
				On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
				On("POST", v2P+"/apis/st1/deployments", ``).
				On("GET", aimP+"/deployable/st1/general", deployed)

			token := mcpclitest.Token(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth)
			s.On("GET", aimP+"/mcp-proxies/st1", studio(true, "passthrough", "t1"), studio(true, "", "t1"))

			e := s.Factory("json")
			err := e.Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth, "--confirm", token)

			if code := mcpclitest.Code(err); code != want {
				t.Fatalf("exit = %d, want %d", code, want)
			}

			if want == 0 && mcpclitest.Action(t, e)["upstreamAuthType"] != "none" {
				t.Fatalf("action %s", e.Out.String())
			}
		})
	}
}

// upstreamAuthServer answers the catalog server srv1, which owns tool t1.
func upstreamAuthServer() *mcpclitest.Server {
	return newFake().
		On("GET", aimP+"/catalog/mcp-servers/srv1", `{"id":"srv1","definition":{"serverInfo":{"name":"weather"}},"extensions":{"endpoint":"https://user:pw@mcp.example.com/mcp?k=v"}}`).
		On("GET", aimP+"/catalog/mcp-servers/srv1/tools", `{"data":[{"id":"t1"}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`).
		On("GET", aimP+"/catalog/mcp-servers/other", `{"id":"other","definition":{"serverInfo":{"name":"other"}}}`).
		On("GET", aimP+"/catalog/mcp-servers/other/tools", `{"data":[{"id":"t9"}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`).
		On("GET", aimP+"/catalog/mcp-servers/not-an-id", "!400")
}

// Review SEC-WP3-01: --server must name a catalog server whose tools the
// studio serves, and the plan names its endpoint host (no userinfo, no
// query) and the current deployment state.
func TestSetUpstreamAuthChecksTheServerAndShowsTheDestination(t *testing.T) {
	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"new-upstream-token-0123456789"}`)
	t.Cleanup(aicmd.ResetSecrets)

	for _, server := range []string{"other", "missing", "not-an-id"} {
		s := upstreamAuthServer().On("GET", aimP+"/mcp-proxies/st1", studio(true, "passthrough", "t1"))

		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", server, "-f", auth, "--dry-run")); code != 2 || len(s.Mutating()) != 0 {
			t.Fatalf("--server %s: exit = %d, mutating %v", server, code, s.Mutating())
		}
	}

	s := upstreamAuthServer().
		On("GET", aimP+"/mcp-proxies/st1", studio(true, "passthrough", "t1")).
		On("GET", aimP+"/deployable/st1/general", `{"deploymentState":"NEED_REDEPLOY"}`)
	plan := mcpclitest.Plan(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth)
	text := strings.Join(plan.Notes, "\n") + plan.Items[0].Description

	for _, want := range []string{"catalog server: weather", "upstream endpoint: https://mcp.example.com/mcp", "sent to mcp.example.com",
		"current deploymentState: NEED_REDEPLOY (pending changes"} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan lacks %q:\n%s", want, text)
		}
	}

	if strings.Contains(text, "user:pw") || strings.Contains(text, "k=v") {
		t.Fatalf("plan shows userinfo or query:\n%s", text)
	}
}

// Review SEC-WP3-01: another endpoint with the same auth type is not a
// read-back of this server's endpoint.
func TestSetUpstreamAuthReadBackLooksAtTheServersEndpoint(t *testing.T) {
	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"new-upstream-token-0123456789"}`)
	t.Cleanup(aicmd.ResetSecrets)

	two := func(authT1, authT9 string) string {
		ep := func(tool, at string) map[string]any {
			return map[string]any{"configuration": map[string]any{"upstreamAuth": map[string]any{"type": at},
				"specification": map[string]any{"tools": []any{map[string]any{"id": tool}}}}}
		}
		b, _ := json.Marshal(map[string]any{"id": "st1", "mode": "STUDIO", "fgaEnabled": true,
			"endpointGroups": []any{map[string]any{"endpoints": []any{ep("t1", authT1), ep("t9", authT9)}}}})

		return string(b)
	}

	s := upstreamAuthServer().
		On("GET", aimP+"/mcp-proxies/st1", two("passthrough", "bearer")).
		On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)
	token := mcpclitest.Token(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", auth, "--confirm", token)); code != 6 {
		t.Fatalf("exit = %d, want 6 (t1's endpoint still shows passthrough)", code)
	}
}

// Review SEC-WP3-04: a keyless studio create is dangerous.
func TestCreateKeylessStudioIsDangerous(t *testing.T) {
	s := newFake().On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`)

	plan := mcpclitest.Plan(t, s, NewMCPStudioCmd, "create", "--name", "tb", "--context-path", "/tb", "--tool", "t1", "--plan-security", "keyless")
	if plan.Tier != "dangerous" || !strings.Contains(strings.Join(plan.Notes, " "), "KEYLESS") {
		t.Fatalf("plan = %+v", plan)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "create", "--name", "tb", "--context-path", "/tb", "--tool", "t1", "--plan-security", "keyless")); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	for _, c := range s.Mutating() {
		if c == "POST "+aimP+"/mcp-studios" {
			t.Fatal("created without a token")
		}
	}

	if p := mcpclitest.Plan(t, s, NewMCPStudioCmd, "create", "--name", "tb", "--context-path", "/tb", "--tool", "t1"); p.Tier != "write" {
		t.Fatalf("api-key create tier = %s", p.Tier)
	}
}
