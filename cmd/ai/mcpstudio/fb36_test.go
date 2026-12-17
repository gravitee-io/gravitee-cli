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

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// authAPIStudio is a studio with an API tool endpoint at target and the
// endpoint of catalog server srv1 (tool t1) with an upstream auth type.
func authAPIStudio(target, authType string) string {
	b, _ := json.Marshal(map[string]any{"id": "st1", "name": "toolbelt", "mode": "STUDIO", "fgaEnabled": true, "contextPath": "/tb",
		"endpointGroups": []any{
			map[string]any{"type": "tools-http", "endpoints": []any{map[string]any{"type": "tools-http",
				"configuration": map[string]any{"target": target, "specification": map[string]any{"tools": []any{map[string]any{"id": "a1"}}}}}}},
			map[string]any{"endpoints": []any{map[string]any{"configuration": map[string]any{
				"specification": map[string]any{"tools": []any{map[string]any{"id": "t1", "name": "n-t1"}}, "prompts": []any{}, "resources": []any{}},
				"upstreamAuth":  map[string]any{"type": authType}}}}},
		}})

	return string(b)
}

func authGatewayServer(before, after, afterAuth string) *mcpclitest.Server {
	return upstreamAuthServer().
		On("GET", envSettings, `{"portal":{"entrypoint":"https://api.company.com"}}`).
		On("GET", aimP+"/mcp-proxies/st1", authAPIStudio(before, "none"), authAPIStudio(after, afterAuth)).
		On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
		On("GET", v2P+"/apis/st1", apiDef("https://api.company.com/orders")).
		On("PUT", v2P+"/apis/st1", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

// FB-36: set-upstream-auth keeps the API tool targets on the gateway URL
// they use now: the plan says so and adds the v2 rewrite; the run rewrites
// them back before the deploy and reads them back.
func TestSetUpstreamAuthKeepsTheAPIToolTargets(t *testing.T) {
	auth := writeFile(t, "auth.json", `{"type":"passthrough"}`)
	args := []string{"set-upstream-auth", "st1", "--server", "srv1", "-f", auth}

	mk := func() *mcpclitest.Server {
		return authGatewayServer("http://localhost:8082/orders", "http://localhost:8082/orders", "passthrough")
	}

	plan := mcpclitest.Plan(t, mk(), NewMCPStudioCmd, args...)
	if notes := strings.Join(plan.Notes, "\n"); !strings.Contains(notes, "API tool targets stay on http://localhost:8082: the specification PUT resets them") {
		t.Fatalf("notes = %s", notes)
	}

	if len(plan.Items) != 3 || plan.Items[1].Method != "PUT" || !strings.HasSuffix(plan.Items[1].Path, "/apis/st1") {
		t.Fatalf("items = %+v", plan.Items)
	}

	s, e, err := confirmed(t, mk, args...)
	if err != nil {
		t.Fatal(err)
	}

	def := s.Body(t, "PUT", v2P+"/apis/st1")
	if !strings.Contains(mustJSON(def), `"target":"http://localhost:8082/orders"`) {
		t.Fatalf("v2 PUT = %v", def)
	}

	if a := mcpclitest.Action(t, e); a["apiToolTargetsRewritten"] != float64(1) || a["status"] != "upstream-auth-updated" {
		t.Fatalf("action = %v", a)
	}

	// --gateway-url moves them elsewhere.
	other := mcpclitest.Plan(t, mk(), NewMCPStudioCmd, append(args, "--gateway-url", "http://localhost:9000")...)
	if notes := strings.Join(other.Notes, "\n"); !strings.Contains(notes, "stay on http://localhost:9000") {
		t.Fatalf("notes = %s", notes)
	}
}

// FB-36: a new credential is stored in the API definition, which gctl
// reads masked: the plan says the targets reset to the entrypoint (no v2
// rewrite), and --gateway-url is refused before any write (exit 8).
func TestSetUpstreamAuthSaysWhenTargetsReset(t *testing.T) {
	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"new-upstream-token-0123456789"}`)
	t.Cleanup(aicmd.ResetSecrets)

	args := []string{"set-upstream-auth", "st1", "--server", "srv1", "-f", auth}
	mk := func() *mcpclitest.Server {
		return authGatewayServer("http://localhost:8082/orders", "https://api.company.com/orders", "bearer")
	}

	plan := mcpclitest.Plan(t, mk(), NewMCPStudioCmd, args...)
	notes := strings.Join(plan.Notes, "\n")

	if !strings.Contains(notes, "API tool targets will reset to the environment entrypoint https://api.company.com (now on http://localhost:8082)") ||
		strings.Contains(notes, "pass --gateway-url to keep") {
		t.Fatalf("notes = %s", notes)
	}

	for _, it := range plan.Items {
		if strings.HasSuffix(it.Path, "/apis/st1") {
			t.Fatalf("a v2 rewrite was planned: %+v", plan.Items)
		}
	}

	s := mk()
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, append(args, "--gateway-url", "http://localhost:8082", "--dry-run")...)); code != 8 ||
		len(s.Mutating()) != 0 {
		t.Fatalf("--gateway-url with a secret: exit %d, mutating %v", code, s.Mutating())
	}

	// Targets on no common gateway: the plan says they reset.
	mixed := upstreamAuthServer().
		On("GET", envSettings, `{"portal":{"entrypoint":"https://api.company.com"}}`).
		On("GET", aimP+"/mcp-proxies/st1", mixedStudio()).
		On("GET", aimP+"/deployable/st1/general", deployed)

	p2 := mcpclitest.Plan(t, mixed, NewMCPStudioCmd, args...)
	if n := strings.Join(p2.Notes, "\n"); !strings.Contains(n, "gctl cannot tell their gateway URL): pass --gateway-url") {
		t.Fatalf("mixed notes = %s", n)
	}
}

func mixedStudio() string {
	var m map[string]any
	_ = json.Unmarshal([]byte(authAPIStudio("http://a.example.com/x", "none")), &m)

	groups, _ := m["endpointGroups"].([]any)
	g, _ := groups[0].(map[string]any)
	eps, _ := g["endpoints"].([]any)
	g["endpoints"] = append(eps, map[string]any{"type": "tools-http", "configuration": map[string]any{"target": "http://b.example.com/y"}})

	return mustJSON(m)
}

func TestKeptGateway(t *testing.T) {
	ep := "https://api.company.com"

	for _, tc := range []struct {
		targets []string
		ep      string
		want    string
	}{
		{[]string{"http://localhost:8082/orders", "http://localhost:8082/pets"}, ep, "http://localhost:8082"},
		{[]string{"https://api.company.com/orders"}, ep, ""},
		{nil, ep, ""},
		{[]string{"http://a:1/x", "http://b:2/y"}, ep, ""},
		{[]string{"http://gw:8082/gw/orders"}, "https://api.company.com/gw/", "http://gw:8082/gw"},
		{[]string{"http://gw:8082/orders"}, "https://api.company.com/gw", ""},
		{[]string{"http://gw:8082/x"}, "%zz", ""},
	} {
		if got := keptGateway(tc.targets, tc.ep); got != tc.want {
			t.Fatalf("keptGateway(%v, %s) = %q, want %q", tc.targets, tc.ep, got, tc.want)
		}
	}
}
