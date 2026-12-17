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

func init() {
	register(Check{
		ID: "AI-INV-001", Severity: SeverityInfo, Title: "LLM proxies listed by AIM", Requires: []string{"aim"},
		Description: "Every v2 LLM_PROXY API is in the AIM LLM proxy list (GET {AIM}/llm-proxies). A missing one is " +
			"reported for information: the AIM console does not show it.",
		Run: checkInventory,
	})
}

func checkInventory(e *Env) []Finding {
	c, _ := Lookup("AI-INV-001")

	apis, err := e.AIAPIs()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read the AIM LLM proxy list")}
	}

	page, err := e.ext.DoctorLLMProxies()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	listed := map[string]bool{}

	for _, raw := range page.Items {
		var p struct {
			ID string `json:"id"`
		}

		if json.Unmarshal(raw, &p) == nil {
			listed[p.ID] = true
		}
	}

	var out []Finding

	for _, a := range apis {
		if a.Type == "LLM_PROXY" && !listed[a.ID] {
			out = append(out, fail(c, c.Severity, "this LLM_PROXY API is not in the AIM LLM proxy list",
				apiResource(a), map[string]any{"aim.llm-proxies.listed": false}, nil,
				[]string{"gctl", "ai", "llm-proxy", "list", "--all"}))
		}
	}

	if len(out) == 0 {
		return []Finding{pass(c, "every LLM_PROXY API is listed by AIM")}
	}

	return out
}
