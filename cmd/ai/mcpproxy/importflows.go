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
	"fmt"
	"sort"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// importFlowsNote says what happens to the flows of an import: the AIM
// import routes store neither api.flows nor the flows of a plan (live 4.14:
// an import drops both, a reimport keeps the stored API flows and drops the
// plan flows, without an error).
const importFlowsNote = "the import route stores neither api.flows nor plan flows: gctl then sets them from the file " +
	"through management v2 (PUT with the rest of the definition as read) and reads them back; a part that does not " +
	"read back is exit 6"

// flowParts are the flows an import definition carries, normalized.
type flowParts struct {
	// api is {flows, flowExecution} when the file has api.flows (nil
	// otherwise).
	api any
	// plans maps a plan name to its flows, for the plans with a flows key.
	plans map[string]any
}

// flowsOf reads the flows of a definition.
func flowsOf(def json.RawMessage) (flowParts, error) {
	doc := mcpcli.Object(def)
	p := flowParts{plans: map[string]any{}}

	if api, _ := doc["api"].(map[string]any); api != nil {
		if fl, has := api["flows"]; has {
			v, err := kit.NormalizeV4Flows(map[string]any{"flows": fl, "flowExecution": api["flowExecution"]})
			if err != nil {
				return p, err
			}

			p.api = v
		}
	}

	plans, _ := doc["plans"].([]any)
	for _, raw := range plans {
		pl, _ := raw.(map[string]any)
		if pl == nil {
			continue
		}

		fl, has := pl["flows"]
		if !has || mcpcli.Str(pl, "name") == "" {
			continue
		}

		v, err := kit.NormalizeV4Flows(map[string]any{"flows": fl})
		if err != nil {
			return p, err
		}

		vm, _ := v.(map[string]any)
		p.plans[mcpcli.Str(pl, "name")] = vm["flows"]
	}

	return p, nil
}

// wanted reports whether the definition carries flows to set: for a new
// proxy (import) only non-empty lists count; for a reimport any flows key
// does (an empty list removes the stored flows).
func (p flowParts) wanted(replace bool) bool {
	if replace {
		return p.api != nil || len(p.plans) > 0
	}

	if m, _ := p.api.(map[string]any); m != nil && listLen(m["flows"]) > 0 {
		return true
	}

	for _, fl := range p.plans {
		if listLen(fl) > 0 {
			return true
		}
	}

	return false
}

func (p flowParts) planNames() []string {
	names := make([]string, 0, len(p.plans))
	for n := range p.plans {
		names = append(names, n)
	}

	sort.Strings(names)

	return names
}

// items are the plan items of the flow writes after an import.
func (p flowParts) items(id string) []aicmd.PlanItem {
	var out []aicmd.PlanItem

	if p.api != nil {
		out = append(out, aicmd.PlanItem{Action: "update", Method: "PUT", Path: kit.APIDefPath(id), Kind: "Api", ID: id,
			Description: "set api.flows and flowExecution from the file when the import did not store them",
			BodyDigest:  aicmd.BodyDigest(p.api)})
	}

	for _, n := range p.planNames() {
		out = append(out, aicmd.PlanItem{Action: "update", Method: "PUT", Path: kit.V2PlanPath(id, "<"+n+">"), Kind: "Plan",
			Description: fmt.Sprintf("set the flows of plan %q from the file when the import did not store them", n),
			BodyDigest:  aicmd.BodyDigest(p.plans[n])})
	}

	return out
}

// repair makes the stored flows equal the file's: the API flows through the
// flows section, each plan's through a management v2 plan PUT. It returns
// the parts it wrote; on a failure, the parts not stored.
func (p flowParts) repair(f *factory.Factory, id string) (repaired, notStored []string, err error) {
	if p.api != nil {
		sec, serr := kit.APIDefSection(f, id, "flows")
		if serr != nil {
			return nil, []string{"api.flows"}, serr
		}

		wrote, aerr := kit.ApplySection(sec, p.api)
		if aerr != nil {
			return repaired, []string{"api.flows"}, aerr
		}

		if wrote {
			repaired = append(repaired, "api.flows")
		}
	}

	if len(p.plans) == 0 {
		return repaired, nil, nil
	}

	stored, err := kit.V2Plans(f, id)
	if err != nil {
		return repaired, p.planParts(p.planNames()), err
	}

	for i, n := range p.planNames() {
		part := "plans[" + n + "].flows"
		want := p.plans[n]

		plan := kit.V2PlanByName(stored, n)
		if plan == nil {
			return repaired, p.planParts(p.planNames()[i:]), fmt.Errorf("the proxy has no plan named %q", n)
		}

		if kit.SameAs(want, plan["flows"], map[string]bool{"id": true}) {
			continue
		}

		got, uerr := kit.UpdateV2Plan(f, id, kit.Str(plan, "id"), func(pl map[string]any) { pl["flows"] = want })
		if uerr != nil {
			return repaired, p.planParts(p.planNames()[i:]), uerr
		}

		if !kit.ReadBackHolds(want, got["flows"]) {
			return repaired, p.planParts(p.planNames()[i:]), kit.ReadBackMismatch("the flows of plan " + n + " read back differ from the file")
		}

		repaired = append(repaired, part)
	}

	return repaired, nil, nil
}

func (p flowParts) planParts(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, "plans["+n+"].flows")
	}

	return out
}

// withFlows runs the flow repair after an import or reimport and adds what
// it did to the action; a part that is not stored is exit 6 that names it.
func withFlows(f *factory.Factory, a aicmd.Action, p flowParts, replace bool, verb string) (aicmd.Action, error) {
	if !p.wanted(replace) {
		return a, nil
	}

	repaired, notStored, err := p.repair(f, a.ID)
	if err != nil {
		return aicmd.Action{}, kit.NotStored(fmt.Sprintf("MCP proxy %s was %s", aicmd.Cell(a.ID), verb), a.ID, notStored, err,
			fmt.Sprintf("the proxy exists: set its API flows with 'gctl ai mcp-proxy set %s --section flows -f <file>' and a "+
				"plan's flows with 'gctl apim plan update'", a.ID))
	}

	if len(repaired) > 0 {
		a.Fields["flowsRepairedVia"] = "management-v2"
		a.Fields["flowsRepaired"] = repaired

		if state, serr := f.AI().DeploymentState(a.ID); serr == nil {
			a.Fields["deploymentState"] = state
		}
	}

	return a, nil
}

func listLen(v any) int {
	l, _ := v.([]any)

	return len(l)
}
