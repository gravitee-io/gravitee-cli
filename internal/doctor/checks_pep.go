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

import (
	"encoding/json"
	"strings"
)

// pepPolicy is the flow step id of the authz policy enforcement point.
const pepPolicy = "authz-pep"

// pepStep is one authz-pep step of an API (05 F8: flows[].request[]).
type pepStep struct {
	config map[string]any
	api    API
}

// pepSteps returns the authz-pep steps of the AI APIs, from the v2 detail
// held in memory. Errors (other than 401) are returned per API.
func (e *Env) pepSteps() ([]pepStep, map[string]error, error) {
	apis, err := e.AIAPIs()
	if err != nil {
		return nil, nil, err
	}

	details, errs, _ := e.Details()
	firstAbort(errs)

	var steps []pepStep

	for _, a := range apis {
		for _, cfg := range pepConfigs(details[a.ID]) {
			steps = append(steps, pepStep{api: a, config: cfg})
		}
	}

	return steps, errs, nil
}

// pepConfigs returns the configuration of every authz-pep request step.
func pepConfigs(detail map[string]any) []map[string]any {
	var out []map[string]any

	flows, _ := detail["flows"].([]any)
	for _, fl := range flows {
		flow, _ := fl.(map[string]any)
		steps, _ := flow["request"].([]any)

		for _, st := range steps {
			step, _ := st.(map[string]any)
			if step["policy"] != pepPolicy {
				continue
			}

			cfg, _ := step["configuration"].(map[string]any)
			if cfg == nil {
				cfg = map[string]any{}
			}

			out = append(out, cfg)
		}
	}

	return out
}

func init() {
	register(Check{
		ID: "AI-PEP-001", Severity: SeverityError, Title: "Authorization fails closed", Requires: []string{"aim"}, APIScoped: true,
		Description: "No authz-pep step has noSnapshotPolicy PERMIT (v2 API detail, flows[].request[]): with PERMIT " +
			"every call is allowed while the PDP has no policy snapshot.",
		Run: checkPEPFailOpen,
	})
	register(Check{
		ID: "AI-PEP-002", Severity: SeverityError, Title: "Agent identity resolution", Requires: []string{"aim", "authz"}, APIScoped: true,
		Description: "When a GAPL policy references AgentIdentity::, at least one authz-pep step sets " +
			"agentIdentityResolution true. Warns on the legacy agentResolution key and on __entity rows.",
		Run: checkAgentResolution,
	})
}

func checkPEPFailOpen(e *Env) []Finding {
	c, _ := Lookup("AI-PEP-001")

	steps, errs, err := e.pepSteps()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	var out []Finding

	for _, s := range steps {
		if v, _ := s.config["noSnapshotPolicy"].(string); strings.EqualFold(v, "PERMIT") {
			out = append(out, fail(c, c.Severity, "an authz-pep step fails open: calls are permitted while the PDP has no policy snapshot",
				apiResource(s.api), map[string]any{"flows[].request[authz-pep].configuration.noSnapshotPolicy.permit": true},
				[]string{"gctl", "ai", "status"},
				[]string{"gctl", "ai", "deployable", "get", "{id}"}, s.api.ID))
		}
	}

	out = append(out, detailSkips(e, c, errs)...)

	if len(out) == 0 {
		return []Finding{pass(c, "no authz-pep step fails open ("+plural(len(steps), "step", "steps")+" checked)")}
	}

	return out
}

// detailSkips reports the APIs whose detail could not be read.
func detailSkips(e *Env, c Check, errs map[string]error) []Finding {
	apis, _ := e.AIAPIs()

	var out []Finding

	for _, a := range apis {
		if err := errs[a.ID]; err != nil {
			f := e.skipErr(c, err)
			f.Resource = apiResource(a)
			out = append(out, f)
		}
	}

	return out
}

//nolint:gocognit // one pass over policies and PEP steps
func checkAgentResolution(e *Env) []Finding {
	c, _ := Lookup("AI-PEP-002")

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read GAPL policies")}
	}

	steps, errs, err := e.pepSteps()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	page, err := e.ext.DoctorPolicies()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	refsAgent, entityRows := false, 0

	for _, raw := range page.Items {
		var p struct {
			PolicyText string `json:"policyText"`
		}

		if json.Unmarshal(raw, &p) != nil {
			continue
		}

		refsAgent = refsAgent || strings.Contains(p.PolicyText, "AgentIdentity::")

		if strings.Contains(p.PolicyText, "__entity") {
			entityRows++
		}
	}

	resolving := false

	var out []Finding

	for _, s := range steps {
		if v, _ := s.config["agentIdentityResolution"].(bool); v {
			resolving = true
		}

		if _, legacy := s.config["agentResolution"]; legacy {
			out = append(out, fail(c, SeverityWarning, "an authz-pep step sets the legacy agentResolution key, which authz-pep 3.x ignores: use agentIdentityResolution",
				apiResource(s.api), map[string]any{"flows[].request[authz-pep].configuration.agentResolution.present": true},
				[]string{"gctl", "ai", "status"},
				[]string{"gctl", "ai", "deployable", "get", "{id}"}, s.api.ID))
		}
	}

	if entityRows > 0 {
		out = append(out, fail(c, SeverityWarning, "GAPL policies use __entity rows; pass an entity in the context as AgentIdentity instead",
			&Resource{Kind: "AuthzPolicy"}, map[string]any{"policies[].policyText.__entity.count": entityRows},
			nil, []string{"gctl", "ai", "authz", "policy", "list"}))
	}

	if refsAgent && !resolving {
		out = append(out, fail(c, c.Severity, "GAPL policies reference AgentIdentity:: but no authz-pep step resolves agent identity: those conditions never match",
			&Resource{Kind: "AuthzPolicy"}, map[string]any{"policies[].policyText.AgentIdentity": true, "flows[].request[authz-pep].configuration.agentIdentityResolution": false},
			nil, []string{"gctl", "ai", "authz", "policy", "list"}))
	}

	out = append(out, detailSkips(e, c, errs)...)

	if len(out) == 0 {
		return []Finding{pass(c, "agent identity resolution matches the policies")}
	}

	return out
}
