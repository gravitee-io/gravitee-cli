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

// L3 canary cases of `gctl ai a2a-proxy` (owner: wp5-agent). An A2A proxy
// and its export carry the upstream credentials in plaintext on the wire
// (spike SB-A2A-1).

const (
	a2aBase = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/a2a-proxies`
	l3Proxy = `{"id": "p1", "name": "{{bearer}}", "contextPath": "/a2a/x", "status": "RUNNING",
		"targetUrl": "{{query-key-url}}", "connectionUrl": "{{userinfo-url}}",
		"upstreamAuth": {"type": "bearer", "bearer": {"token": "{{secret}}"}, "basic": {"username": "u", "password": "{{secret}}"}},
		"plans": [{"id": "pl1", "name": "{{jwt}}", "security": {"type": "API_KEY", "configuration": {"apiKey": "{{secret}}"}}}]}`
)

func init() {
	for path, c := range map[string]l3Case{
		"ai a2a-proxy list": {routes: map[string]string{a2aBase + `(\?.*)?$`: `{"content": [` + l3Proxy + `], "pageElements": 1, "pageNumber": 0, "totalElements": 1}`}},
		"ai a2a-proxy get":  {args: []string{"p1"}, routes: map[string]string{a2aBase + `/p1$`: l3Proxy}},
		"ai a2a-proxy agent-options": {routes: map[string]string{a2aBase + `/_agent-options$`: `[{"id": "a1", "name": "{{bearer}}",
			"endpointUrls": ["{{userinfo-url}}", "{{query-key-url}}"], "token": "{{secret}}"}]`}},
		"ai a2a-proxy export": {args: []string{"p1"}, routes: map[string]string{a2aBase + `/p1/_export$`: `{"api": {"id": "p1", "name": "{{bearer}}",
			"endpointGroups": [{"name": "g", "endpoints": [{"name": "e", "type": "a2a-proxy", "configuration": {"target": "{{userinfo-url}}",
				"upstreamAuth": {"type": "bearer", "bearer": {"token": "{{secret}}"}}}}]}],
			"properties": [{"key": "token", "value": "{{secret}}"}], "flows": [{"request": [{"policy": "transform-headers",
				"configuration": {"addHeaders": [{"name": "Authorization", "value": "{{bearer}}"}]}}]}]},
			"plans": [{"name": "{{jwt}}"}], "members": [{"displayName": "{{sk}}"}], "gamma": {"entityId": "{{ghp}}"}}`}},
	} {
		l3Cases[path] = c
	}
}
