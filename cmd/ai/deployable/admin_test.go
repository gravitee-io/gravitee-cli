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
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// adminServer adds the notification, alert update/events, group and alert
// reference routes to the store's fake (platform completion: the leaves
// P11.5 proves live get the same contract in unit tests).
func (s *depStore) adminServer() *aioptest.Server {
	srv := s.server()

	generic := func() []any {
		l, _ := s.sections["notifications"]["generic"].([]any)

		return l
	}

	srv.Handle("POST", depP+"/notifications/generic", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		b["id"] = "n1"
		s.mu.Lock()
		s.sections["notifications"]["generic"] = append(generic(), b)
		s.mu.Unlock()

		return 200, s.js(b)
	})
	srv.Handle("PUT", depP+"/notifications/generic/n1", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		b["id"] = "n1"
		s.mu.Lock()
		s.sections["notifications"]["generic"] = []any{b}
		s.mu.Unlock()

		return 200, s.js(b)
	})
	srv.Handle("DELETE", depP+"/notifications/generic/n1", func(string, []byte) (int, string) {
		s.mu.Lock()
		s.sections["notifications"]["generic"] = []any{}
		s.mu.Unlock()

		return 204, ``
	})
	srv.Handle("PUT", depP+"/alerts/al1", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		b["id"] = "al1"
		s.alerts = []map[string]any{b}

		return 200, s.js(b)
	})
	srv.JSON("GET", depP+`/alerts/al1/events\?.*`, `{"data":[{"createdAt":1,"message":"fired"}],"page":1,"perPage":10,"totalCount":1,"pageCount":1}`)
	srv.JSON("GET", aioptest.AIMBase+"/deployable/groups", `[{"id":"g1","name":"devs"}]`)
	srv.JSON("GET", depP+"/groups/members", `[{"groupId":"g1","groupName":"devs","members":[]}]`)
	srv.JSON("GET", depP+"/groups/g1/members", `{"data":[{"id":"u1","displayName":"dev","roleName":"USER"}],"pagination":{"page":1}}`)
	srv.JSON("GET", depP+"/alerts/catalog", `{"rules":[]}`)
	srv.JSON("GET", depP+"/alerts/notifiers", `[{"id":"webhook","name":"Webhook"}]`)
	srv.JSON("GET", depP+"/alerts/notifiers/webhook/schema", `{"type":"object"}`)
	srv.JSON("GET", depP+"/alerts/values/plans", `[{"id":"p1","value":"gold"}]`)

	return srv
}

func runAdmin(t *testing.T, st *depStore, args ...string) (aioptest.Result, *aioptest.Server) {
	t.Helper()

	srv := st.adminServer()

	return aioptest.Run(t, srv, append([]string{"deployable"}, args...)...), srv
}

func TestNotificationLifecycle(t *testing.T) {
	st := newStore()
	n1 := file(t, `{"name":"ops","notifier":"default-webhook","config":"https://example.com/hook","hooks":["API_STARTED"]}`)

	r, srv := runAdmin(t, st, "notification", "add", api, "-f", n1, "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "added" || len(srv.Mutating()) != 1 {
		t.Fatalf("add: %v %s", r.Err, r.Stdout)
	}

	if r, srv = runAdmin(t, st, "notification", "add", api, "-f", n1, "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "exists" || len(srv.Mutating()) != 0 {
		t.Fatalf("add re-run: %v %v", r.Err, srv.Mutating())
	}

	n2 := file(t, `{"name":"ops","notifier":"default-webhook","config":"https://example.com/hook","hooks":["API_STARTED","API_STOPPED"]}`)
	if r, srv = runAdmin(t, st, "notification", "update", api, "n1", "-f", n2, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 1 {
		t.Fatalf("update: %v %v", r.Err, srv.Mutating())
	}

	if r, srv = runAdmin(t, st, "notification", "update", api, "n1", "-f", n2, "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "unchanged" || len(srv.Mutating()) != 0 {
		t.Fatal("update re-run sent a write")
	}

	if r, _ = runAdmin(t, st, "notification", "update", api, "n9", "-f", n2); r.Code != 5 {
		t.Fatalf("update of an unknown notification: %d", r.Code)
	}

	// remove is dangerous: refused without a token, nothing sent.
	r, srv = runAdmin(t, st, "notification", "remove", api, "n1", "-o", "json")
	if r.Code != 2 || len(srv.Mutating()) != 0 || aioptest.PlanTier(t, r) != "dangerous" {
		t.Fatalf("remove without a token: %d %v", r.Code, srv.Mutating())
	}

	if r, _ = runAdmin(t, st, "notification", "remove", api, "n1", "--confirm", aioptest.Token(t, r), "-o", "json"); r.Err != nil {
		t.Fatalf("remove: %v", r.Err)
	}

	if r, _ = runAdmin(t, st, "notification", "remove", api, "n1"); r.Code != 5 {
		t.Fatalf("remove of a removed notification: %d", r.Code)
	}
}

func TestNotificationInputIsChecked(t *testing.T) {
	st := newStore()

	for name, body := range map[string]string{
		"unknown field": `{"name":"a","notifier":"n","secretSauce":1}`,
		"no notifier":   `{"name":"a"}`,
		"mask":          `{"name":"a","notifier":"n","config":"********"}`,
		"not an object": `[1]`,
	} {
		if r, srv := runAdmin(t, st, "notification", "add", api, "-f", file(t, body)); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, %d call(s)", name, r.Code, len(srv.Calls()))
		}
	}

	if r, srv := runAdmin(t, st, "notification", "add", api); r.Code != 2 || len(srv.Calls()) != 0 {
		t.Errorf("no -f: exit %d", r.Code)
	}
}

func TestAlertUpdateGetEvents(t *testing.T) {
	st := newStore()
	st.alerts = []map[string]any{{"id": "al1", "name": "slow", "severity": "INFO", "source": "REQUEST", "type": "MISSING_DATA",
		"conditions": []any{map[string]any{"type": "MISSING_DATA"}}}}

	upd := file(t, `{"name":"slow","severity":"WARNING","source":"REQUEST","type":"MISSING_DATA","conditions":[{"type":"MISSING_DATA"}]}`)

	r, srv := runAdmin(t, st, "alert", "update", api, "al1", "-f", upd, "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["severity"] != "WARNING" || len(srv.Mutating()) != 1 {
		t.Fatalf("update: %v %s", r.Err, r.Stdout)
	}

	if r, srv = runAdmin(t, st, "alert", "update", api, "al1", "-f", upd, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("update re-run sent a write")
	}

	if r, _ = runAdmin(t, st, "alert", "get", api, "al1", "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["name"] != "slow" {
		t.Fatalf("get: %v", r.Err)
	}

	if r, _ = runAdmin(t, st, "alert", "events", api, "al1", "-o", "json"); r.Err != nil || !strings.Contains(r.Stdout, "fired") {
		t.Fatalf("events: %v %s", r.Err, r.Stdout)
	}

	if r, _ = runAdmin(t, st, "alert", "list", api, "-o", "json"); r.Err != nil || !strings.Contains(r.Stdout, "al1") {
		t.Fatalf("list: %v", r.Err)
	}

	for name, body := range map[string]string{
		"bad severity":  `{"name":"a","severity":"LOUD","source":"REQUEST","type":"T","conditions":[]}`,
		"no conditions": `{"name":"a","severity":"INFO","source":"REQUEST","type":"T"}`,
		"no type":       `{"name":"a","severity":"INFO","source":"REQUEST"}`,
		"unknown field": `{"name":"a","severity":"INFO","source":"REQUEST","type":"T","conditions":[],"x":1}`,
		"mask":          `{"name":"a","severity":"INFO","source":"REQUEST","type":"T","conditions":[{"secret":"********"}]}`,
	} {
		if r, srv := runAdmin(t, st, "alert", "update", api, "al1", "-f", file(t, body)); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, %d call(s)", name, r.Code, len(srv.Calls()))
		}
	}
}

func TestAlertInfoChoices(t *testing.T) {
	st := newStore()

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--status"}, "alertEngineLicensed"},
		{[]string{"--catalog"}, "rules"},
		{[]string{"--notifiers"}, "webhook"},
		{[]string{"--notifiers", "--schema", "webhook"}, `"object"`},
		{[]string{"--values", "plans"}, "gold"},
	} {
		if r, _ := runAdmin(t, st, append([]string{"alert", "info", api, "-o", "json"}, c.args...)...); r.Err != nil || !strings.Contains(r.Stdout, c.want) {
			t.Errorf("%v: %v %s", c.args, r.Err, r.Stdout)
		}
	}

	for _, args := range [][]string{{"--status", "--schema", "x"}, {"--values", "nope"}} {
		if r, srv := runAdmin(t, st, append([]string{"alert", "info", api}, args...)...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: exit %d", args, r.Code)
		}
	}
}

func TestGroupReads(t *testing.T) {
	st := newStore()

	if r, _ := runAdmin(t, st, "groups", "-o", "json"); r.Err != nil || !strings.Contains(r.Stdout, "devs") {
		t.Fatalf("groups: %v %s", r.Err, r.Stdout)
	}

	if r, _ := runAdmin(t, st, "group", "members", api, "-o", "json"); r.Err != nil || !strings.Contains(r.Stdout, `"groupId"`) {
		t.Fatalf("group members: %v %s", r.Err, r.Stdout)
	}

	if r, _ := runAdmin(t, st, "group", "members", api, "--group", "g1", "-o", "json"); r.Err != nil || !strings.Contains(r.Stdout, `"roleName"`) {
		t.Fatalf("group members --group: %v %s", r.Err, r.Stdout)
	}

	if r, _ := runAdmin(t, st, "metadata", "list", api, "-o", "json"); r.Err != nil || !strings.Contains(r.Stdout, "email-support") {
		t.Fatalf("metadata list: %v", r.Err)
	}

	if r, srv := runAdmin(t, st, "metadata", "list", api, "--page", "0"); r.Code != 2 || len(srv.Calls()) != 0 {
		t.Fatalf("metadata list --page 0: %d", r.Code)
	}
}

func TestAuditBounds(t *testing.T) {
	st := newStore()

	for _, args := range [][]string{
		{"--from", "2026-01-01T00:00:00Z", "--to", "1767312000000"},
		{"--from", "1767225600000"},
	} {
		if r, _ := runAdmin(t, st, append([]string{"audit", api, "-o", "json"}, args...)...); r.Err != nil {
			t.Errorf("%v: %v", args, r.Err)
		}
	}

	for _, args := range [][]string{
		{"--from", "2026-02-01T00:00:00Z", "--to", "2026-01-01T00:00:00Z"},
		{"--to", "-5"},
		{"--page", "0"},
	} {
		if r, srv := runAdmin(t, st, append([]string{"audit", api}, args...)...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: exit %d", args, r.Code)
		}
	}
}
