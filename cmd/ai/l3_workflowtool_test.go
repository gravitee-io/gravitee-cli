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

// L3 canary cases of `ai workflow-tool` and `ai api-tool` (owner wp3-mcp).

const l3WorkflowTool = `{"id": "3c9e0d1a-0000-4000-8000-0000000000a1", "name": "{{sk}}", "entityId": "{{ghp}}", "status": "{{aws}}", "description": "{{bearer}}",
	"publishedMcpToolId": "{{jwt}}", "draftArazzo": "{{userinfo-url}}", "sourceAuth": [{"sourceRef": "s", "authProfileId": "{{pem}}"}],
	"clientSecret": "{{secret}}"}`

func init() {
	l3Cases["ai workflow-tool list"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/workflow-tools(\?.*)?$`: `{"data": [` + l3WorkflowTool + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`,
	}}
	l3Cases["ai workflow-tool get"] = l3Case{args: []string{"3c9e0d1a-0000-4000-8000-0000000000a1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/workflow-tools/3c9e0d1a-0000-4000-8000-0000000000a1$`: l3WorkflowTool,
	}}
	// validate is a POST read (07 P1b-7), served from the template like a
	// GET; the issues quote the canaries (completion r1s5: it used to refuse
	// before any call, which proved nothing).
	l3Cases["ai workflow-tool validate"] = l3Case{args: []string{"-f", "testdata/wp3/l3-validate.arazzo.yaml"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/workflow-tools/validate$`: `{"valid": false, "issues": [
			{"path": "{{sk}}", "message": "Authorization: Bearer {{bearer}} and {{userinfo-url}}"}, {"path": "/x", "message": "{{ghp}} {{aws}} {{jwt}}"}],
			"clientSecret": "{{secret}}"}`,
	}}
	l3Cases["ai api-tool sources"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/api-tools/sources(\?.*)?$`: `{"data": [{"id": "a1", "name": "{{sk}}", "apiVersion": "{{jwt}}",
			"planSecurityTypes": ["{{ghp}}"], "apiKey": "{{secret}}"}], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`,
	}}
}
