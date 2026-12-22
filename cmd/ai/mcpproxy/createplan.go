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
	"strings"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// oauth2Note is the plan note of an OAuth2 plan: it validates tokens with an
// OAuth2 resource of the API, which a create does not add.
const oauth2Note = "an OAuth2 plan validates tokens with the OAuth2 resource its oauthResource names: the API must " +
	"define that resource ('gctl apim api get <apiId>' shows resources)"

// createPlanItems are the plan items and notes of the plan repair.
func createPlanItems(doc map[string]any) ([]aicmd.PlanItem, []string) {
	items, notes := kit.CreatePlanItems(doc)
	if len(items) == 0 {
		return nil, nil
	}

	all, _ := doc["plans"].([]any)
	for _, raw := range all {
		if p, _ := raw.(map[string]any); strings.EqualFold(mcpcli.Str(p, "security", "type"), "OAUTH2") {
			notes = append(notes, oauth2Note)

			break
		}
	}

	return items, notes
}

// repairCreatedPlans sets the security configuration keys the AIM create did
// not store (kit.RepairCreatedPlans) and redeploys when the create deployed
// the proxy. It returns the result fields.
func repairCreatedPlans(f *factory.Factory, id string, doc map[string]any, deploy bool, label string) (map[string]any, error) {
	repaired, err := kit.RepairCreatedPlans(f, id, doc, "MCP proxy", "mcp-proxy")
	if err != nil || len(repaired) == 0 {
		return nil, err
	}

	if deploy {
		if _, err := mcpcli.Deploy(f, id, label); err != nil {
			return nil, err
		}
	}

	return kit.RepairedFields(repaired), nil
}
