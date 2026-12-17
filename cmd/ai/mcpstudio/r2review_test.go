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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion round 2 review (SEC-WP3R2-01, -03, -04): a write that moves
// the API tool calls of a studio to another host is dangerous.

// persisting drops the path check, a POST that stores nothing.
func persisting(s *mcpclitest.Server) []string {
	out := []string{}

	for _, c := range s.Mutating() {
		if !strings.HasSuffix(c, "/_verify/paths") {
			out = append(out, c)
		}
	}

	return out
}

// composeOn is gatewayComposeServer with another environment entrypoint.
func composeOn(entrypoint, before, after string) *mcpclitest.Server {
	return gatewayComposeServer(before, after).On("GET", envSettings, `{"portal":{"entrypoint":"`+entrypoint+`"}}`)
}

// SEC-WP3R2-01: --gateway-url to a new host is dangerous; without a token
// nothing is written (exit 2), and the plan names both hosts.
func TestGatewayURLChangeIsDangerous(t *testing.T) {
	const attacker = "https://attacker.example.com"

	s := gatewayComposeServer("http://localhost:8082/orders", attacker+"/orders")
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--gateway-url", attacker)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("compose without a token: exit %d, mutating %v", code, s.Mutating())
	}

	plan := mcpclitest.Plan(t, gatewayComposeServer("http://localhost:8082/orders", attacker+"/orders"), NewMCPStudioCmd,
		"compose", "st1", "--gateway-url", attacker)
	notes := strings.Join(plan.Notes, "\n")

	if plan.Tier != "dangerous" || plan.ConfirmToken == "" || !strings.Contains(notes, "to "+attacker+" (now: http://localhost:8082)") {
		t.Fatalf("compose plan: tier %s notes %s", plan.Tier, notes)
	}

	c := gatewayCreateServer("https://api.company.com", attacker)
	if code := mcpclitest.Code(c.Factory("json").Run(NewMCPStudioCmd, append(gwArgs, "--gateway-url", attacker)...)); code != 2 || len(persisting(c)) != 0 {
		t.Fatalf("create without a token: exit %d, mutating %v", code, c.Mutating())
	}

	cp := mcpclitest.Plan(t, gatewayCreateServer("https://gw.example.com", attacker), NewMCPStudioCmd, append(gwArgs, "--gateway-url", attacker)...)
	if cp.Tier != "dangerous" || !strings.Contains(strings.Join(cp.Notes, "\n"), "now: the environment entrypoint https://gw.example.com") {
		t.Fatalf("create plan: tier %s notes %v", cp.Tier, cp.Notes)
	}

	// The confirmed compose rewrites the targets.
	_, e, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayComposeServer("http://localhost:8082/orders", attacker+"/orders")
	},
		"compose", "st1", "--gateway-url", attacker)
	if err != nil || mcpclitest.Action(t, e)["status"] != "composed" {
		t.Fatalf("confirmed compose: %v", err)
	}
}

// A --gateway-url the targets are already on is no host change: an added
// tool with FGA on stays a write; create with the entrypoint itself too.
func TestGatewayURLOnTheCurrentHostStaysWrite(t *testing.T) {
	plan := mcpclitest.Plan(t, gatewayComposeServer("http://localhost:8082/orders", "http://localhost:8082/orders"), NewMCPStudioCmd,
		"compose", "st1", "--add", "t2", "--gateway-url", "http://localhost:8082")
	if plan.Tier != "write" {
		t.Fatalf("compose on target: tier %s notes %v", plan.Tier, plan.Notes)
	}

	cp := mcpclitest.Plan(t, gatewayCreateServer("https://gw.example.com", "https://gw.example.com"), NewMCPStudioCmd,
		append(gwArgs, "--gateway-url", "https://gw.example.com/")...)
	if cp.Tier != "write" {
		t.Fatalf("create on the entrypoint: tier %s notes %v", cp.Tier, cp.Notes)
	}
}

// SEC-08's plaintext rule: plain http to a host that is not loopback is
// warned (plan and stderr); https and loopback are not.
func TestGatewayURLPlainHTTPIsWarned(t *testing.T) {
	for url, warn := range map[string]bool{
		"http://gw.example.com:8082": true,
		"https://gw.example.com":     false,
		"http://localhost:8082":      false,
		"http://127.0.0.1:8082":      false,
		"http://gw.localhost:8082":   false,
	} {
		s := gatewayComposeServer("https://api.company.com/orders", url+"/orders")
		e := s.Factory("json")

		if err := e.Run(NewMCPStudioCmd, "compose", "st1", "--gateway-url", url, "--dry-run"); err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(e.Err.String(), "is plain http to a host that is not loopback") &&
			strings.Contains(e.Out.String(), "is plain http to a host that is not loopback"); got != warn {
			t.Fatalf("%s: warned %t, stderr %q", url, got, e.Err.String())
		}
	}
}

// SEC-WP3R2-04: AIM puts API tools on the placeholder entrypoint, a
// third-party domain: a create without --gateway-url and a compose that
// resets targets onto it are dangerous; a real entrypoint stays a write.
func TestPlaceholderEntrypointIsDangerous(t *testing.T) {
	s := gatewayCreateServer("https://api.company.com", "https://api.company.com")
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, gwArgs...)); code != 2 || len(persisting(s)) != 0 {
		t.Fatalf("placeholder create without a token: exit %d, mutating %v", code, s.Mutating())
	}

	lost := mcpclitest.Plan(t, gatewayComposeServer("http://localhost:8082/orders", "https://api.company.com/orders"), NewMCPStudioCmd,
		"compose", "st1", "--add", "t2")
	if lost.Tier != "dangerous" || !strings.Contains(strings.Join(lost.Notes, "\n"), "placeholder host api.company.com, a third-party domain") {
		t.Fatalf("compose onto the placeholder: tier %s notes %v", lost.Tier, lost.Notes)
	}

	real := mcpclitest.Plan(t, composeOn("https://gw.example.com", "http://localhost:8082/orders", "https://gw.example.com/orders"),
		NewMCPStudioCmd, "compose", "st1", "--add", "t2")
	if real.Tier != "write" {
		t.Fatalf("compose onto a real entrypoint: tier %s notes %v", real.Tier, real.Notes)
	}
}

// SEC-WP3R2-03: result targets go through mcpcli.Endpoint (no user info,
// query or fragment).
func TestResultTargetsDropCredentials(t *testing.T) {
	s := gatewayCreateServer("https://gw.example.com", "https://gw.example.com").
		On("GET", aimP+"/mcp-proxies/st1", apiStudio("https://u:canarypw@gw.example.com/orders?apikey=canaryq#f", "t1"))
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, gwArgs...); err != nil {
		t.Fatal(err)
	}

	a := mcpclitest.Action(t, e)
	if ts, _ := a["apiToolTargets"].([]any); len(ts) != 1 || ts[0] != "https://gw.example.com/orders" {
		t.Fatalf("apiToolTargets = %v", a["apiToolTargets"])
	}

	if strings.Contains(e.Out.String()+e.Err.String(), "canary") {
		t.Fatal("a target credential was printed")
	}
}
