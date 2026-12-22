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

package deployable_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/clierr"
)

// alertCreateServer answers an alert create whose read-back is stored.
func alertCreateServer(stored string) *aioptest.Server {
	return aioptest.New().
		JSON("GET", depP+"/alerts/status", `{"alertEngineLicensed":true}`).
		JSON("GET", depP+"/alerts", `[]`).
		JSON("POST", depP+"/alerts", `{"id":"al9"}`).
		JSON("GET", depP+"/alerts/al9", stored)
}

const notifierAlert = `{"name":"slow","severity":"INFO","source":"REQUEST","type":"MISSING_DATA",` +
	`"conditions":[{"type":"MISSING_DATA","duration":5,"timeUnit":"MINUTES"}],` +
	`"notifications":[{"type":"email-notifier","configuration":"{\"to\": \"ops@example.com\", \"subject\": \"slow\"}"}]}`

// The server re-serialises a notifier configuration (a JSON string) and
// adds defaults: the read-back still holds what was sent, so the create
// is "created", not exit 6.
func TestAlertCreateComparesNotifierConfigAsADocument(t *testing.T) {
	stored := `{"id":"al9","name":"slow","severity":"INFO","enabled":true,"source":"REQUEST","type":"MISSING_DATA",` +
		`"conditions":[{"type":"MISSING_DATA","duration":5,"timeUnit":"MINUTES"}],"dampening":{"mode":"STRICT_COUNT"},` +
		`"notifications":[{"type":"email-notifier","configuration":"{\"subject\":\"slow\",\"to\":\"ops@example.com\"}","period":[]}]}`

	r := aioptest.Run(t, alertCreateServer(stored), "deployable", "alert", "create", api, "-f", file(t, notifierAlert), "-o", "json")
	if r.Err != nil {
		t.Fatalf("create: %v", r.Err)
	}

	if res := aioptest.DecodeJSON(t, r); res["status"] != "created" || res["id"] != "al9" {
		t.Fatalf("result %v", res)
	}
}

// A field the server really drops is exit 6 with the created status, the
// new id and the dropped path, so the caller does not retry the create.
func TestAlertCreateNamesTheDroppedField(t *testing.T) {
	stored := `{"id":"al9","name":"slow","severity":"INFO","source":"REQUEST","type":"MISSING_DATA",` +
		`"conditions":[{"type":"MISSING_DATA","duration":5,"timeUnit":"MINUTES"}]}`

	r := aioptest.Run(t, alertCreateServer(stored), "deployable", "alert", "create", api, "-f", file(t, notifierAlert), "-o", "json")

	ce, ok := clierr.As(r.Err)
	if !ok || ce.Code != clierr.CodeConflict || ce.TechnicalCode != aiop.TechStoredDifferently {
		t.Fatalf("err %v", r.Err)
	}

	d, _ := ce.Details.(map[string]any)
	if d["id"] != "al9" || d["created"] != true || !strings.Contains(ce.Message, "notifications") {
		t.Fatalf("details %v, message %q", d, ce.Message)
	}
}

// AIM serves alerts on MCP proxies only: on an LLM or A2A proxy the alert
// routes answer 404 "MCP proxy [...] not found". gctl says so with exit 8;
// on an MCP proxy (or an id that is not an API) the 404 stays exit 5.
func TestAlertsOnANonMCPProxyExit8(t *testing.T) {
	for typ, code := range map[string]int{"LLM_PROXY": 8, "A2A_PROXY": 8, "MCP_PROXY": 5} {
		srv := aioptest.New().
			Status("GET", depP+"/alerts", 404, `{"message":"MCP proxy [a1] not found","http_status":404}`).
			Status("GET", depP+"/alerts/status", 404, `{"message":"MCP proxy [a1] not found","http_status":404}`).
			JSON("GET", apiP, `{"id":"a1","type":"`+typ+`","definitionVersion":"V4"}`)

		for _, args := range [][]string{
			{"alert", "list", api},
			{"alert", "info", api, "--status"},
			{"alert", "create", api, "-f", file(t, notifierAlert)},
		} {
			r := aioptest.Run(t, srv, append([]string{"deployable"}, args...)...)
			if r.Code != code || len(srv.Mutating()) != 0 {
				t.Fatalf("%s %v: exit %d, mutating %v", typ, args, r.Code, srv.Mutating())
			}
		}
	}
}
