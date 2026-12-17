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

// L3 canary cases of `ai mcp-proxy` (owner wp3-mcp, 07 §3.2 item 8).

const l3MCPProxyDetail = `{
	"id": "p1", "name": "{{sk}}", "mode": "PROXY", "status": "RUNNING", "contextPath": "/p1",
	"mcpUrl": "{{userinfo-url}}", "serverUrl": "{{query-key-url}}", "fgaEnabled": false, "protocolVersion": "{{jwt}}",
	"endpointGroups": [{"name": "g", "endpoints": [{"name": "e", "configuration": {
		"target": "{{userinfo-url}}", "upstreamAuth": {"type": "bearer", "token": "{{secret}}", "apiKey": "{{secret}}",
		"clientSecret": "{{secret}}", "password": "{{secret}}"}}}]}]
}`

func init() {
	l3Cases["ai mcp-proxy list"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-proxies(\?.*)?$`: `{"content": [{"id": "p1", "name": "{{sk}}", "mode": "PROXY", "status": "{{ghp}}",
			"contextPath": "{{aws}}", "token": "{{secret}}"}], "pageElements": 1, "pageNumber": 0, "totalElements": 1}`,
	}}
	l3Cases["ai mcp-proxy get"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-proxies/p1$`: l3MCPProxyDetail,
	}}
	l3Cases["ai mcp-proxy export"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-proxies/p1/_export$`: `{"api": {"name": "{{sk}}", "endpointGroups": [{"endpoints": [{"configuration": {
			"target": "{{userinfo-url}}"}}]}]}, "gamma": {"serverUrl": "{{query-key-url}}", "upstreamAuth": {"type": "bearer",
			"token": "{{secret}}"}}, "plans": [{"name": "{{jwt}}", "security": {"configuration": {"clientSecret": "{{secret}}"}}}]}`,
	}}
	l3Cases["ai mcp-proxy human-approval get"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-proxies/p1/human-approval$`: `{"enabled": "{{sk}}", "managedByAutomation": "{{jwt}}", "token": "{{secret}}"}`,
	}}
	l3Cases["ai mcp-proxy unavailable-tools"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-studios/p1/unavailable-items$`: `{"items": [{"id": "t1", "name": "{{sk}}", "kind": "{{ghp}}", "apiKey": "{{secret}}"}]}`,
	}}
	l3Cases["ai mcp-proxy stats"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		`^/management/v2/organizations/[^/]+/environments/[^/]+/apis/p1/analytics/requests-count\?`:         `{"total": 3, "countsByEntrypoint": {"{{sk}}": 3}, "token": "{{secret}}"}`,
		`^/management/v2/organizations/[^/]+/environments/[^/]+/apis/p1/analytics/response-status-ranges\?`: `{"ranges": {"200.0-300.0": 3, "{{jwt}}": 1}, "secret": "{{secret}}"}`,
	}}
}
