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

// L3 canary cases of `ai mcp-server` (owner wp3-mcp, 07 §3.2 item 8).

const l3MCPServer = `{"id": "s1", "entityId": "{{sk}}", "sourceId": "{{ghp}}", "sourceKind": "manual", "origin": "{{aws}}",
	"definition": {"serverInfo": {"name": "{{jwt}}", "version": "1"}, "protocolVersion": "{{pem}}"},
	"extensions": {"endpoint": "{{userinfo-url}}", "transport": "http", "authType": "header", "authHeaderName": "Authorization",
		"authHeaderValue": "{{secret}}", "oauthClientSecret": "{{secret}}"}}`

const l3MCPChild = `{"id": "c1", "entityId": "{{sk}}", "parentId": "s1", "definition": {"name": "{{jwt}}", "uri": "{{userinfo-url}}",
	"description": "{{ghp}} {{bearer}}"}, "metadata": {"token": "{{secret}}"}}`

func init() {
	page := func(item string) string {
		return `{"data": [` + item + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`
	}

	l3Cases["ai mcp-server list"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/mcp-servers(\?.*)?$`: page(l3MCPServer),
	}}
	l3Cases["ai mcp-server get"] = l3Case{args: []string{"s1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/mcp-servers/s1$`: l3MCPServer,
	}}
	l3Cases["ai mcp-server export"] = l3Case{args: []string{"s1"}, routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/mcp-servers/s1/_export$`: `{"kind": "mcp-server", "version": 1, "entityId": "{{sk}}",
			"definition": {"serverInfo": {"name": "{{jwt}}"}}, "extensions": {"endpoint": "{{userinfo-url}}", "authHeaderValue": "{{secret}}"},
			"tools": [{"name": "{{ghp}}", "description": "{{bearer}}"}], "prompts": [], "resources": []}`,
	}}

	// The child lists read the server first (exit 5 for a missing one).
	for _, kind := range []string{"tools", "prompts", "resources"} {
		l3Cases["ai mcp-server "+kind] = l3Case{args: []string{"s1"}, routes: map[string]string{
			`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/mcp-servers/s1$`:                     l3MCPServer,
			`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/mcp-servers/s1/` + kind + `(\?.*)?$`: page(l3MCPChild),
		}}
	}

	for kind, coll := range map[string]string{"tool": "tools", "prompt": "prompts", "resource": "resources"} {
		l3Cases["ai mcp-server "+kind+" get"] = l3Case{args: []string{"s1", "c1"}, routes: map[string]string{
			`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/mcp-servers/s1/` + coll + `/c1$`: l3MCPChild,
		}}
	}
}
