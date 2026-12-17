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

// L3 canary cases of the declarative leaves (owner: wp6-declarative).
func init() {
	const auto = `^/automation/organizations/[^/]+/environments/[^/]+`

	const modules = `[
		{"id": "apim", "version": "4.14.3", "clientSecret": "{{secret}}"},
		{"id": "aim", "version": "{{bearer}}", "credentials": {"apiKey": "{{secret}}"}},
		{"id": "authz", "version": "{{jwt}}"}
	]`

	// One server object with a canary at every known secret path and a
	// value-pattern canary in free text fields.
	const llm = `{
		"hrid": "l3-llm", "id": "11111111-1111-1111-1111-111111111111", "name": "{{bearer}}",
		"description": "{{userinfo-url}}", "type": "LLM_PROXY",
		"endpointGroups": [{"name": "default-group", "endpoints": [{"name": "default",
			"configuration": {"authentication": {"type": "API_KEY", "apiKey": "{{secret}}", "headerName": "{{ghp}}"},
			"upstreamAuth": {"token": "{{secret}}", "clientSecret": "{{secret}}"}}}]}],
		"resources": [{"configuration": {"clientSecret": "{{secret}}", "authentication": {"token": "{{secret}}"}}}],
		"properties": [{"key": "token", "value": "{{secret}}", "encrypted": false}],
		"plans": [{"hrid": "p", "name": "{{aws}}", "security": {"type": "API_KEY"}}]
	}`

	l3Cases["ai schema"] = l3Case{routes: map[string]string{`/modules$`: modules}}
	l3Cases["ai bundle init"] = l3Case{args: []string{"--template", "llm-proxy"}, routes: map[string]string{`/modules$`: modules}}
	l3Cases["ai diff"] = l3Case{
		args:   []string{"-f", "declarative/testdata/l3/llm.yaml"},
		routes: map[string]string{auto + `/apis/l3-llm$`: llm},
	}
	l3Cases["ai export"] = l3Case{
		args:   []string{"ApiV4Definition", "l3-llm"},
		routes: map[string]string{auto + `/apis/l3-llm$`: llm},
	}
}
