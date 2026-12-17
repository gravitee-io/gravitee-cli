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

package approval_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

func fakeCounter(fake *gammafake.Server) func(string) int {
	return func(method string) int {
		n := 0

		for _, req := range fake.MutatingRequests() {
			if req.Method == method {
				n++
			}
		}

		return n
	}
}

func planNotes(t *testing.T, r leaftest.Result) string {
	t.Helper()

	notes, _ := leaftest.JSON(t, r)["notes"].([]any)
	b, _ := json.Marshal(notes)

	return string(b)
}

// A saved notification's whole life against the routing fake:
// capabilities → create → second create exit 6 (no POST) → get → a real
// change (one PUT, read back) → the same again unchanged (no PUT) → a rule
// that sends to it → delete refused without its token, its plan naming the
// rule → confirmed → second delete exit 5 (no DELETE) → get exit 5.
func TestNotificationLifeCycleAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
	count := fakeCounter(fake)

	if r := leaftest.Run(t, c, "", false, "approval", "notification", "capabilities", "-o", "json"); r.Err != nil ||
		leaftest.JSON(t, r)["emailEnabled"] != false {
		t.Fatalf("capabilities: %v %s", r.Err, r.Stdout)
	}

	nf := file(t, `{"name":"dr-notif","channel":"EMAIL","target":"ops@example.com","events":["HITL_APPROVED"],"enabled":false}`)

	r := leaftest.Run(t, c, "", false, "approval", "notification", "create", "-f", nf, "-o", "json")
	id, _ := leaftest.JSON(t, r)["id"].(string)

	if r.Err != nil || id == "" {
		t.Fatalf("create: %v %s", r.Err, r.Stderr)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "notification", "create", "-f", nf); r.Code() != 6 || count(http.MethodPost) != 1 {
		t.Fatalf("second create: exit %d, POSTs %d", r.Code(), count(http.MethodPost))
	}

	if r = leaftest.Run(t, c, "", false, "approval", "notification", "get", id, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["target"] != "ops@example.com" {
		t.Fatalf("get: %v %s", r.Err, r.Stdout)
	}

	rename := file(t, `{"name":"dr-notif-2","events":["HITL_APPROVED","HITL_REJECTED"]}`)
	if r = leaftest.Run(t, c, "", false, "approval", "notification", "update", id, "-f", rename, "-o", "json"); r.Err != nil ||
		leaftest.JSON(t, r)["status"] != "updated" || count(http.MethodPut) != 1 {
		t.Fatalf("update: %v, PUTs %d", r.Err, count(http.MethodPut))
	}

	if r = leaftest.Run(t, c, "", false, "approval", "notification", "update", id, "-f", rename, "-o", "json"); r.Err != nil ||
		leaftest.JSON(t, r)["status"] != "unchanged" || count(http.MethodPut) != 1 {
		t.Fatalf("second update: %v, PUTs %d", r.Err, count(http.MethodPut))
	}

	rule := fmt.Sprintf(`{"name":"dr-rule","enabled":false,"toolPattern":"dr_tool","priority":100,"notifications":{"mode":"INHERIT","destinationIds":[%q]}}`, id)
	if r = leaftest.Run(t, c, "", false, "approval", "rule", "create", "-f", file(t, rule), "-o", "json"); r.Err != nil {
		t.Fatalf("rule create: %v %s", r.Err, r.Stderr)
	}

	notificationDeleteAgainstTheFake(t, c, id, count)
}

func notificationDeleteAgainstTheFake(t *testing.T, c client.GraviteeClient, id string, count func(string) int) {
	t.Helper()

	if r := leaftest.Run(t, c, "", false, "approval", "notification", "delete", id); r.Code() != 2 || count(http.MethodDelete) != 0 {
		t.Fatalf("delete without a token: exit %d, DELETEs %d", r.Code(), count(http.MethodDelete))
	}

	r := leaftest.Run(t, c, "", false, "approval", "notification", "delete", id, "--dry-run", "-o", "json")
	token, _ := leaftest.JSON(t, r)["confirmToken"].(string)

	if notes := planNotes(t, r); !strings.Contains(notes, "1 approval rule(s) send to this notification: dr-rule (") {
		t.Fatalf("delete plan notes = %s", notes)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "notification", "delete", id, "--confirm", token, "-o", "json"); r.Err != nil ||
		leaftest.JSON(t, r)["status"] != "deleted" {
		t.Fatalf("delete: %v %s", r.Err, r.Stderr)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "notification", "delete", id, "--confirm", token); r.Code() != 5 || count(http.MethodDelete) != 1 {
		t.Fatalf("second delete: exit %d, DELETEs %d", r.Code(), count(http.MethodDelete))
	}

	if r = leaftest.Run(t, c, "", false, "approval", "notification", "get", id); r.Code() != 5 {
		t.Fatalf("get after delete: exit %d", r.Code())
	}
}

// The delete plan names only the managed INHERIT rules that select the id,
// counts the rules it cannot check, and says so when the rules cannot be
// read (the delete itself is not blocked by that read).
func TestNotificationDeletePlanNotes(t *testing.T) {
	stored := `{"id":"n1","name":"dr-notif","channel":"EMAIL","target":"ops@example.com","events":["HITL_APPROVED"],"version":1}`
	rules := `{"data":[` +
		`{"id":"r1","name":"inherits","canManage":true,"notifications":{"mode":"INHERIT","destinationIds":["n0","n1"]}},` +
		`{"id":"r2","name":"unrelated","canManage":true,"notifications":{"mode":"INHERIT","destinationIds":["n2"]}},` +
		`{"id":"r3","name":"override","canManage":true,"notifications":{"mode":"OVERRIDE","destinationIds":["n1"]}},` +
		`{"id":"r4","name":"hidden","canManage":false,"notifications":{"mode":"INHERIT","destinationIds":[]}}` +
		`],"pagination":{"page":1,"perPage":100,"totalCount":4}}`

	for name, tc := range map[string]struct {
		rules leaftest.Route
		want  []string
	}{
		"selecting and unmanaged": {leaftest.R("GET", `approval-rules\?`, rules), []string{"1 approval rule(s) send to this notification: inherits (r1);", "1 approval rule(s) you do not manage"}},
		"none":                    {leaftest.R("GET", `approval-rules\?`, emptyPage), nil},
		"unreadable":              {leaftest.E("GET", `approval-rules\?`, 403, `{"message":"forbidden","http_status":403}`), []string{"could not be read"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := leaftest.New(leaftest.R("GET", "approval-notifications/n1$", stored), tc.rules)

			r := leaftest.Run(t, s, "", false, "approval", "notification", "delete", "n1", "--dry-run", "-o", "json")
			if r.Err != nil || len(s.Mutating()) != 0 {
				t.Fatalf("dry run: %v, mutating %v", r.Err, s.Mutating())
			}

			notes := planNotes(t, r)
			for _, w := range tc.want {
				if !strings.Contains(notes, w) {
					t.Fatalf("notes %s lack %q", notes, w)
				}
			}

			if tc.want == nil && notes != "[]" && notes != "null" {
				t.Fatalf("notes = %s, want none", notes)
			}

			if strings.Contains(notes, "unrelated") || strings.Contains(notes, "override") || strings.Contains(notes, "forbidden") {
				t.Fatalf("notes name a rule that does not select it, or server text: %s", notes)
			}
		})
	}
}

// approval export against the fake: the file holds what the server
// exported (the same ids), rows counts them, the file is 0600 and stdout
// carries no row.
func TestExportAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
	out := filepath.Join(t.TempDir(), "approvals.json")

	r := leaftest.Run(t, c, "", false, "approval", "export", "-f", out, "--status", "PENDING", "-o", "json")
	if r.Err != nil {
		t.Fatalf("export: %v", r.Err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}

	var rows []map[string]any
	if err := json.Unmarshal(data, &rows); err != nil || len(rows) != 1 || rows[0]["id"] != "ap-pending" {
		t.Fatalf("file = %s (%v)", data, err)
	}

	res := leaftest.JSON(t, r)
	if res["rows"] != float64(1) || res["bytes"] != float64(len(data)) || strings.Contains(r.Stdout, "ap-pending") {
		t.Fatalf("result = %s", r.Stdout)
	}

	if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v (%v)", info.Mode(), err)
	}
}
