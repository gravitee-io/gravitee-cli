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

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// The flows FGA uses on an MCP studio (as AIM writes them, 4.14): the authz
// PEP on tools/call and the authz list filter on tools/list. On a PROXY-mode
// proxy AIM has no FGA switch, so gctl writes the same flows.
const (
	fgaPEPFlow    = "FGA Authorization"
	fgaFilterFlow = "FGA Tools List Filter"
)

// fgaFlowsJSON are those two flows. The subject is the user the plan
// authenticates (a JWT or OAuth2 plan), the resource the MCP tool called.
const fgaFlowsJSON = `[
{"name":"` + fgaPEPFlow + `","enabled":true,"selectors":[{"type":"MCP","methods":["tools/call"]}],
 "request":[{"name":"Fine-Grained Authorization","enabled":true,"policy":"authz-pep","configuration":{
  "subjectType":"User","resourceType":"MCPTool","actionExpr":"{#context.attributes['mcp_tool_name']}",
  "evalTimeoutMs":250,"denyStatus":403,"subjectExpr":"{#context.attributes['user']}",
  "resourceExpr":"{#context.attributes['mcp_tool_name']}","logDecisions":true,"tracingEnabled":false,
  "tracingRecordIds":false,"noSnapshotPolicy":"DENY","noSnapshotMaxWaitMs":1500,"noSnapshotRetryDelayMs":200}}],
 "response":[]},
{"name":"` + fgaFilterFlow + `","enabled":true,"selectors":[{"type":"MCP","methods":["tools/list"]}],"request":[],
 "response":[{"name":"Tools List Filter","enabled":true,"policy":"authz-list-filter","configuration":{
  "subjectType":"User","resourceType":"MCPTool","actionExpr":"{#context.attributes['mcp_tool_name']}",
  "evalTimeoutMs":250,"preset":"MCP_TOOLS","subjectExpr":"{#context.attributes['user']}",
  "resourceExpr":"{#context.attributes['mcp_tool_name']}","logDecisions":true,"entryAttribute":"authz.entry",
  "tracingEnabled":false,"tracingRecordIds":false,"noSnapshotPolicy":"DENY","noSnapshotMaxWaitMs":1500,
  "noSnapshotRetryDelayMs":200}}]}
]`

// fgaPolicies are the policies of the FGA flows.
var fgaPolicies = map[string]string{fgaPEPFlow: "authz-pep", fgaFilterFlow: "authz-list-filter"}

func fgaFlows() []any {
	v, _ := kit.Decode([]byte(fgaFlowsJSON))
	l, _ := v.([]any)

	return l
}

// isFGAFlow reports one of the FGA flows: its name and a step of its policy.
func isFGAFlow(flow any) bool {
	m, _ := flow.(map[string]any)

	policy, ok := fgaPolicies[kit.Str(m, "name")]
	if !ok {
		return false
	}

	for _, s := range kit.Steps([]any{m}) {
		if s.Policy == policy {
			return true
		}
	}

	return false
}

// proxyFGAOn reports whether the flows hold an enabled authz PEP flow.
func proxyFGAOn(flows any) bool {
	l, _ := flows.([]any)
	for _, fl := range l {
		if m, _ := fl.(map[string]any); isFGAFlow(m) && kit.Str(m, "name") == fgaPEPFlow {
			for _, s := range kit.Steps([]any{m}) {
				if s.Policy == "authz-pep" && s.Enabled {
					return true
				}
			}
		}
	}

	return false
}

// withFGA returns the flows with the FGA flows first (enable: added when
// absent, so the PEP runs before the other request steps) or without them
// (disable).
func withFGA(flows any, enable bool) []any {
	l, _ := flows.([]any)
	rest := make([]any, 0, len(l))

	for _, fl := range l {
		if !isFGAFlow(fl) {
			rest = append(rest, fl)
		}
	}

	if !enable {
		return rest
	}

	if proxyFGAOn(l) {
		return l
	}

	return append(fgaFlows(), rest...)
}

// proxyFGANote is the plan note of FGA on a PROXY-mode proxy.
const proxyFGANote = "PROXY mode: AIM has no FGA switch for a proxy, so gctl writes the flows FGA uses on a studio " +
	"(the authz PEP on tools/call, the authz list filter on tools/list) in the API flows through management v2"

// runProxyFga turns FGA on or off on a PROXY-mode proxy through its flows:
// always dangerous (enable puts a default-deny decision on every tool call,
// disable removes it), redeployed unless --no-deploy.
func runProxyFga(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, id string, proxy map[string]any,
	enable, noDeploy bool, label, status string) error {
	cur, err := kit.APIDefRead(f, id, "flows")
	if err != nil {
		return err
	}

	m, _ := cur.(map[string]any)
	body := map[string]any{"flows": withFGA(m["flows"], enable), "flowExecution": m["flowExecution"]}

	sec, err := kit.APIDefSection(f, id, "flows")
	if err != nil {
		return err
	}

	sec.BaseTier, sec.Status = cmdmeta.TierDangerous, status
	sec.Notes = append(sec.Notes, proxyFGANote)

	// The tools/list filter flow is one of the flows written here: the
	// studio note about AIM's filter switch does not apply.
	noFilter := map[string]any{}
	for k, v := range proxy {
		noFilter[k] = v
	}

	noFilter["filterToolsList"] = false

	notes, warns, err := fgaPlanNotes(f, id, noFilter, enable)
	if err != nil {
		return err
	}

	for _, n := range warns {
		aicmd.NewPrinter(f).Warn("%s", onProxy(n))
	}

	for _, n := range notes {
		sec.Notes = append(sec.Notes, onProxy(n))
	}

	var extra []aicmd.PlanItem

	if !noDeploy {
		state, serr := f.AI().DeploymentState(id)
		if serr != nil {
			return serr
		}

		sec.Notes = append(sec.Notes, mcpcli.DeploymentStateNote(state))
		extra = append(extra, mcpcli.DeployItem(id))
	}

	// A JSON round trip, so the body has the shapes a -f body has.
	raw, _ := json.Marshal(body)
	parsed, _ := kit.Decode(raw)

	return kit.RunSet(f, c, opts, id, sec, parsed, extra, func(fields map[string]any) error {
		state, derr := redeploy(f, id, noDeploy, label)
		if derr != nil {
			return derr
		}

		after, rerr := kit.APIDefRead(f, id, "flows")
		if rerr != nil {
			return rerr
		}

		am, _ := after.(map[string]any)
		on := proxyFGAOn(am["flows"])

		if noDeploy {
			aicmd.NewPrinter(f).Warn("not redeployed: the gateway still runs the previous setting until 'gctl ai mcp-proxy deploy %s'", id)
		}

		fields["fgaEnabled"], fields["deploymentState"], fields["governed"], fields["via"] = on, state, on && state == "DEPLOYED", "flows"

		return nil
	})
}

// onProxy words a studio FGA note for a proxy.
func onProxy(note string) string {
	return strings.ReplaceAll(note, "of this studio", "of this proxy")
}
