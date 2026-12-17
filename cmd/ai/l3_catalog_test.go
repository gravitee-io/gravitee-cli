// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package ai

// L3 canary cases of `gctl ai catalog` (owner: wp5-agent).

const (
	catalogBase = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog`
	// l3Item is a catalog envelope (model, knowledge, skill, item) with
	// canaries in printed and secret fields.
	l3Item = `{"id": "i1", "kind": "model", "entityId": "{{ghp}}", "slug": "{{sk}}", "sourceKind": "manual",
		"definition": {"name": "{{bearer}}", "description": "{{jwt}}", "content": "{{pem}}", "uri": "{{userinfo-url}}",
			"provider": "{{query-key-url}}", "queryName": "{{aws}}", "apiKey": "{{secret}}"},
		"metadata": {"password": "{{secret}}"}}`
	l3Source = `{"id": "s1", "sourceKind": "llm.provider.custom", "agentCount": 1,
		"definition": {"type": "llm-provider", "name": "{{bearer}}", "baseUrl": "{{userinfo-url}}",
			"configuration": "{{query-key-url}}", "credentials": {"apiKey": "{{secret}}"}, "customHeaders": [{"name": "Authorization", "value": "{{bearer}}"}]},
		"clientSecret": "{{secret}}"}`
)

func l3Page(item string) string {
	return `{"data": [` + item + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`
}

func init() {
	for path, c := range map[string]l3Case{
		"ai catalog item list":                {routes: map[string]string{catalogBase + `/items(\?.*)?$`: l3Page(l3Item)}},
		"ai catalog item get":                 {args: []string{"i1"}, routes: map[string]string{catalogBase + `/items/i1$`: l3Item}},
		"ai catalog source list":              {routes: map[string]string{catalogBase + `/sources(\?.*)?$`: l3Page(l3Source)}},
		"ai catalog source get":               {args: []string{"s1"}, routes: map[string]string{catalogBase + `/sources/s1$`: l3Source}},
		"ai catalog source settings":          {routes: map[string]string{catalogBase + `/sources/_settings$`: `{"remoteEnabled": true, "registryUrl": "{{userinfo-url}}", "token": "{{secret}}"}`}},
		"ai catalog source templates":         {routes: map[string]string{catalogBase + `/sources/templates$`: `[{"id": "t1", "name": "{{bearer}}", "defaultBaseUrl": "{{query-key-url}}", "models": [], "apiKey": "{{secret}}"}]`}},
		"ai catalog source discovered-agents": {args: []string{"s1"}, routes: map[string]string{catalogBase + `/sources/s1/discovered-agents(\?.*)?$`: l3Page(`{"agentId": "{{sk}}", "name": "{{bearer}}", "jobId": "j1", "secret": "{{secret}}"}`)}},
		"ai catalog sync-run list":            {routes: map[string]string{catalogBase + `/sync-runs(\?.*)?$`: l3Page(`{"id": "r1", "status": "SUCCESS", "sourceId": "s1", "sourceName": "{{bearer}}", "error": "{{jwt}}", "token": "{{secret}}"}`)}},
		"ai catalog sync-run get": {args: []string{"s1", "r1"}, routes: map[string]string{catalogBase + `/sources/s1/sync-runs/r1$`: `{"id": "r1", "status": "FAILED", "error": "{{userinfo-url}}",
			"outcome": "FAILED", "failureMessage": "{{query-key-url}} {{bearer}}", "trigger": "{{ghp}}",
			"counters": {"failed": 1, "note": "{{aws}}", "token": "{{secret}}"}, "progress": {"agentsRead": "{{sk}}"},
			"records": {"data": [{"agentName": "{{bearer}}", "message": "{{jwt}}", "providerAgentId": "{{ghp}}", "reason": "{{userinfo-url}}",
			"catalogAgentId": "{{sk}}", "result": "FAILED", "apiKey": "{{secret}}"}], "pagination": {"page": 1, "perPage": 20, "totalCount": 1}},
			"clientSecret": "{{secret}}"}`}},
		"ai catalog model list":      {routes: map[string]string{catalogBase + `/models(\?.*)?$`: l3Page(l3Item)}},
		"ai catalog model get":       {args: []string{"i1"}, routes: map[string]string{catalogBase + `/models/i1$`: l3Item}},
		"ai catalog price-list list": {routes: map[string]string{catalogBase + `/model-price-lists$`: `[{"id": "pl1", "name": "{{bearer}}", "description": "{{jwt}}", "models": [{"name": "{{sk}}"}], "secret": "{{secret}}"}]`}},
		"ai catalog skill list":      {routes: map[string]string{catalogBase + `/skills(\?.*)?$`: l3Page(l3Item)}},
		"ai catalog skill get":       {args: []string{"i1"}, routes: map[string]string{catalogBase + `/skills/i1$`: l3Item}},
		"ai catalog knowledge list":  {routes: map[string]string{catalogBase + `/knowledge(\?.*)?$`: l3Page(l3Item)}},
		"ai catalog knowledge get":   {args: []string{"i1"}, routes: map[string]string{catalogBase + `/knowledge/i1$`: l3Item}},
	} {
		l3Cases[path] = c
	}
}
