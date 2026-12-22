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
	"fmt"
	"sort"
	"strings"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// createPlanNote is the plan note of a create whose plan carries a security
// configuration: the AIM create drops keys the plugin schema lists (on 4.14
// a JWT plan's userClaim and useSystemProxy).
const createPlanNote = "the AIM create drops some security configuration keys of a plan (a JWT plan's userClaim and " +
	"useSystemProxy on 4.14): gctl then sets them through management v2 (PUT {V2}/apis/<api>/plans/<plan>, the plan " +
	"sent back as read), reads them back, and redeploys a deployed proxy"

// oauth2Note is the plan note of an OAuth2 plan: it validates tokens with an
// OAuth2 resource of the API, which a create does not add.
const oauth2Note = "an OAuth2 plan validates tokens with the OAuth2 resource its oauthResource names: the API must " +
	"define that resource ('gctl apim api get <apiId>' shows resources)"

// repairedSecurity are the plan security types whose configuration the AIM
// create drops keys of (JWT on 4.14; OAuth2 is checked the same way).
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
		if !ok || len(conf) == 0 || mcpcli.Str(p, "name") == "" || !repairedSecurity[strings.ToUpper(mcpcli.Str(sec, "type"))] {
			continue
		}

		out[mcpcli.Str(p, "name")] = map[string]any{"security": map[string]any{"configuration": conf}}
	}

	return out
}

func sortedKeys(m map[string]map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}

// createPlanItems are the plan items and notes of the plan repair.
func createPlanItems(doc map[string]any) ([]aicmd.PlanItem, []string) {
	plans := configuredPlans(doc)
	if len(plans) == 0 {
		return nil, nil
	}

	var items []aicmd.PlanItem

	for _, n := range sortedKeys(plans) {
		items = append(items, aicmd.PlanItem{Action: "update", Method: "PUT", Path: kit.V2PlanPath("<new>", "<"+n+">"), Kind: "Plan",
			Description: fmt.Sprintf("set the security configuration keys of plan %q the create did not store", n)})
	}

	notes := []string{createPlanNote}

	all, _ := doc["plans"].([]any)
	for _, raw := range all {
		if p, _ := raw.(map[string]any); strings.EqualFold(mcpcli.Str(p, "security", "type"), "OAUTH2") {
			notes = append(notes, oauth2Note)

			break
		}
	}

	return items, notes
}

// repairCreatedPlans sets, through management v2, the security
// configuration keys the AIM create did not store on each plan of the body,
// checks them on the v2 read, and redeploys when the create deployed the
// proxy. It returns the result fields; a key that does not read back is
// exit 6 that names it.
func repairCreatedPlans(f *factory.Factory, id string, doc map[string]any, deploy bool, label string) (map[string]any, error) {
	plans := configuredPlans(doc)
	if len(plans) == 0 {
		return nil, nil
	}

	fail := func(parts []string, err error) error {
		return kit.NotStored(fmt.Sprintf("MCP proxy %s was created", aicmd.Cell(id)), id, parts, err,
			fmt.Sprintf("the proxy exists: set the keys with 'gctl apim plan get <planId> --api %s -o json' and 'gctl apim "+
				"plan update <planId> --api %s -f plan.json' (management v2), or delete it with 'gctl ai mcp-proxy delete %s'", id, id, id))
	}

	stored, err := kit.V2Plans(f, id)
	if err != nil {
		return nil, fail(sortedKeys(plans), err)
	}

	var repaired []string

	for _, n := range sortedKeys(plans) {
		plan := kit.V2PlanByName(stored, n)
		if plan == nil {
			return nil, fail([]string{"plans[" + n + "]"}, fmt.Errorf("the proxy has no plan named %q", n))
		}

		dropped, changed := aiop.SubsetDiff(plans[n], plan)
		paths := append(dropped, changed...)

		if len(paths) == 0 {
			continue
		}

		fixed, missing, rerr := kit.RepairV2Plan(f, id, kit.Str(plan, "id"), plans[n], paths)
		if kit.RepairRefused(rerr) {
			return nil, rerr
		}

		if rerr != nil || len(missing) > 0 {
			return nil, fail(prefixed(n, missing), rerr)
		}

		repaired = append(repaired, prefixed(n, fixed)...)
	}

	if len(repaired) == 0 {
		return nil, nil
	}

	fields := map[string]any{"planRepairedVia": "management-v2", "planRepaired": repaired}

	if deploy {
		if _, err := mcpcli.Deploy(f, id, label); err != nil {
			return nil, err
		}
	}

	return fields, nil
}

func prefixed(plan string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, "plans["+plan+"]."+p)
	}

	return out
}
