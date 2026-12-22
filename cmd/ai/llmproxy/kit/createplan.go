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

package kit

import (
	"fmt"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/factory"
)

// CreatePlanNote is the plan note of a create whose plan carries a security
// configuration: the AIM creates drop keys the plugin schema lists.
const CreatePlanNote = "the AIM create drops some security configuration keys of a plan (on 4.14, a JWT plan's userClaim " +
	"and useSystemProxy on an MCP proxy, extractClaims, propagateAuthHeader and userClaim on an LLM proxy): gctl then sets " +
	"them through management v2 (PUT {V2}/apis/<api>/plans/<plan>, the plan sent back as read), reads them back, and " +
	"redeploys a deployed proxy"

// repairedSecurity are the plan security types whose configuration the AIM
// creates drop keys of (JWT on 4.14; OAuth2 is checked the same way).
var repairedSecurity = map[string]bool{"JWT": true, "OAUTH2": true}

// configuredPlans maps the name of every JWT or OAuth2 plan of a create
// body that has a security configuration to {security: {configuration}}.
func configuredPlans(doc map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}

	plans, _ := doc["plans"].([]any)
	for _, raw := range plans {
		p, _ := raw.(map[string]any)
		sec, _ := p["security"].(map[string]any)

		conf, ok := sec["configuration"].(map[string]any)
		if !ok || len(conf) == 0 || Str(p, "name") == "" || !repairedSecurity[strings.ToUpper(Str(sec, "type"))] {
			continue
		}

		out[Str(p, "name")] = map[string]any{"security": map[string]any{"configuration": conf}}
	}

	return out
}

func planNames(m map[string]map[string]any) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}

	sort.Strings(names)

	return names
}

// CreatePlanItems are the plan items and the note of the plan repair of a
// create body; none when no plan of the body needs the check.
func CreatePlanItems(doc map[string]any) ([]aicmd.PlanItem, []string) {
	plans := configuredPlans(doc)
	if len(plans) == 0 {
		return nil, nil
	}

	items := make([]aicmd.PlanItem, 0, len(plans))
	for _, n := range planNames(plans) {
		items = append(items, aicmd.PlanItem{Action: "update", Method: "PUT", Path: V2PlanPath("<new>", "<"+n+">"), Kind: "Plan",
			Description: fmt.Sprintf("set the security configuration keys of plan %q the create did not store", n)})
	}

	return items, []string{CreatePlanNote}
}

// RepairCreatedPlans sets, through management v2, the security configuration
// keys an AIM create did not store on each plan of the body, and checks them
// on the v2 read. what names the created object ("MCP proxy", "LLM proxy"),
// group its command group ("mcp-proxy"). It returns the paths it repaired: when there
// are any, the caller redeploys a deployed proxy. A key that does not read
// back is exit 6 that names it.
func RepairCreatedPlans(f *factory.Factory, id string, doc map[string]any, what, group string) ([]string, error) {
	plans := configuredPlans(doc)
	if len(plans) == 0 {
		return nil, nil
	}

	fail := func(parts []string, err error) error {
		return NotStored(fmt.Sprintf("%s %s was created", what, aicmd.Cell(id)), id, parts, err,
			fmt.Sprintf("the proxy exists: set the keys with 'gctl apim plan get <planId> --api %s -o json' and 'gctl apim "+
				"plan update <planId> --api %s -f plan.json' (management v2), or delete it with 'gctl ai %s delete %s'", id, id, group, id))
	}

	stored, err := V2Plans(f, id)
	if err != nil {
		return nil, fail(planNames(plans), err)
	}

	var repaired []string

	for _, n := range planNames(plans) {
		plan := V2PlanByName(stored, n)
		if plan == nil {
			return nil, fail([]string{"plans[" + n + "]"}, fmt.Errorf("the proxy has no plan named %q", n))
		}

		dropped, changed := aiop.SubsetDiff(plans[n], plan)
		paths := append(dropped, changed...)

		if len(paths) == 0 {
			continue
		}

		fixed, missing, rerr := RepairV2Plan(f, id, Str(plan, "id"), plans[n], paths)
		if RepairRefused(rerr) {
			return nil, rerr
		}

		if rerr != nil || len(missing) > 0 {
			return nil, fail(prefixed(n, missing), rerr)
		}

		repaired = append(repaired, prefixed(n, fixed)...)
	}

	return repaired, nil
}

// RepairedFields are the result fields of a repair that wrote something.
func RepairedFields(repaired []string) map[string]any {
	return map[string]any{"planRepairedVia": "management-v2", "planRepaired": repaired}
}

func prefixed(plan string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, "plans["+plan+"]."+p)
	}

	return out
}
