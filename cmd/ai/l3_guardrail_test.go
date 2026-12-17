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

package ai

// L3 canary cases for `ai guardrail` and `ai application` (wp11-platform).

const l3Guardrail = `{"id": "g1", "name": "{{jwt}}", "description": "{{bearer}}", "phase": "{{sk}}", "lifecycleState": "{{ghp}}",
	"apiTypes": ["{{aws}}"], "version": 3,
	"policies": [{"name": "{{pem}}", "policy": "p", "enabled": true, "configuration": {"apiKey": "{{secret}}", "url": "{{userinfo-url}}"}}],
	"resources": [{"name": "r", "type": "ai-model", "configuration": {"clientSecret": "{{secret}}", "endpoint": "{{query-key-url}}",
	  "headers": [{"name": "Authorization", "value": "{{bearer}}"}]}}]}`

func init() {
	gr := `^/gamma/organizations/[^/]+/environments/[^/]+/guardrails`

	l3Cases["ai guardrail list"] = l3Case{routes: map[string]string{
		gr + `\?.*$`: `{"data": [` + l3Guardrail + `], "pagination": {"totalCount": 1, "page": 1, "perPage": 10}}`,
	}}
	l3Cases["ai guardrail get"] = l3Case{args: []string{"g1"}, routes: map[string]string{gr + `/g1$`: l3Guardrail}}
	l3Cases["ai guardrail apis"] = l3Case{args: []string{"g1"}, routes: map[string]string{
		gr + `/g1/apis\?.*$`: `{"data": [{"id": "a1", "name": "{{jwt}}", "token": "{{secret}}"}], "pagination": {"totalCount": 1}}`,
	}}
	l3Cases["ai guardrail deployments"] = l3Case{args: []string{"g1"}, routes: map[string]string{
		gr + `/g1/deployments\?.*$`: `{"data": [{"id": "d1", "label": "{{bearer}}", "deployedBy": {"displayName": "{{jwt}}"},
			"secret": "{{secret}}"}], "pagination": {"totalCount": 1}}`,
	}}
	l3Cases["ai application list"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/applications$`: `[{"id": "app1", "name": "{{jwt}}",
			"ownerName": "{{bearer}}", "clientSecret": "{{secret}}", "settings": {"oauth": {"client_secret": "{{secret}}"}}}]`,
	}}
}
