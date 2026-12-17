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

import (
	"os"
	"path/filepath"
)

// L3 canary cases of `gctl ai agent` (owner: wp5-agent). Printed fields get
// pattern-shaped canaries (bearer, jwt, sk, userinfo and query-key URLs);
// {{secret}} sits under secret keys only.

const (
	agentBase = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/agents`
	// l3Agent is one agent carrying canaries in printed and secret fields.
	l3Agent = `{"id": "a1", "kind": "agent", "catalogState": "REGISTERED", "switchState": "RUNNING", "canStop": true,
		"sourceName": "{{sk}}", "entityId": "{{ghp}}",
		"definition": {"name": "{{bearer}}", "description": "{{jwt}}", "a2aCard": "{{userinfo-url}}",
			"instructions": "{{query-key-url}}", "metadata": {"apiKey": "{{secret}}", "note": "{{aws}}"}},
		"clientSecret": "{{secret}}", "token": "{{secret}}"}`
)

// l3CardFile is the card the parse case reads (any JSON object will do: the
// fake answers the canary template).
func l3CardFile() string {
	dir, err := os.MkdirTemp("", "gctl-l3-card-")
	if err != nil {
		return ""
	}

	p := filepath.Join(dir, "card.json")
	_ = os.WriteFile(p, []byte(`{"name":"card","url":"https://agents.example.com/a"}`), 0o600)

	return p
}

func init() {
	page := `{"data": [` + l3Agent + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`

	for path, c := range map[string]l3Case{
		"ai agent list":          {routes: map[string]string{agentBase + `(\?.*)?$`: page}},
		"ai agent get":           {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1$`: l3Agent}},
		"ai agent filter-values": {routes: map[string]string{agentBase + `/_filterValues$`: `{"sources": [{"id": "s1", "name": "{{bearer}}"}], "sponsors": [{"id": "u1", "name": "{{jwt}}"}], "catalogStates": ["REGISTERED"], "riskClassifications": ["HIGH"], "secret": "{{secret}}"}`}},
		"ai agent switch": {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1/switch$`: `{"stored": "RUNNING", "state": "RUNNING",
			"levers": [{"lever": "A2A_PROXY", "stopApplies": true, "pulled": false, "proxyName": "{{bearer}}", "proxyId": "p1", "password": "{{secret}}"},
			{"lever": "PROVIDER", "stopApplies": false, "pulled": false, "sourceName": "{{sk}}"}]}`}},
		"ai agent lineage": {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1/lineage\?from=\d+&to=\d+$`: `{"trafficKnown": true,
			"nodes": [{"id": "agent:a1", "name": "{{bearer}}"}, {"id": "api:p1", "name": "{{userinfo-url}}"}], "edges": [], "accessToken": "{{secret}}"}`}},
		"ai agent subscriptions": {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1/gateway-subscriptions$`: `{"application": {"id": "app1", "name": "{{jwt}}"},
			"subscriptions": [{"proxy": {"id": "p1", "name": "{{bearer}}"}, "apiKey": "{{secret}}"}]}`}},
		"ai agent identity get": {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1/identity$`: `{"source": "ACCESS_MANAGEMENT",
			"clientId": "{{sk}}", "accessManagementUrl": "{{userinfo-url}}", "application": {"id": "app1", "name": "{{bearer}}"}, "clientSecret": "{{secret}}"}`}},
		"ai agent identity suggest": {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1/identity/suggestion$`: `{"clientId": "{{ghp}}",
			"issuerUrl": "{{query-key-url}}", "provider": {"id": "i1", "name": "{{jwt}}", "issuerUrl": "{{userinfo-url}}"}, "secret": "{{secret}}"}`}},
		"ai agent identity am-clients": {args: []string{"a1"}, routes: map[string]string{agentBase + `/a1/identity/access-management/clients$`: `[
			{"identityId": "c1", "name": "{{bearer}}", "description": "{{jwt}}", "clientId": "{{sk}}", "clientSecret": "{{secret}}"}]`}},
		"ai agent card parse": {args: []string{"-f", l3CardFile()}, routes: map[string]string{agentBase + `/_parseCard$`: `{"name": "{{bearer}}",
			"description": "{{jwt}}", "a2aCard": "{{userinfo-url}}", "entrypoints": [{"protocol": "A2A", "url": "{{query-key-url}}"}], "metadata": {"token": "{{secret}}"}}`}},
	} {
		l3Cases[path] = c
	}
}
