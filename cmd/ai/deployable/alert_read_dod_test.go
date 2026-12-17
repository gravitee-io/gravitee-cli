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
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/cmd/ai/deployable"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// The alert leaves (create, delete, events, get, info, list, update) and
// audit, delete, get and group members of `deployable` against the 05 §4.2
// unit classes and the 07 §2 tier rules (wp11 completion r1 fixer, F1: the
// leaves outside the session 2–6 batches).

const (
	alertBody   = `{"name":"slow","severity":"INFO","enabled":false,"source":"REQUEST","type":"MISSING_DATA","conditions":[{"type":"MISSING_DATA","duration":5,"timeUnit":"MINUTES"}]}`
	alertUpdate = `{"name":"slow","severity":"WARNING","enabled":false,"source":"REQUEST","type":"MISSING_DATA","conditions":[{"type":"MISSING_DATA","duration":10,"timeUnit":"MINUTES"}]}`
	alertP      = depP + "/alerts/al1"
)

// alertStore is the access store with alert al1 (the create body).
func alertStore() *depStore {
	st := accessStore()

	var al map[string]any

	_ = json.Unmarshal([]byte(alertBody), &al)
	al["id"] = "al1"
	st.alerts = []map[string]any{al}

	return st
}

// alertServer is the admin fake plus the audit event types and the
// promotion context (routes no other leaf reads).
func alertServer(st *depStore) *aioptest.Server {
	srv := st.adminServer()
	srv.JSON("GET", depP+"/audit/events", `["API_CREATED","API_UPDATED"]`)
	srv.JSON("GET", depP+`/promotion-context\?kind=MCP`, `{"kind":"MCP","targets":[]}`)

	return srv
}

func runAlert(t *testing.T, st *depStore, args ...string) (aioptest.Result, *aioptest.Server) {
	t.Helper()

	srv := alertServer(st)

	return aioptest.Run(t, srv, append([]string{"deployable"}, args...)...), srv
}

// Tier class: the read leaves are R (annotation), alert create and update
// plan as write, alert delete and delete as dangerous; every D leaf is
// refused without a token, with a malformed one and with another leaf's
// token, with reads only; the token of its own refusal confirms it.
func TestAlertReadLeavesTiers(t *testing.T) {
	root := deployable.NewDeployableCmd(&factory.Factory{})

	for _, path := range [][]string{
		{"alert", "list"}, {"alert", "get"}, {"alert", "events"}, {"alert", "info"}, {"audit"}, {"get"}, {"group", "members"},
	} {
		c, _, err := root.Find(path)
		if err != nil || cmdmeta.Tier(c) != cmdmeta.TierRead || cmdmeta.MaxTierOf(c) != cmdmeta.TierRead {
			t.Errorf("%v: tier %s/%s, %v", path, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), err)
		}
	}

	for _, c := range []struct {
		name string
		st   func() *depStore
		args []string
		tier string
	}{
		{"alert create", accessStore, []string{"alert", "create", api, "-f", file(t, alertBody)}, "write"},
		{"alert update", alertStore, []string{"alert", "update", api, "al1", "-f", file(t, alertUpdate)}, "write"},
		{"alert delete", alertStore, []string{"alert", "delete", api, "al1"}, "dangerous"},
		{"delete", accessStore, []string{"delete", api}, "dangerous"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, srv := runAlert(t, c.st(), append(c.args, "--dry-run", "-o", "json")...)
			if r.Err != nil || len(srv.Mutating()) != 0 {
				t.Fatalf("dry run: %v %v", r.Err, srv.Mutating())
			}

			if tier := aioptest.DecodeJSON(t, r)["tier"]; tier != c.tier {
				t.Fatalf("tier = %v, want %s", tier, c.tier)
			}

			if c.tier != "dangerous" {
				return
			}

			other := aioptest.Token(t, aioptest.Run(t, accessStore().adminServer(), "deployable", "start", api))

			for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
				args := c.args
				if extra != "" {
					args = append(append([]string{}, c.args...), "--confirm", extra)
				}

				r, srv = runAlert(t, c.st(), args...)
				if r.Code != code || len(srv.Mutating()) != 0 {
					t.Fatalf("token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
				}

				for _, call := range srv.Calls() {
					if !strings.HasPrefix(call, "GET ") {
						t.Fatalf("a refused run sent %s", call)
					}
				}
			}

			srv = alertServer(c.st())
			refusal := aioptest.Run(t, srv, append([]string{"deployable"}, c.args...)...)

			r = aioptest.Run(t, srv, append(append([]string{"deployable"}, c.args...), "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
			if r.Err != nil || len(srv.Mutating()) != 1 || aioptest.DecodeJSON(t, r)["status"] != "deleted" {
				t.Fatalf("confirmed: %v %s, writes %v", r.Err, r.Stderr, srv.Mutating())
			}
		})
	}
}

// Route class: the exact request sequence of each leaf, the confirmed D
// runs included (plan reads twice, write, read-back), and the idempotent
// re-runs (reads only).
func TestAlertReadLeavesRoutes(t *testing.T) {
	status, list, one := "GET "+depP+"/alerts/status", "GET "+depP+"/alerts", "GET "+alertP

	for _, c := range []struct {
		name string
		st   func() *depStore
		args []string
		want []string
	}{
		{"alert list", alertStore, []string{"alert", "list", api}, []string{list}},
		{"alert get", alertStore, []string{"alert", "get", api, "al1"}, []string{one}},
		{"alert events", alertStore, []string{"alert", "events", api, "al1"}, []string{"GET " + alertP + "/events?page=1&perPage=10"}},
		{"alert events paged", alertStore, []string{"alert", "events", api, "al1", "--page", "2", "--per-page", "5"}, []string{"GET " + alertP + "/events?page=2&perPage=5"}},
		{"alert info status", alertStore, []string{"alert", "info", api, "--status"}, []string{status}},
		{"alert info catalog", alertStore, []string{"alert", "info", api, "--catalog"}, []string{"GET " + depP + "/alerts/catalog"}},
		{"alert info notifiers", alertStore, []string{"alert", "info", api, "--notifiers"}, []string{"GET " + depP + "/alerts/notifiers"}},
		{"alert info schema", alertStore, []string{"alert", "info", api, "--notifiers", "--schema", "webhook"}, []string{"GET " + depP + "/alerts/notifiers/webhook/schema"}},
		{"alert info values", alertStore, []string{"alert", "info", api, "--values", "plans"}, []string{"GET " + depP + "/alerts/values/plans"}},
		{"audit", alertStore, []string{"audit", api}, []string{"GET " + depP + "/audit?page=1&perPage=10"}},
		{"audit bounded", alertStore, []string{"audit", api, "--from", "2026-01-01T00:00:00Z", "--to", "2026-01-02T00:00:00Z", "--page", "2", "--per-page", "5"},
			[]string{"GET " + depP + "/audit?from=1767225600000&page=2&perPage=5&to=1767312000000"}},
		{"audit events", alertStore, []string{"audit", api, "--events"}, []string{"GET " + depP + "/audit/events"}},
		{"get", alertStore, []string{"get", api}, []string{"GET " + depP + "/general"}},
		{"get cors", alertStore, []string{"get", api, "--section", "cors"}, []string{"GET " + depP + "/cors"}},
		{"get promotion-context", alertStore, []string{"get", api, "--section", "promotion-context"}, []string{"GET " + apiP, "GET " + depP + "/promotion-context?kind=MCP"}},
		{"group members", alertStore, []string{"group", "members", api}, []string{"GET " + depP + "/groups/members"}},
		{"group members --group", alertStore, []string{"group", "members", api, "--group", "g1"}, []string{"GET " + depP + "/groups/g1/members"}},
		{"alert create", accessStore, []string{"alert", "create", api, "-f", file(t, alertBody)}, []string{status, list, "POST " + depP + "/alerts", one}},
		{"alert create rerun", alertStore, []string{"alert", "create", api, "-f", file(t, alertBody)}, []string{status, list}},
		{"alert update", alertStore, []string{"alert", "update", api, "al1", "-f", file(t, alertUpdate)}, []string{one, "PUT " + alertP, one}},
		{"alert update rerun", alertStore, []string{"alert", "update", api, "al1", "-f", file(t, alertBody)}, []string{one}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, srv := runAlert(t, c.st(), append(c.args, "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("%v: %s", r.Err, r.Stderr)
			}

			if got := srv.Calls(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("calls\n got %v\nwant %v", got, c.want)
			}
		})
	}

	plan := []string{"GET " + apiP, "GET " + depP + "/general", "GET " + aioptest.AIMBase + "/mcp-proxies/a1/plans"}

	for _, c := range []struct {
		name  string
		st    func() *depStore
		args  []string
		plan  []string
		write string
		back  string
	}{
		{"alert delete", alertStore, []string{"alert", "delete", api, "al1"}, []string{one}, "DELETE " + alertP, one},
		{"delete", accessStore, []string{"delete", api}, plan, "DELETE " + depP + "?kind=MCP", "GET " + apiP},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := c.st()
			srv := alertServer(st)

			refusal := aioptest.Run(t, srv, append([]string{"deployable"}, c.args...)...)

			r := aioptest.Run(t, srv, append(append([]string{"deployable"}, c.args...), "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("%v: %s", r.Err, r.Stderr)
			}

			want := append(append(append(append([]string{}, c.plan...), c.plan...), c.write), c.back)
			if !reflect.DeepEqual(srv.Calls(), want) {
				t.Fatalf("calls\n got %v\nwant %v", srv.Calls(), want)
			}

			// The re-run finds nothing to delete: exit 5 after one read, no write.
			srv = alertServer(st)
			if r := aioptest.Run(t, srv, append([]string{"deployable"}, c.args...)...); r.Code != 5 || len(srv.Mutating()) != 0 || len(srv.Calls()) != 1 {
				t.Fatalf("re-run: exit %d, calls %v", r.Code, srv.Calls())
			}
		})
	}
}

// Output class: every read leaf carries the same data in json and yaml;
// -o id prints one id per line; the tables have their headers; a write
// result decodes the same in json and yaml; a secret never reaches any
// output.
func TestAlertReadLeavesOutputs(t *testing.T) {
	for _, c := range []struct {
		args   []string
		ids    []string
		header string
	}{
		{[]string{"alert", "list", api}, []string{"al1"}, "SEVERITY"},
		{[]string{"alert", "get", api, "al1"}, nil, "slow"},
		{[]string{"alert", "events", api, "al1"}, nil, "MESSAGE"},
		{[]string{"alert", "info", api, "--values", "plans"}, []string{"p1"}, "VALUE"},
		{[]string{"audit", api}, []string{"e1"}, "EVENT"},
		{[]string{"get", api, "--section", "resources"}, nil, "resources"},
		{[]string{"group", "members", api}, nil, "GROUP ID"},
	} {
		t.Run(strings.Join(c.args[:2], " "), func(t *testing.T) {
			st := alertStore()

			js, _ := runAlert(t, st, append(c.args, "-o", "json")...)
			ym, _ := runAlert(t, st, append(c.args, "-o", "yaml")...)

			var fromJSON, fromYAML any
			if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
				t.Fatalf("decode: %s / %s", js.Stdout, ym.Stdout)
			}

			if !reflect.DeepEqual(normalise(t, fromJSON), normalise(t, fromYAML)) {
				t.Fatalf("json and yaml differ:\n%s\n%s", js.Stdout, ym.Stdout)
			}

			tbl, _ := runAlert(t, st, c.args...)
			if tbl.Err != nil || !strings.Contains(tbl.Stdout, c.header) {
				t.Fatalf("table: %v %s", tbl.Err, tbl.Stdout)
			}

			for _, out := range []string{js.Stdout, ym.Stdout, tbl.Stdout, js.Stderr} {
				if strings.Contains(out, "CANARY-SECRET") {
					t.Fatalf("a secret reached the output: %s", out)
				}
			}

			if c.ids == nil {
				return
			}

			id, _ := runAlert(t, st, append(c.args, "-o", "id")...)
			if got := strings.Fields(id.Stdout); id.Err != nil || !reflect.DeepEqual(got, c.ids) || strings.Count(id.Stdout, "\n") != len(c.ids) {
				t.Fatalf("-o id: %v %q", id.Err, id.Stdout)
			}
		})
	}

	for _, c := range []struct {
		st   func() *depStore
		args []string
	}{
		{accessStore, []string{"alert", "create", api, "-f", file(t, alertBody)}},
		{alertStore, []string{"alert", "update", api, "al1", "-f", file(t, alertUpdate)}},
	} {
		js, _ := runAlert(t, c.st(), append(c.args, "-o", "json")...)
		ym, _ := runAlert(t, c.st(), append(c.args, "-o", "yaml")...)

		var fromJSON, fromYAML any
		if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil ||
			!reflect.DeepEqual(normalise(t, fromJSON), normalise(t, fromYAML)) {
			t.Fatalf("%v: json and yaml differ:\n%s\n%s", c.args[:2], js.Stdout, ym.Stdout)
		}
	}
}

// Errors class: the first call answering 401/403/404/500 gives exit
// 3/4/5/9 and no write.
func TestAlertReadLeavesErrorsMapToExitCodes(t *testing.T) {
	leaves := map[string]struct {
		args  []string
		route string
	}{
		"alert list":    {[]string{"alert", "list", api}, depP + "/alerts"},
		"alert get":     {[]string{"alert", "get", api, "al1"}, alertP},
		"alert events":  {[]string{"alert", "events", api, "al1"}, alertP + `/events\?.*`},
		"alert info":    {[]string{"alert", "info", api, "--status"}, depP + "/alerts/status"},
		"alert create":  {[]string{"alert", "create", api, "-f", file(t, alertBody)}, depP + "/alerts/status"},
		"alert update":  {[]string{"alert", "update", api, "al1", "-f", file(t, alertUpdate)}, alertP},
		"alert delete":  {[]string{"alert", "delete", api, "al1"}, alertP},
		"audit":         {[]string{"audit", api}, depP + `/audit\?.*`},
		"audit events":  {[]string{"audit", api, "--events"}, depP + "/audit/events"},
		"get":           {[]string{"get", api}, depP + "/general"},
		"group members": {[]string{"group", "members", api}, depP + "/groups/members"},
		"delete":        {[]string{"delete", api}, apiP},
	}

	for name, l := range leaves {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			srv := aioptest.New().Status("GET", l.route, status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)

			r := aioptest.Run(t, srv, append([]string{"deployable"}, l.args...)...)
			if r.Code != code || len(srv.Mutating()) != 0 || r.Stdout != "" {
				t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
			}
		}
	}

	// alert create on an unlicensed engine: exit 8 after the status read.
	st := accessStore()
	st.licensed = false

	if r, srv := runAlert(t, st, "alert", "create", api, "-f", file(t, alertBody)); r.Code != 8 || len(srv.Calls()) != 1 {
		t.Fatalf("unlicensed: exit %d, calls %v", r.Code, srv.Calls())
	}
}

// Refusal class: malformed ids, flags and documents exit 2 before any call.
func TestAlertReadLeavesUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"alert list bad api":        {"alert", "list", "a/b"},
		"alert get missing id":      {"alert", "get", api},
		"alert get bad id":          {"alert", "get", api, "al/1"},
		"alert events bad id":       {"alert", "events", api, "al?1"},
		"alert events page 0":       {"alert", "events", api, "al1", "--page", "0"},
		"alert info none":           {"alert", "info", api},
		"alert info two":            {"alert", "info", api, "--status", "--catalog"},
		"alert info bad values":     {"alert", "info", api, "--values", "users"},
		"alert create no file":      {"alert", "create", api},
		"alert create bad severity": {"alert", "create", api, "-f", file(t, `{"name":"a","severity":"LOUD","source":"REQUEST","type":"T","conditions":[]}`)},
		"alert create mask":         {"alert", "create", api, "-f", file(t, `{"name":"a","severity":"INFO","source":"REQUEST","type":"T","conditions":[{"k":"********"}]}`)},
		"alert update unknown key":  {"alert", "update", api, "al1", "-f", file(t, `{"name":"a","severity":"INFO","source":"REQUEST","type":"T","conditions":[],"x":1}`)},
		"alert update bad id":       {"alert", "update", api, "a#1", "-f", file(t, alertBody)},
		"alert delete bad id":       {"alert", "delete", api, "al%1"},
		"alert delete extra":        {"alert", "delete", api, "al1", "al2"},
		"audit page 0":              {"audit", api, "--page", "0"},
		"audit reversed bounds":     {"audit", api, "--from", "2026-02-01T00:00:00Z", "--to", "2026-01-01T00:00:00Z"},
		"get bad section":           {"get", api, "--section", "secrets"},
		"get bad api":               {"get", "a?b"},
		"group members bad api":     {"group", "members", "a/b"},
		"group members bad group":   {"group", "members", api, "--group", "g/1"},
		"delete bad api":            {"delete", "a/b"},
		"delete missing api":        {"delete"},
	} {
		if r, srv := runAlert(t, alertStore(), args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// alertStuck answers the alert, API and plan reads with alertStore's state
// and accepts every write without changing it.
func alertStuck() *aioptest.Server {
	st := alertStore()
	srv := aioptest.New()

	srv.JSON("POST", depP+"/alerts", `{"id":"al1"}`)
	srv.JSON("PUT", alertP, `{}`)
	srv.Status("DELETE", alertP, 204, ``)
	srv.Status("DELETE", depP+`\?kind=MCP`, 204, ``)
	srv.JSON("GET", depP+"/alerts/status", `{"alertEngineLicensed":true}`)
	srv.JSON("GET", depP+"/alerts", `[]`)
	srv.Handle("GET", alertP, func(string, []byte) (int, string) { return 200, st.js(st.alerts[0]) })
	srv.JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`)
	srv.Handle("GET", depP+"/general", func(string, []byte) (int, string) { return 200, st.js(st.sections["general"]) })
	srv.JSON("GET", aioptest.AIMBase+"/mcp-proxies/a1/plans", `[]`)

	return srv
}

// Read-back class: a write the server accepted but did not apply is exit 6
// (mutants: alert delete and delete without their read-back, alert create
// and update reading back only one field).
func TestAlertReadLeavesReadBackMismatchIsExit6(t *testing.T) {
	for name, args := range map[string][]string{
		// The stored alert keeps INFO and 5 minutes: create of another
		// severity, and an update of the conditions only, do not stick.
		"alert create":            {"alert", "create", api, "-f", file(t, strings.Replace(alertBody, "INFO", "CRITICAL", 1))},
		"alert update":            {"alert", "update", api, "al1", "-f", file(t, alertUpdate)},
		"alert update conditions": {"alert", "update", api, "al1", "-f", file(t, strings.Replace(alertBody, `"duration":5`, `"duration":15`, 1))},
		"alert delete":            {"alert", "delete", api, "al1"},
		"delete":                  {"delete", api},
	} {
		srv := alertStuck()
		full := append([]string{"deployable"}, args...)

		r := aioptest.Run(t, srv, full...)
		if r.Code == 2 {
			r = aioptest.Run(t, srv, append(full, "--confirm", aioptest.Token(t, r))...)
		}

		if r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
			t.Errorf("%s: exit %d, writes %v, stderr %s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}

	// A read-back that fails otherwise than 404 is that error, not
	// "deleted": the third read of the alert (refusal, confirmed plan,
	// read-back) answers 500.
	st := alertStore()
	srv := aioptest.New()
	srv.Status("DELETE", alertP, 204, ``)

	calls := 0
	srv.Handle("GET", alertP, func(string, []byte) (int, string) {
		calls++
		if calls > 2 {
			return 500, `{"message":"x","http_status":500}`
		}

		return 200, st.js(st.alerts[0])
	})

	refusal := aioptest.Run(t, srv, "deployable", "alert", "delete", api, "al1")
	if r := aioptest.Run(t, srv, "deployable", "alert", "delete", api, "al1", "--confirm", aioptest.Token(t, refusal)); r.Code != 9 || len(srv.Mutating()) != 1 {
		t.Fatalf("read-back 500: exit %d, writes %v, %s", r.Code, srv.Mutating(), r.Stderr)
	}
}
