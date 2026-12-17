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

package doctor

import "encoding/json"

// Deployed is the deploymentState of an API whose last changes are live.
const Deployed = "DEPLOYED"

func init() {
	register(Check{
		ID: "AI-DEPLOY-001", Severity: SeverityError, Title: "AI APIs deployed", Requires: []string{"aim"}, APIScoped: true,
		Description: "Every LLM, MCP and A2A proxy has deploymentState DEPLOYED (GET {AIM}/deployable/{id}/general): " +
			"otherwise the gateway still runs an older definition.",
		Run: checkDeployed,
	})
	register(Check{
		ID: "AI-DEPLOY-002", Severity: SeverityError, Title: "FGA studios deployed", Requires: []string{"aim"}, APIScoped: true,
		Description: "An MCP proxy with fgaEnabled is DEPLOYED (GET {AIM}/mcp-proxies/{id}): until it is, tool calls " +
			"bypass authorization.",
		Run: checkFGADeployed,
	})
}

func checkDeployed(e *Env) []Finding {
	c, _ := Lookup("AI-DEPLOY-001")

	apis, err := e.AIAPIs()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	states, errs, _ := e.States()
	firstAbort(errs)

	var out []Finding

	checked := 0

	for _, a := range apis {
		if e.Gone(a.ID) {
			continue
		}

		checked++

		if err := errs[a.ID]; err != nil {
			f := e.skipErr(c, err)
			f.Resource = apiResource(a)
			out = append(out, f)

			continue
		}

		if states[a.ID] != Deployed {
			out = append(out, fail(c, c.Severity, "the API has changes that are not deployed: the gateway runs an older definition",
				apiResource(a), map[string]any{"deployable.general.deploymentState.deployed": false},
				[]string{"gctl", "ai", "status", "--not-deployed"},
				[]string{"gctl", "ai", proxyWord(a.Type), "deploy", "{id}"}, a.ID))
		}
	}

	if len(out) == 0 {
		return []Finding{pass(c, "every AI API is deployed ("+plural(checked, "API", "APIs")+" checked)")}
	}

	return out
}

func checkFGADeployed(e *Env) []Finding {
	c, _ := Lookup("AI-DEPLOY-002")

	apis, err := e.AIAPIs()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	states, errs, _ := e.States()
	firstAbort(errs)

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read MCP proxies")}
	}

	var out []Finding

	checked := 0

	for _, a := range apis {
		if a.Type != "MCP_PROXY" || e.Gone(a.ID) || errs[a.ID] != nil || states[a.ID] == Deployed {
			continue
		}

		checked++

		data, err := e.ext.DoctorMCPProxy(a.ID)
		if err != nil {
			f := e.skipErr(c, err)
			f.Resource = apiResource(a)
			out = append(out, f)

			continue
		}

		var p struct {
			FGAEnabled bool `json:"fgaEnabled"`
		}

		if json.Unmarshal(data, &p) == nil && p.FGAEnabled {
			out = append(out, fail(c, c.Severity, "fine-grained authorization is on but not deployed: tool calls bypass authorization until the proxy is redeployed",
				apiResource(a), map[string]any{"fgaEnabled": true, "deployable.general.deploymentState.deployed": false},
				[]string{"gctl", "ai", "status", "--not-deployed"},
				[]string{"gctl", "ai", "mcp-proxy", "deploy", "{id}"}, a.ID))
		}
	}

	if len(out) == 0 {
		return []Finding{pass(c, "no FGA-enabled MCP proxy is waiting for a deployment ("+plural(checked, "undeployed MCP proxy", "undeployed MCP proxies")+" checked)")}
	}

	return out
}
