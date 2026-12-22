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

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// stored is a definition whose flows are the given ones, as the server
// stores them.
func storedFlows(flows ...any) string {
	b, _ := json.Marshal(map[string]any{"id": "p1", "name": "weather", "flows": flows,
		"flowExecution": map[string]any{"mode": "DEFAULT", "matchRequired": false}})

	return string(b)
}

var otherFlow = map[string]any{"name": "headers", "enabled": true, "selectors": []any{},
	"request": []any{map[string]any{"name": "h", "enabled": true, "policy": "transform-headers"}}}

func proxyFgaServer(defs ...string) *mcpclitest.Server {
	return fgaServer("PROXY", false).
		On("GET", defP1, defs...).
		On("PUT", defP1, `{}`)
}

// enable puts the FGA flows first in the API flows (the other flows kept),
// redeploys, and reports via:flows; disable removes them.
func TestFgaEnableOnAProxyWritesTheFGAFlows(t *testing.T) {
	enabled := storedFlows(append(fgaFlows(), otherFlow)...)

	token := mcpclitest.Token(t, proxyFgaServer(storedFlows(otherFlow)), NewMCPProxyCmd, "fga", "enable", "p1")
	// Read twice before the write (the current flows, then the section).
	s := proxyFgaServer(storedFlows(otherFlow), storedFlows(otherFlow), enabled)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	flows, _ := s.Body(t, "PUT", defP1)["flows"].([]any)
	if len(flows) != 3 || !isFGAFlow(flows[0]) || !isFGAFlow(flows[1]) || isFGAFlow(flows[2]) {
		t.Fatalf("PUT flows %v", flows)
	}

	if !strings.Contains(strings.Join(s.Mutating(), "\n"), "POST "+v2P+"/apis/p1/deployments") {
		t.Fatalf("no redeploy: %v", s.Mutating())
	}

	a := mcpclitest.Action(t, e)
	if a["status"] != "fga-enabled" || a["fgaEnabled"] != true || a["governed"] != true || a["via"] != "flows" {
		t.Fatalf("action %v", a)
	}

	// Already on: nothing to write.
	s = proxyFgaServer(enabled)
	e = s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1"); err != nil {
		t.Fatal(err)
	}

	if a = mcpclitest.Action(t, e); a["status"] != "unchanged" || len(s.Mutating()) != 0 {
		t.Fatalf("rerun %v %v", a, s.Mutating())
	}
}

// disable removes the FGA flows and keeps the rest; the plan names the PEP.
func TestFgaDisableOnAProxyRemovesTheFGAFlows(t *testing.T) {
	enabled := storedFlows(append(fgaFlows(), otherFlow)...)

	plan := mcpclitest.Plan(t, proxyFgaServer(enabled), NewMCPProxyCmd, "fga", "disable", "p1")
	if n := notesOf(plan); plan.Tier != "dangerous" || !strings.Contains(n, `"authz-pep"`) || strings.Contains(n, "AIM keeps it only") {
		t.Fatalf("disable plan %+v", plan)
	}

	token := mcpclitest.Token(t, proxyFgaServer(enabled), NewMCPProxyCmd, "fga", "disable", "p1", "--no-deploy")
	s := proxyFgaServer(enabled, enabled, storedFlows(otherFlow))
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "disable", "p1", "--no-deploy", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	if flows, _ := s.Body(t, "PUT", defP1)["flows"].([]any); len(flows) != 1 || isFGAFlow(flows[0]) {
		t.Fatalf("disable PUT flows %v", flows)
	}

	if a := mcpclitest.Action(t, e); a["fgaEnabled"] != false || a["governed"] != false || !strings.Contains(e.Err.String(), "not redeployed") {
		t.Fatalf("disable %v %q", a, e.Err.String())
	}
}

// The enable plan of a proxy with only an API key plan warns, in proxy
// words, that every call is denied.
func TestFgaEnableOnAProxyWarnsAboutUserlessPlans(t *testing.T) {
	s := proxyFgaServer(storedFlows()).On("GET", v2P+"/apis/p1/plans", plansJSON("API_KEY"))
	plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "fga", "enable", "p1")

	if n := notesOf(plan); !strings.Contains(n, "no plan of this proxy identifies a user") || !strings.Contains(n, "PROXY mode") {
		t.Fatalf("plan %+v", plan)
	}
}

func TestFGAFlowRecognition(t *testing.T) {
	renamed := map[string]any{"name": "mine", "request": []any{map[string]any{"policy": "authz-pep"}}}
	wrongPolicy := map[string]any{"name": fgaPEPFlow, "request": []any{map[string]any{"policy": "transform-headers"}}}
	off := map[string]any{"name": fgaPEPFlow, "request": []any{map[string]any{"policy": "authz-pep", "enabled": false}}}

	if isFGAFlow(renamed) || isFGAFlow(wrongPolicy) || !isFGAFlow(off) || proxyFGAOn([]any{off}) || proxyFGAOn("x") {
		t.Fatal("FGA flow recognition")
	}

	if got := withFGA([]any{off, renamed}, true); len(got) != 3 {
		t.Fatalf("enable over a disabled PEP: %v", got)
	}
}
