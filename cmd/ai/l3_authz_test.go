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

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
)

// L3 canary cases for the authz read leaves. Every template puts corpus
// secret shapes in printed fields and under secret keys.

const az = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz`

const azPolicy = `{"id": "11111111-1111-4111-8111-111111111111", "name": "{{sk}}", "policyType": "MCP", "status": "DEPLOYED", "entityId": "{{jwt}}",
	"policyText": "permit(principal in Group::\"{{sk}}\", action == Action::\"{{bearer}}\", resource);",
	"token": "{{secret}}", "targets": ["{{ghp}}"]}`

const azEntity = `{"id": "i-1", "entityId": "{{sk}}", "entityType": "MCPTool", "kind": "RESOURCE", "displayName": "{{jwt}}",
	"source": "{{aws}}", "active": true, "attributes": {"apiKey": "{{secret}}", "clientSecret": "{{secret}}", "note": "{{bearer}}"},
	"parents": [{"entityType": "MCPServer", "entityId": "{{ghp}}"}]}`

const azPDP = `{"id": "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "name": "{{sk}}", "status": "PUBLISHED", "strict": false, "targetPdpId": "{{jwt}}", "tag": "{{aws}}",
	"password": "{{secret}}"}`

const azScimConn = `{"id": "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "name": "{{sk}}", "slug": "{{ghp}}", "baseUrl": "{{userinfo-url}}", "authType": "BEARER",
	"authPrincipal": "{{bearer}}", "token": "{{secret}}", "tokenEndpoint": "{{query-key-url}}", "enabled": false, "scope": "BOTH"}`

const azRun = `{"id": "77777777-7777-4777-8777-777777777777", "connectionId": "{{sk}}", "kind": "SYNC", "status": "FAILED", "error": "{{bearer}}", "processed": 1,
	"warnings": ["{{jwt}}"], "skippedEntries": [{"entityId": "{{ghp}}", "scimId": "{{aws}}"}], "accessToken": "{{secret}}"}`

const azSchema = `{"id": "55555555-5555-4555-8555-555555555555", "name": "{{sk}}", "schema": "entity {{jwt}};", "targets": ["{{ghp}}"], "parses": true,
	"warnings": ["{{bearer}}"], "privateKey": "{{pem}}"}`

const azImpact = `{"broken": [{"id": "{{sk}}", "name": "{{jwt}}", "message": "{{bearer}}"}], "brokenTotal": 1, "fixed": [], "fixedTotal": 0,
	"conflicts": [{"key": "{{ghp}}", "kind": "{{aws}}"}], "apiKey": "{{secret}}"}`

func init() {
	list := func(item string) string { return `{"data": [` + item + `], "page": 1, "perPage": 10, "total": 1}` }
	array := func(item string) string { return `[` + item + `]` }

	cases := map[string]l3Case{
		"ai authz policy list": {routes: map[string]string{az + `/policies(\?.*)?$`: list(azPolicy)}},
		"ai authz policy get":  {routes: map[string]string{az + `/policies/11111111-1111-4111-8111-111111111111(\?.*)?$`: azPolicy}, args: []string{"11111111-1111-4111-8111-111111111111"}},
		"ai authz policy validate": {
			routes: map[string]string{az + `/policies/validate(\?.*)?$`: `{"valid": true, "violations": [{"id": "{{sk}}", "name": "{{jwt}}",
				"message": "{{bearer}}", "target": "{{ghp}}", "token": "{{secret}}"}]}`},
			args: []string{"--text-file", "testdata/authz/harmless.gapl"},
		},
		"ai authz check": {
			routes: map[string]string{az + `/evaluate(\?.*)?$`: `{"results": [{"decision": "PERMIT", "reasons": ["{{sk}}", "{{jwt}}"],
				"errors": ["{{bearer}}"], "secret": "{{secret}}"}]}`},
			args: []string{"--principal", `User::"u1"`, "--action", "a.b", "--resource", `MCPTool::"a.b"`},
		},
		"ai authz lint": {routes: map[string]string{
			az + `/entities(\?.*)?$`: list(azEntity),        // the groups a GAPL-001 finding is checked against
			az + `/policies(\?.*)?$`: list(azPolicy)}, args: []string{"--all-deployed"}},
		"ai authz entity list": {routes: map[string]string{az + `/entities(\?.*)?$`: list(azEntity)}},
		"ai authz entity get":  {routes: map[string]string{az + `/entities/e1(\?.*)?$`: azEntity}, args: []string{"e1"}},
		"ai authz entity facets": {routes: map[string]string{az + `/entities/_facets(\?.*)?$`: `{"entityTypes": ["{{sk}}", "{{jwt}}"],
			"sources": ["{{bearer}}", "{{ghp}}"], "token": "{{secret}}"}`}},
		"ai authz pdp list":          {routes: map[string]string{az + `/pdps(\?.*)?$`: array(azPDP)}},
		"ai authz pdp get":           {routes: map[string]string{az + `/pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd(\?.*)?$`: azPDP}, args: []string{"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}},
		"ai authz pdp sharding-tags": {routes: map[string]string{az + `/pdps/sharding-tags(\?.*)?$`: `["{{sk}}", "{{jwt}}", "{{bearer}}", "{{ghp}}"]`}},
		"ai authz pdp endpoint list": {routes: map[string]string{az + `/pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints(\?.*)?$`: `[{"id": "e-1", "name": "{{sk}}",
			"path": "{{jwt}}", "wellKnownPath": "{{bearer}}", "targetPdpId": "{{ghp}}", "secret": "{{secret}}"}]`}, args: []string{"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}},
		"ai authz schema base get": {routes: map[string]string{az + `/schema(\?.*)?$`: `{"schema": "entity {{jwt}}; // {{bearer}} {{sk}}",
			"apiKey": "{{secret}}"}`}},
		"ai authz schema validate": {routes: map[string]string{az + `/schema/validate(\?.*)?$`: `{"valid": true, "errors": ["{{sk}}", "{{jwt}}",
			"{{bearer}}"], "token": "{{secret}}"}`}, args: []string{"-f", "testdata/authz/schema.txt"}},
		"ai authz schema list":          {routes: map[string]string{az + `/schemas(\?.*)?$`: array(azSchema)}},
		"ai authz schema get":           {routes: map[string]string{az + `/schemas(\?.*)?$`: array(azSchema)}, args: []string{"55555555-5555-4555-8555-555555555555"}},
		"ai authz schema impact":        {routes: map[string]string{az + `/schemas/impact(\?.*)?$`: azImpact}, args: []string{"--name", "n", "--schema-file", "testdata/authz/schema.txt", "--target", "t"}},
		"ai authz schema delete-impact": {routes: map[string]string{az + `/schemas/55555555-5555-4555-8555-555555555555/delete-impact(\?.*)?$`: azImpact}, args: []string{"55555555-5555-4555-8555-555555555555"}},
		"ai authz principals sync-status": {routes: map[string]string{az + `/users/sync(\?.*)?$`: `{"jobId": "j-1", "status": "FAILED",
			"error": "{{bearer}}", "skipped": [{"entityId": "{{sk}}", "message": "{{jwt}}"}], "clientSecret": "{{secret}}"}`}},
		"ai authz scim connection list": {routes: map[string]string{az + `/scim/connections(\?.*)?$`: array(azScimConn)}},
		"ai authz scim connection get":  {routes: map[string]string{az + `/scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc(\?.*)?$`: azScimConn}, args: []string{"cccccccc-cccc-4ccc-8ccc-cccccccccccc"}},
		"ai authz scim connection capabilities": {routes: map[string]string{az + `/scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_capabilities(\?.*)?$`: `{"outcome": "FAILED",
			"detail": "{{bearer}} {{userinfo-url}}", "authenticationSchemes": [{"name": "{{sk}}", "type": "{{jwt}}"}], "token": "{{secret}}"}`},
			args: []string{"cccccccc-cccc-4ccc-8ccc-cccccccccccc"}},
		"ai authz scim connection limits": {routes: map[string]string{az + `/scim/connections/_limits(\?.*)?$`: `{"maxSyncLimit": 1000,
			"note": "{{bearer}} {{sk}}", "password": "{{secret}}"}`}},
		"ai authz scim run list":    {routes: map[string]string{az + `/scim/syncs/runs(\?.*)?$`: list(azRun)}},
		"ai authz scim run get":     {routes: map[string]string{az + `/scim/syncs/runs/77777777-7777-4777-8777-777777777777(\?.*)?$`: azRun}, args: []string{"77777777-7777-4777-8777-777777777777"}},
		"ai authz scim sync status": {routes: map[string]string{az + `/scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc(\?.*)?$`: azRun}, args: []string{"cccccccc-cccc-4ccc-8ccc-cccccccccccc"}},
	}

	for path, c := range cases {
		l3Cases[path] = c
	}
}

// TestL3AuthzCasesAreNotRefused: every authz L3 case must reach the fake
// and serve canaries. A case refused with a usage error (for example a
// non-UUID id after) passes the generic L3 check while proving nothing,
// so the authz cases may not rely on that exemption.
func TestL3AuthzCasesAreNotRefused(t *testing.T) {
	n := 0

	for path, c := range l3Cases {
		if !strings.HasPrefix(path, "ai authz ") {
			continue
		}

		n++

		t.Run(path, func(t *testing.T) {
			t.Cleanup(aicmd.ResetSecrets)

			_, served, _, err := runL3(t, path, c, "json")
			if err != nil && clierr.Classify(err).Code == clierr.CodeUsage {
				t.Fatalf("refused before any call: %v", err)
			}

			if len(served.Values()) == 0 {
				t.Fatal("served no canary")
			}
		})
	}

	if n < 26 {
		t.Fatalf("only %d authz L3 cases", n)
	}
}
