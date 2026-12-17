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

// L3 canary cases for `ai plan` (wp11-platform).

// l3V2APIMCP is the v2 API detail every wp11 proxy leaf reads for its type.
const l3V2APIMCP = `{"id": "a1", "type": "MCP_PROXY", "name": "{{jwt}}", "description": "{{bearer}}",
	"endpointGroups": [{"endpoints": [{"configuration": {"upstreamAuth": {"token": "{{secret}}"}}}]}]}`

func init() {
	l3Cases["ai plan list"] = l3Case{args: []string{"--api", "a1"}, routes: map[string]string{
		`^/management/v2/organizations/[^/]+/environments/[^/]+/apis/a1$`: l3V2APIMCP,
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-proxies/a1/plans$`: `[
			{"id": "p1", "name": "{{jwt}}", "status": "{{bearer}}", "description": "{{sk}}", "validation": "{{ghp}}",
			 "security": {"type": "{{aws}}", "configuration": {"clientSecret": "{{secret}}", "jwksUrl": "{{userinfo-url}}",
			   "resolverParameter": "{{pem}}", "apiKey": "{{secret}}"}}},
			{"id": "p2", "name": "{{query-key-url}}", "status": "PUBLISHED", "security": {"type": "OAUTH2",
			 "configuration": {"oauthResource": "{{sk}}", "credentials": {"clientSecret": "{{secret}}"}}}}
		]`,
	}}
}
