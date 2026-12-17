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

// L3 canary cases of the wp4-llm groups (07 §3.2 item 8): every read leaf,
// every GET it makes, canaries in the printed fields and under secret keys.

const (
	l3AIM = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim`
	l3V2  = `^/management/v2/organizations/[^/]+/environments/[^/]+`
	l3V1  = `^/management/organizations/[^/]+/environments/[^/]+`

	l3UUID = "3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f"

	// l3Provider is an AIM provider with canaries in printed fields and
	// under secret keys.
	l3Provider = `{"id": "{{sk}}", "name": "{{jwt}}", "slug": "{{ghp}}", "visibility": "{{aws}}",
		"connection": {"type": "{{bearer}}", "targetUri": "{{userinfo-url}}", "headerNames": ["{{sk}}"], "headers": {"Authorization": "{{secret}}"}},
		"authProfileId": "{{query-key-url}}", "apiKey": "{{secret}}",
		"models": [{"id": "{{sk}}", "name": "{{pem}}", "taskType": "{{jwt}}", "pricingOverride": {"inputPer1M": 1, "currency": "{{ghp}}"}, "credentials": {"apiKey": "{{secret}}"}}]}`

	// l3LLMProxy is an LLM proxy with inline-provider secrets.
	l3LLMProxy = `{"id": "{{sk}}", "name": "{{jwt}}", "status": "{{bearer}}", "routing": "{{ghp}}", "modelCount": 1, "contextPath": "{{userinfo-url}}",
		"providers": [{"kind": "inline", "name": "{{aws}}", "target": "{{query-key-url}}", "authentication": {"type": "API_KEY", "headerName": "x", "apiKey": "{{secret}}"}},
		  {"kind": "catalog", "credentials": {"apiKey": "{{secret}}", "bearer": "{{secret}}"}}],
		"resources": [{"configuration": {"clientSecret": "{{secret}}", "authentication": {"token": "{{jwt}}"}}}]}`
)

func init() {
	l3Cases["ai llm-proxy list"] = l3Case{routes: map[string]string{
		l3AIM + `/llm-proxies(\?.*)?$`: `{"content": [` + l3LLMProxy + `], "pageElements": 1, "pageNumber": 0, "totalElements": 1}`,
		l3V2 + `/apis(\?.*)?$`:         `{"data": [{"id": "{{sk}}", "type": "LLM_PROXY", "name": "{{jwt}}", "token": "{{secret}}"}], "pagination": {"totalCount": 1}}`,
	}}
	l3Cases["ai llm-proxy get"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3AIM + `/llm-proxies/[^/]+(\?.*)?$`: l3LLMProxy,
	}}
	l3Cases["ai llm-proxy export"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3AIM + `/llm-proxies/[^/]+/_export(\?.*)?$`: `{"api": {"id": "{{sk}}", "name": "{{jwt}}",
			"endpointGroups": [{"endpoints": [{"configuration": {"authentication": {"apiKey": "{{secret}}"}, "upstreamAuth": {"token": "{{secret}}", "clientSecret": "{{secret}}"}}}]}]},
			"gamma": {"entityId": "{{ghp}}", "providers": [{"auth": {"apiKey": "{{secret}}"}, "target": "{{userinfo-url}}"}]},
			"plans": [{"name": "{{pem}}", "security": {"configuration": {"clientSecret": "{{secret}}"}}}]}`,
	}}
	l3Cases["ai llm-proxy schema"] = l3Case{routes: map[string]string{
		l3AIM + `/llm-proxies/_schema(\?.*)?$`: `{"provider": {"title": "{{jwt}}", "default": "{{sk}}", "properties": {"apiKey": {"default": "{{secret}}"}}},
			"entrypoint": {"description": "{{pem}}"}, "sharedConfiguration": {"password": "{{secret}}"}}`,
	}}
	l3Cases["ai llm-proxy snippet"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3AIM + `/llm-proxies/[^/]+/entrypoints(\?.*)?$`: `{"exposedUrls": ["{{userinfo-url}}"], "paths": [{"path": "{{jwt}}"}], "apiKey": "{{secret}}"}`,
		l3V1 + `/settings(\?.*)?$`:                       `{"portal": {"apikeyHeader": "{{sk}}", "entrypoint": "{{query-key-url}}"}, "clientSecret": "{{secret}}"}`,
	}}
	l3Cases["ai llm-proxy stats"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3V2 + `/apis/[^/]+/analytics/requests-count(\?.*)?$`:         `{"total": 3, "label": "{{jwt}}", "token": "{{secret}}"}`,
		l3V2 + `/apis/[^/]+/analytics/response-status-ranges(\?.*)?$`: `{"ranges": {"100.0-200.0": 1}, "label": "{{sk}}", "apiKey": "{{secret}}"}`,
	}}

	l3Cases["ai provider list"] = l3Case{routes: map[string]string{
		l3AIM + `/providers(\?.*)?$`: `{"data": [` + l3Provider + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`,
	}}
	l3Cases["ai provider get"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3AIM + `/providers/[^/]+(\?.*)?$`: l3Provider,
	}}
	l3Cases["ai provider services"] = l3Case{routes: map[string]string{
		l3AIM + `/providers/_services(\?.*)?$`: `{"services": [{"id": "{{jwt}}", "connectionType": "{{sk}}", "token": "{{secret}}"}], "connectionTypes": [{"type": "{{pem}}"}]}`,
	}}

	l3Cases["ai model list"] = l3Case{routes: map[string]string{
		l3AIM + `/providers/models(\?.*)?$`: `{"data": [{"id": "{{sk}}", "name": "{{jwt}}", "providerName": "{{ghp}}", "taskType": "{{pem}}",
			"pricingOverride": {"inputPer1M": 1, "outputPer1M": 2, "currency": "{{aws}}"}, "apiKey": "{{secret}}"}], "pagination": {"totalCount": 1}}`,
	}}
	l3Cases["ai model get"] = l3Case{args: []string{l3UUID, l3UUID}, routes: map[string]string{
		l3AIM + `/providers/[^/]+/models/[^/]+(\?.*)?$`: `{"id": "{{sk}}", "name": "{{jwt}}", "providerName": "{{userinfo-url}}", "credentials": {"apiKey": "{{secret}}"}}`,
	}}

	l3Cases["ai auth-profile list"] = l3Case{routes: map[string]string{
		l3AIM + `/auth-profiles(\?.*)?$`: `{"data": [{"id": "{{sk}}", "name": "{{jwt}}", "strategy": "{{ghp}}", "serviceId": "{{pem}}", "credentials": {"token": "{{secret}}", "value": "{{secret}}"}}], "pagination": {"totalCount": 1}}`,
	}}
	l3Cases["ai auth-profile get"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3AIM + `/auth-profiles/[^/]+(\?.*)?$`: `{"id": "{{sk}}", "name": "{{jwt}}", "credentialContext": {"headerName": "{{bearer}}", "clientId": "{{aws}}", "tokenUrl": "{{query-key-url}}"},
			"credentials": {"type": "oauth2", "clientSecret": "{{secret}}", "password": "{{secret}}", "serviceAccountKey": "{{pem}}"}}`,
	}}
	l3Cases["ai auth-profile usages"] = l3Case{args: []string{l3UUID}, routes: map[string]string{
		l3AIM + `/auth-profiles/[^/]+/usages(\?.*)?$`: `{"usages": [{"id": "{{sk}}", "name": "{{jwt}}", "family": "provider", "publishedIn": [{"name": "{{pem}}"}], "secret": "{{secret}}"}]}`,
	}}
}
