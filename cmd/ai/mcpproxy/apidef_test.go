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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	defP1 = "/management/v2/environments/DEFAULT/apis/p1"
	// defStored is a stored V4 definition with one PEP flow (live shape:
	// the server adds ids, enabled and empty phases).
	defStored = `{"id":"p1","name":"weather","type":"MCP_PROXY","flows":[{"id":"f1","name":"FGA Authorization","enabled":true,
		"selectors":[{"type":"MCP","methods":["tools/call"]}],"request":[{"name":"pep","enabled":true,"policy":"authz-pep",
		"configuration":{"denyStatus":403}}],"response":[],"tags":[]}],"flowExecution":{"mode":"DEFAULT","matchRequired":false},
		"analytics":{"enabled":true,"connectionEvents":[]}}`
	// defAdded is defStored with one more flow, as the server stores it.
	defAdded = `{"id":"p1","name":"weather","type":"MCP_PROXY","flows":[{"id":"f1","name":"FGA Authorization","enabled":true,
		"selectors":[{"type":"MCP","methods":["tools/call"]}],"request":[{"name":"pep","enabled":true,"policy":"authz-pep",
		"configuration":{"denyStatus":403}}],"response":[],"tags":[]},{"id":"f2","name":"rl","enabled":true,"selectors":[],
		"request":[{"name":"h","enabled":true,"policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}],
		"flowExecution":{"mode":"DEFAULT","matchRequired":false},"analytics":{"enabled":true,"connectionEvents":[]}}`
	flowsAdded = `{"flows":[{"name":"FGA Authorization","selectors":[{"type":"MCP","methods":["tools/call"]}],
		"request":[{"name":"pep","policy":"authz-pep","configuration":{"denyStatus":403}}]},
		{"name":"rl","request":[{"name":"h","policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}]}`
)

func defServer(state string, defs ...string) *mcpclitest.Server {
	return newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyWith("STUDIO", "", "none", nil)).
		On("GET", defP1, defs...).
		On("PUT", defP1, `{}`).
		On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", aimP+"/deployable/p1/general", general(state), general("NEED_REDEPLOY"), general("DEPLOYED"))
}

func TestGetSectionFlowsPrintsTheSetShape(t *testing.T) {
	s := defServer("DEPLOYED", defStored)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "get", "p1", "--section", "flows"); err != nil {
		t.Fatal(err)
	}

	out := e.Out.String()
	if !strings.Contains(out, `"FGA Authorization"`) || !strings.Contains(out, `"flowExecution"`) || strings.Contains(out, `"analytics"`) {
		t.Fatalf("get --section flows: %s", out)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "get", "p1", "--section", "plans")); code != 2 {
		t.Fatalf("unknown section: exit %d", code)
	}

	s = newServer().On("GET", aimP+"/mcp-proxies/p1", "!404")
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "get", "p1", "--section", "flows")); code != 5 {
		t.Fatalf("unknown proxy: exit %d", code)
	}
}

// Adding a flow with a policy step is dangerous (like a flows change in
// 'ai apply'): without a token nothing is sent; with it, PUT the
// definition back, read it back, and deploy because the proxy was
// DEPLOYED before.
func TestSetFlowsAddsAFlowAndDeploys(t *testing.T) {
	f := writeFile(t, "flows.json", flowsAdded)

	s := defServer("DEPLOYED", defStored)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("added step without a token: exit %d, mutating %v", code, s.Mutating())
	}

	plan := mcpclitest.Plan(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	if plan.Tier != "dangerous" || !strings.Contains(notesOf(plan), `"transform-headers" in rl/request is added, enabled or changed`) {
		t.Fatalf("plan %+v", plan)
	}

	token := mcpclitest.Token(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	s = defServer("DEPLOYED", defStored, defAdded)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/p1", "GET "+aimP+"/deployable/p1/general", "GET "+defP1,
		"PUT "+defP1, "GET "+defP1, "GET "+aimP+"/deployable/p1/general", "POST "+v2P+"/apis/p1/deployments",
		"GET "+aimP+"/deployable/p1/general")

	b := s.Body(t, "PUT", defP1)
	if b["name"] != "weather" || mcpclitest.Len(b["flows"]) != 2 || b["analytics"] == nil {
		t.Fatalf("PUT body %v", b)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "updated" || a["deploymentState"] != "DEPLOYED" || a["section"] != "flows" {
		t.Fatalf("action %v", a)
	}

	// The same file again: no PUT.
	s = defServer("DEPLOYED", defAdded)
	e = s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "unchanged" || len(s.Mutating()) != 0 {
		t.Fatalf("rerun: %v, mutating %v", a, s.Mutating())
	}
}

// A proxy with pending changes is not deployed after the write, and the
// plan says why.
func TestSetFlowsLeavesAPendingProxyUndeployed(t *testing.T) {
	f := writeFile(t, "flows.json", flowsAdded)

	plan := mcpclitest.Plan(t, defServer("NEED_REDEPLOY", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	if n := notesOf(plan); !strings.Contains(n, "not deployed afterwards") || len(plan.Items) != 1 || plan.Tier != "dangerous" {
		t.Fatalf("plan %+v", plan)
	}

	token := mcpclitest.Token(t, defServer("NEED_REDEPLOY", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	s := defServer("NEED_REDEPLOY", defStored, defAdded)

	if err := s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	for _, c := range s.Mutating() {
		if strings.Contains(c, "/deployments") {
			t.Fatalf("deployed a pending proxy: %v", s.Mutating())
		}
	}
}

// Removing the PEP is dangerous: exit 2 without a token, nothing written;
// with the token the PUT goes out.
func TestSetFlowsRemovingThePEPIsDangerous(t *testing.T) {
	f := writeFile(t, "flows.json", `[]`)

	s := defServer("DEPLOYED", defStored)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit %d, mutating %v", code, s.Mutating())
	}

	plan := mcpclitest.Plan(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	if plan.Tier != "dangerous" || !strings.Contains(notesOf(plan), `"authz-pep"`) {
		t.Fatalf("plan %+v", plan)
	}

	token := mcpclitest.Token(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	s = defServer("DEPLOYED", defStored, `{"id":"p1","flows":[],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`)

	if err := s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f, "--confirm", token, "--no-deploy"); err == nil {
		t.Fatal("--no-deploy changes the plan: the token must not match")
	}

	s = defServer("DEPLOYED", defStored, `{"id":"p1","flows":[],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`)
	if err := s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "PUT", defP1); mcpclitest.Len(b["flows"]) != 0 {
		t.Fatalf("PUT body %v", b)
	}
}

// A read-back without the flow is exit 6.
func TestSetFlowsReadBackMismatchIsExit6(t *testing.T) {
	f := writeFile(t, "flows.json", flowsAdded)

	token := mcpclitest.Token(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)

	s := defServer("DEPLOYED", defStored, defStored)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f, "--confirm", token)); code != 6 {
		t.Fatalf("exit %d", code)
	}
}

// A new flow with no policy step changes nothing that runs on a call: it
// stays a write.
func TestSetFlowsAddingAnEmptyFlowIsAWrite(t *testing.T) {
	f := writeFile(t, "flows.json", `{"flows":[{"name":"FGA Authorization","selectors":[{"type":"MCP","methods":["tools/call"]}],
		"request":[{"name":"pep","policy":"authz-pep","configuration":{"denyStatus":403}}]},{"name":"empty"}]}`)

	plan := mcpclitest.Plan(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", f)
	if plan.Tier != "write" || strings.Contains(notesOf(plan), "dangerous:") {
		t.Fatalf("plan %+v", plan)
	}
}

func TestSetAnalyticsAndRefusals(t *testing.T) {
	on := writeFile(t, "an.json", `{"enabled":true,"tracing":{"enabled":true}}`)
	stored := `{"id":"p1","analytics":{"enabled":true,"connectionEvents":[],"tracing":{"enabled":true}}}`

	s := defServer("DEPLOYED", defStored, stored)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "set", "p1", "--section", "analytics", "-f", on); err != nil {
		t.Fatal(err)
	}

	if b, _ := s.Body(t, "PUT", defP1)["analytics"].(map[string]any); b["tracing"] == nil {
		t.Fatalf("PUT analytics %v", b)
	}

	off := writeFile(t, "off.json", `{"enabled":false}`)
	if plan := mcpclitest.Plan(t, defServer("DEPLOYED", defStored), NewMCPProxyCmd, "set", "p1", "--section", "analytics", "-f", off); plan.Tier != "dangerous" {
		t.Fatalf("analytics off: %+v", plan)
	}

	// A masked value in the file is refused before any call.
	masked := writeFile(t, "m.json", `{"flows":[{"name":"x","request":[{"policy":"p","configuration":{"apiKey":"********"}}]}]}`)

	s = defServer("DEPLOYED", defStored)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", masked)); code != 2 || len(s.Calls()) != 0 {
		t.Fatalf("masked: exit %d, calls %v", code, s.Calls())
	}

	// An unknown proxy is exit 5 before the definition is read.
	s = newServer().On("GET", aimP+"/mcp-proxies/p1", "!404")
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "set", "p1", "--section", "flows", "-f", on)); code != 5 {
		t.Fatalf("unknown proxy: exit %d", code)
	}
}
