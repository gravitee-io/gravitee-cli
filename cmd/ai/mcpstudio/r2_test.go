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

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r2s1, R2-C10 (spike WP3-R2-1): a studio's API tools call the
// environment entrypoint; --gateway-url rewrites their target through the
// management v2 API and redeploys.

const envSettings = "/management/organizations/DEFAULT/environments/DEFAULT/settings"

// apiStudio is a studio whose one endpoint serves API tools at target.
func apiStudio(target string, tools ...string) string {
	ts := []any{}
	for _, t := range tools {
		ts = append(ts, map[string]any{"id": t})
	}

	b, _ := json.Marshal(map[string]any{"id": "st1", "name": "orders", "mode": "STUDIO", "fgaEnabled": true, "contextPath": "/o",
		"endpointGroups": []any{map[string]any{"type": "tools-http", "endpoints": []any{map[string]any{"type": "tools-http",
			"configuration": map[string]any{"target": target, "specification": map[string]any{"tools": ts}}}}}}})

	return string(b)
}

// apiDef is the management v2 definition of that studio; the round trip
// must send the rest of it back as read.
func apiDef(target string) string {
	return `{"id":"st1","name":"orders","flows":[{"name":"keep"}],"endpointGroups":[{"type":"tools-http","endpoints":[{"type":"tools-http",` +
		`"configuration":{"target":"` + target + `","specification":{"tools":[{"id":"t1"}]}}}]}]}`
}

// securedDef adds a catalog server endpoint with a stored upstream bearer,
// which gctl reads masked.
func securedDef(target string) string {
	return `{"id":"st1","name":"orders","endpointGroups":[{"type":"tools-http","endpoints":[{"type":"tools-http","configuration":{"target":"` +
		target + `"}}]},{"type":"tools-mcp","endpoints":[{"type":"tools-mcp","configuration":{"target":"https://mcp.example.com/mcp",` +
		`"upstreamAuth":{"type":"bearer","token":"CANARY-UPSTREAM-r2"}}}]}]}`
}

func gatewayCreateServer(entrypoint, after string) *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/catalog/items/[^/]+", `{"kind":"mcp-tool","sourceKind":"apim.api"}`).
		On("GET", envSettings, `{"portal":{"entrypoint":"`+entrypoint+`"}}`).
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-studios", `{"id":"st1"}`).
		On("GET", aimP+"/mcp-proxies/st1", apiStudio("https://api.company.com/orders", "t1"), apiStudio(after+"/orders", "t1")).
		On("GET", v2P+"/apis/st1", apiDef("https://api.company.com/orders")).
		On("PUT", v2P+"/apis/st1", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

var gwArgs = []string{"create", "--name", "orders", "--context-path", "/o", "--tool", "t1", "--fga"}

// confirmed runs a dangerous write: the dry run of one server gives the
// token, a fresh server of the same kind runs it (the fakes answer in turn).
func confirmed(t *testing.T, mk func() *mcpclitest.Server, args ...string) (*mcpclitest.Server, *mcpclitest.Env, error) {
	t.Helper()

	token := mcpclitest.Token(t, mk(), NewMCPStudioCmd, args...)
	s := mk()
	e := s.Factory("json")

	return s, e, e.Run(NewMCPStudioCmd, append(args, "--confirm", token)...)
}

func TestCreateWithGatewayURLRewritesTheAPIToolTargets(t *testing.T) {
	s, e, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayCreateServer("https://api.company.com/", "http://localhost:8082")
	},
		append(gwArgs, "--gateway-url", "http://localhost:8082/")...)
	if err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/catalog/items/t1", "GET "+envSettings, "POST "+aimP+"/mcp-proxies/_verify/paths",
		"POST "+aimP+"/mcp-studios", "GET "+aimP+"/mcp-proxies/st1",
		"GET "+v2P+"/apis/st1", "PUT "+v2P+"/apis/st1", "POST "+v2P+"/apis/st1/deployments",
		"GET "+aimP+"/deployable/st1/general", "GET "+aimP+"/mcp-proxies/st1")

	body := s.Body(t, "PUT", v2P+"/apis/st1")
	if b, _ := json.Marshal(body); !strings.Contains(string(b), `"target":"http://localhost:8082/orders"`) ||
		!strings.Contains(string(b), `"keep"`) || strings.Contains(string(b), "********") {
		t.Fatalf("v2 PUT body = %s", b)
	}

	a := mcpclitest.Action(t, e)
	if a["gatewayUrl"] != "http://localhost:8082" || a["apiToolTargetsRewritten"] != float64(1) || a["deploymentState"] != "DEPLOYED" ||
		mcpclitest.Len(a["apiToolTargets"]) != 1 {
		t.Fatalf("action = %v", a)
	}

	plan := mcpclitest.Plan(t, gatewayCreateServer("https://api.company.com", "http://localhost:8082"), NewMCPStudioCmd,
		append(gwArgs, "--gateway-url", "http://localhost:8082")...)
	if len(plan.Items) != 3 || plan.Items[1].Method != "PUT" || !strings.Contains(strings.Join(plan.Notes, "\n"), "-> http://localhost:8082") {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestGatewayURLRefusalsAndReadBack(t *testing.T) {
	gw := append(append([]string{}, gwArgs...), "--gateway-url", "http://localhost:8082")

	// The target still points elsewhere after the redeploy: exit 6.
	_, _, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayCreateServer("https://api.company.com", "https://api.company.com")
	}, gw...)
	if code := mcpclitest.Code(err); code != 6 {
		t.Fatalf("read-back mismatch exit = %d", code)
	}

	// A target that does not start with the entrypoint is not rewritten.
	s, _, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayCreateServer("https://gw.example.com", "http://localhost:8082")
	}, gw...)
	if code := mcpclitest.Code(err); code != 6 {
		t.Fatalf("foreign target exit = %d", code)
	}

	for _, c := range s.Mutating() {
		if strings.HasPrefix(c, "PUT") {
			t.Fatalf("a foreign target was rewritten: %v", s.Mutating())
		}
	}

	// A definition with a stored upstream credential reads masked: exit 8,
	// no PUT (the studio exists: AIM created it).
	s, e, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayCreateServer("https://api.company.com", "http://localhost:8082").On("GET", v2P+"/apis/st1", securedDef("https://api.company.com/orders"))
	}, gw...)
	if code := mcpclitest.Code(err); code != 8 {
		t.Fatalf("masked definition exit = %d", code)
	}

	for _, c := range s.Mutating() {
		if strings.HasPrefix(c, "PUT "+v2P) {
			t.Fatalf("a masked definition was sent back: %v", s.Mutating())
		}
	}

	if strings.Contains(e.Out.String()+e.Err.String(), "CANARY-UPSTREAM-r2") {
		t.Fatal("the upstream secret was printed")
	}

	// The same for compose, before any write; and create with an upstream
	// credential is refused before any write.
	c := gatewayComposeServer("https://api.company.com/orders", "http://localhost:8082/orders").On("GET", v2P+"/apis/st1", securedDef("https://api.company.com/orders"))
	if code := mcpclitest.Code(c.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--gateway-url", "http://localhost:8082")); code != 8 || len(c.Mutating()) != 0 {
		t.Fatalf("compose masked: exit %d, mutating %v", code, c.Mutating())
	}

	auth := writeFile(t, "auth.json", `{"type":"bearer","token":"CANARY-UPSTREAM-r2"}`)
	cr := gatewayCreateServer("https://api.company.com", "http://localhost:8082").
		On("GET", aimP+"/catalog/mcp-servers/srv1", `{"id":"srv1"}`).
		On("GET", aimP+"/catalog/mcp-servers/srv1/tools", `{"data":[{"id":"t1"}],"pagination":{"totalCount":1}}`)

	if code := mcpclitest.Code(cr.Factory("json").Run(NewMCPStudioCmd, append(gwArgs, "--gateway-url", "http://localhost:8082",
		"--upstream-auth-file", auth, "--upstream-auth-server", "srv1")...)); code != 8 || len(cr.Mutating()) != 0 {
		t.Fatalf("create with credential: exit %d, mutating %v", code, cr.Mutating())
	}

	// Bad URL, or no API tool: exit 2 before any write.
	for name, srv := range map[string]*mcpclitest.Server{
		"bad url":     gatewayCreateServer("https://api.company.com", ""),
		"no api tool": createServer(),
	} {
		url := "http://localhost:8082"
		if name == "bad url" {
			url = "localhost:8082"
		}

		if code := mcpclitest.Code(srv.Factory("json").Run(NewMCPStudioCmd, append(gwArgs, "--gateway-url", url)...)); code != 2 || len(srv.Mutating()) != 0 {
			t.Fatalf("%s: exit %d, mutating %v", name, code, srv.Mutating())
		}
	}
}

func TestPlaceholderEntrypointIsWarned(t *testing.T) {
	// API tools on the placeholder entrypoint: a dangerous create
	// (review SEC-WP3R2-04), with the third-party warning.
	if plan := mcpclitest.Plan(t, gatewayCreateServer("https://api.company.com", "https://api.company.com"), NewMCPStudioCmd, gwArgs...); plan.Tier != "dangerous" ||
		!strings.Contains(strings.Join(plan.Notes, "\n"), "a third-party domain") {
		t.Fatalf("placeholder create plan: tier %s notes %v", plan.Tier, plan.Notes)
	}

	s, e, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayCreateServer("https://api.company.com", "https://api.company.com")
	}, gwArgs...)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(e.Err.String(), "placeholder api.company.com") {
		t.Fatalf("stderr = %q", e.Err.String())
	}

	for _, c := range s.Calls() {
		if strings.Contains(c, v2P+"/apis/st1") && !strings.Contains(c, "/apis/st1/") {
			t.Fatalf("no --gateway-url but the API was rewritten: %v", s.Calls())
		}
	}

	if a := mcpclitest.Action(t, e); mcpclitest.Len(a["apiToolTargets"]) != 1 {
		t.Fatalf("action = %v", a)
	}

	// A real entrypoint: no warning.
	ok := gatewayCreateServer("https://gw.example.com", "https://gw.example.com")
	e = ok.Factory("json")

	if err := e.Run(NewMCPStudioCmd, gwArgs...); err != nil || strings.Contains(e.Err.String(), "placeholder") {
		t.Fatalf("err %v, stderr %q", err, e.Err.String())
	}

	if a := mcpclitest.Action(t, e); a["status"] != "created" {
		t.Fatalf("a create on a real entrypoint ran as write: %v", a)
	}
}

func gatewayComposeServer(before, after string) *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/catalog/items/[^/]+", `{"kind":"mcp-tool","sourceKind":"apim.api"}`).
		On("GET", envSettings, `{"portal":{"entrypoint":"https://api.company.com"}}`).
		On("GET", aimP+"/mcp-proxies/st1", apiStudio(before, "t1"), apiStudio(after, "t1")).
		On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
		On("GET", v2P+"/apis/st1", apiDef("https://api.company.com/orders")).
		On("PUT", v2P+"/apis/st1", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

// compose --gateway-url alone keeps the set and puts the gateway back; a
// studio already on it is unchanged; a compose without it says the target
// is lost.
func TestComposeGatewayURL(t *testing.T) {
	s, e, err := confirmed(t, func() *mcpclitest.Server {
		return gatewayComposeServer("https://api.company.com/orders", "http://localhost:8082/orders")
	}, "compose", "st1", "--gateway-url", "http://localhost:8082")
	if err != nil {
		t.Fatal(err)
	}

	if spec, _ := s.Body(t, "PUT", aimP+"/mcp-studios/st1/specification")["specification"].(map[string]any); mcpclitest.Len(spec["tools"]) != 1 {
		t.Fatalf("specification = %v", spec)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "composed" || a["apiToolTargetsRewritten"] != float64(1) {
		t.Fatalf("action = %v", a)
	}

	same := gatewayComposeServer("http://localhost:8082/orders", "http://localhost:8082/orders")
	e = same.Factory("json")

	if err := e.Run(NewMCPStudioCmd, "compose", "st1", "--gateway-url", "http://localhost:8082"); err != nil ||
		len(same.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("err %v, mutating %v", err, same.Mutating())
	}

	lost := gatewayComposeServer("http://localhost:8082/orders", "https://api.company.com/orders")
	plan := mcpclitest.Plan(t, lost, NewMCPStudioCmd, "compose", "st1", "--add", "t2")

	if notes := strings.Join(plan.Notes, "\n"); !strings.Contains(notes, "pass --gateway-url to keep") {
		t.Fatalf("notes = %s", notes)
	}

	if code := mcpclitest.Code(newFake().Factory("json").Run(NewMCPStudioCmd, "compose", "st1")); code != 2 {
		t.Fatalf("no flag exit = %d", code)
	}
}
