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
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r2s5 (spike WP3-R2S5-1): the endpoint of a studio that serves a
// workflow tool carries the tool's sourceAuth credentials in stepAuth;
// set-upstream-auth on another server must leave them, and the read-back
// sees a write that drops one.

// withWorkflow is a studio whose first endpoint serves t1 (catalog server
// srv1) with auth1 and whose second serves the workflow tool wt1 with steps.
func withWorkflow(auth1 map[string]any, steps ...map[string]any) string {
	cfg1 := map[string]any{"specification": map[string]any{"tools": []any{map[string]any{"id": "t1"}}}}
	if auth1 != nil {
		cfg1["upstreamAuth"] = auth1
	}

	stepAuth := []any{}
	for _, s := range steps {
		stepAuth = append(stepAuth, s)
	}

	cfg2 := map[string]any{"specification": map[string]any{"tools": []any{map[string]any{"id": "wt1"}}},
		"arazzoDocument": "arazzo: 1.1.0", "sources": []any{map[string]any{"sourceRef": "src"}}, "stepAuth": stepAuth}

	b, _ := json.Marshal(map[string]any{"id": "st1", "name": "toolbelt", "mode": "STUDIO",
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": cfg1},
			map[string]any{"configuration": cfg2}}}}})

	return string(b)
}

var (
	stepBearer = map[string]any{"type": "bearer", "token": "********", "baseUrl": "https://api.example.com"}
	stepNone   = map[string]any{"type": "none", "baseUrl": "https://api.example.com"}
)

func TestSetUpstreamAuthKeepsAWorkflowEndpointsStepAuth(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	file := writeFile(t, "a.json", apiKeyFile)
	before := withWorkflow(nil, stepBearer)

	plan := mcpclitest.Plan(t, twoServerFake(before), NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)
	if !strings.Contains(strings.Join(plan.Notes, "\n"), "1 other server endpoint(s) keep their upstream auth") {
		t.Fatalf("plan: %v", plan.Notes)
	}

	token := mcpclitest.Token(t, twoServerFake(before), NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)

	e := twoServerFake(before, withWorkflow(apiKey1, stepBearer)).Factory("json")
	if err := e.Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file, "--confirm", token); err != nil {
		t.Fatalf("stepAuth kept: %v", err)
	}

	for name, after := range map[string]string{
		"credential dropped": withWorkflow(apiKey1, stepNone),
		"secret dropped":     withWorkflow(apiKey1, map[string]any{"type": "bearer"}),
		"step removed":       withWorkflow(apiKey1),
	} {
		t.Run(name, func(t *testing.T) {
			err := twoServerFake(before, after).Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file, "--confirm", token)
			if code := mcpclitest.Code(err); code != 6 || !strings.Contains(clierr.Classify(err).Message, "workflow steps: bearer+secret") {
				t.Fatalf("exit %d (want 6): %v", code, err)
			}
		})
	}
}

func TestEndpointAuthType(t *testing.T) {
	for want, cfg := range map[string]map[string]any{
		"none":                    {},
		"bearer":                  {"upstreamAuth": map[string]any{"type": "bearer", "token": "x"}},
		"none (workflow steps: )": {"stepAuth": []any{}},
		"none (workflow steps: bearer+secret, none)":      {"stepAuth": []any{stepBearer, stepNone}},
		"none (workflow steps: api-key+secret)":           {"stepAuth": []any{map[string]any{"type": "api-key", "apiKey": "k"}}},
		"none (workflow steps: basic+secret)":             {"stepAuth": []any{map[string]any{"type": "basic", "username": "u", "password": "p"}}},
		"none (workflow steps: basic)":                    {"stepAuth": []any{map[string]any{"type": "basic", "username": "u"}}},
		"passthrough (workflow steps: bearer+secret)":     {"upstreamAuth": map[string]any{"type": "passthrough"}, "stepAuth": []any{stepBearer}},
		"none (workflow steps: elicitation-oauth+secret)": {"stepAuth": []any{map[string]any{"type": "elicitation-oauth", "clientSecret": "s"}}},
	} {
		if got := endpointAuthType(cfg); got != want {
			t.Errorf("%v: %q, want %q", cfg, got, want)
		}
	}
}

// A workflow tool's catalog source is not an MCP server: the refusal says
// where its credential lives.
func TestSetUpstreamAuthOnAWorkflowSourceNamesSourceAuth(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	s := twoServerFake(withWorkflow(nil, stepBearer)).On("GET", aimP+"/catalog/mcp-servers/wfsrc", "!404")
	err := s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "wfsrc", "-f", writeFile(t, "a.json", apiKeyFile), "--dry-run")

	if code := mcpclitest.Code(err); code != 2 || len(s.Mutating()) != 0 || !strings.Contains(clierr.Classify(err).Hint, "workflow-tool update") {
		t.Fatalf("exit %d, hint %q", code, clierr.Classify(err).Hint)
	}
}
