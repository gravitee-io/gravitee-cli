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

// L3 canary cases of capabilities, status and doctor (wp1-discovery).
func init() {
	const gamma = `^/gamma/organizations/[^/]+/environments/[^/]+`

	const v2 = `^/management/v2/organizations/[^/]+/environments/[^/]+`

	modules := `[{"id":"apim","version":"4.14.3"},{"id":"aim","version":"6.0.0","token":"{{secret}}"},{"id":"authz","version":"3.25.3"},{"id":"edge","version":"3.0.1"}]`
	apis := `{"data":[{"id":"api1","name":"{{bearer}}","type":"MCP_PROXY","state":"STARTED","analytics":{"enabled":true}},{"id":"api2","name":"{{jwt}}","type":"LLM_PROXY","state":"STARTED"}],"pagination":{"page":1,"perPage":100,"totalCount":2}}`
	general := `{"deploymentState":"NEED_REDEPLOY","name":"{{sk}}","apiKey":"{{secret}}"}`

	l3Cases["ai capabilities"] = l3Case{routes: map[string]string{
		gamma + `/modules$`:                    modules,
		gamma + `/modules/aim/_settings$`:      `{"licensedFeatures":["gamma-aim"],"clientSecret":"{{secret}}","features":{"x":"{{ghp}}"}}`,
		gamma + `/observability/capabilities$`: `{"observability.logs.read":true,"observability.token":"{{secret}}","note":"{{aws}}"}`,
	}}
	l3Cases["ai status"] = l3Case{routes: map[string]string{
		v2 + `/apis(\?.*)?$`:                             apis,
		gamma + `/modules/aim/deployable/[^/]+/general$`: general,
	}}
	l3Cases["ai doctor"] = l3Case{routes: map[string]string{
		gamma + `/modules$`:                                                        modules,
		`^/management/organizations/[^/]+/user$`:                                   `{"id":"u1","displayName":"{{bearer}}","token":"{{secret}}"}`,
		v2 + `/apis(\?.*)?$`:                                                       apis,
		gamma + `/modules/aim/deployable/[^/]+/general$`:                           general,
		v2 + `/apis/[^/?]+$`:                                                       `{"id":"api1","flows":[{"request":[{"policy":"authz-pep","configuration":{"noSnapshotPolicy":"PERMIT","agentResolution":"AUTO","subjectType":"User","token":"{{secret}}"}}]}],"analytics":{"logging":{"content":{"payload":true}}},"endpointGroups":[{"endpoints":[{"configuration":{"upstreamAuth":{"token":"{{secret}}","clientSecret":"{{secret}}"}}}]}]}`,
		v2 + `/apis/[^/]+/plans$`:                                                  `{"data":[{"id":"pl1","status":"PUBLISHED","security":{"type":"KEY_LESS"},"name":"{{ghp}}"}]}`,
		gamma + `/modules/authz/pdps$`:                                             `[{"id":"pdp1","name":"{{aws}}","status":"DEGRADED","secret":"{{secret}}"}]`,
		gamma + `/modules/authz/policies(\?.*)?$`:                                  `{"data":[{"id":"pol1","policyText":"permit(principal, action, resource) when { context.agent == AgentIdentity::\"{{sk}}\" };","apiKey":"{{secret}}"}],"total":1,"page":1,"perPage":100}`,
		gamma + `/modules/authz/users/sync$`:                                       `{"status":"FAILED","completedAt":1,"token":"{{secret}}"}`,
		gamma + `/modules/aim/mcp-proxies/[^/]+$`:                                  `{"id":"api1","fgaEnabled":true,"endpointGroups":[{"endpoints":[{"configuration":{"upstreamAuth":{"token":"{{secret}}"}}}]}]}`,
		gamma + `/modules/aim/llm-proxies(\?.*)?$`:                                 `{"content":[],"totalElements":0,"pageElements":0}`,
		gamma + `/modules/edge/configuration/validation$`:                          `{"apps":[{"name":"{{bearer}}","routes":[{"path":"{{jwt}}","outcomes":[{"id":"c1","severity":"FAIL","status":"NOT_MET","apiKey":"{{secret}}"}]}]}]}`,
		gamma + `/modules/edge/daemon-authentication$`:                             `{"methods":{"keyless":true},"certificates":[{"privateKey":"{{secret}}"}]}`,
		`^/management/organizations/[^/]+/environments/[^/]+/instances\?.*$`:       `{"content":[{"id":"gw1","hostname":"{{aws}}","state":"STARTED","last_heartbeat_at":1,"systemProperties":{"password":"{{secret}}"}}],"totalElements":1}`,
		`^/management/organizations/[^/]+/environments/[^/]+/platform/events\?.*$`: `{"content":[{"id":"e1","type":"PUBLISH_API","properties":{"api_id":"api1","deployment_number":"2","api_name":"{{bearer}}"},"user":{"displayName":"{{ghp}}"},"created_at":2}],"totalElements":1}`,
	}}
}
