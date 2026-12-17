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

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// The lifecycle and settings leaves of `deployable` (notification update,
// request-deployment, roles, rollback, score, set, start, stop,
// transfer-ownership) against the 05 §4.2 unit classes and the 07 §2 tier
// rules (wp11 completion r1 s3).

const (
	notifUpdate = `{"name":"ops","notifier":"default-webhook","config":"https://example.com/hook","hooks":["API_STARTED","API_STOPPED"]}`
	propsBody   = `{"properties":[{"key":"k","value":"v","encrypted":false}]}`
)

// startedStore is the access store with a started, deployed API.
func startedStore() *depStore {
	st := accessStore()
	st.sections["general"]["started"] = true
	st.sections["general"]["deploymentState"] = "DEPLOYED"

	return st
}

// Every W leaf plans as write; set plans as dangerous when it escalates
// (resources, a widening change: W→D); every D leaf plans as dangerous, is
// refused without a token and with a malformed or another leaf's token, and
// then sends only reads. A dry run sends no write.
func TestLifecycleLeavesTiers(t *testing.T) {
	props, res := file(t, propsBody), file(t, `{"resources":[]}`)
	public := file(t, `{"name":"proxy","visibility":"PUBLIC"}`)

	for _, c := range []struct {
		name  string
		st    func() *depStore
		args  []string
		tier  string
		token bool
	}{
		{"notification update", accessStore, []string{"notification", "update", api, "n1", "-f", file(t, notifUpdate)}, "write", false},
		{"request-deployment", accessStore, []string{"request-deployment", api}, "write", false},
		{"score", accessStore, []string{"score", api}, "write", false},
		{"set properties", accessStore, []string{"set", api, "--section", "properties", "-f", props}, "write", false},
		{"set resources (W→D)", accessStore, []string{"set", api, "--section", "resources", "-f", res}, "dangerous", true},
		{"set PUBLIC (W→D)", accessStore, []string{"set", api, "--section", "general", "-f", public}, "dangerous", true},
		{"start (T3)", accessStore, []string{"start", api}, "dangerous", true},
		{"stop (T3)", startedStore, []string{"stop", api}, "dangerous", true},
		{"rollback", accessStore, []string{"rollback", api, "--to", "ev1"}, "dangerous", true},
		{"transfer-ownership user", accessStore, []string{"transfer-ownership", api, "--user", "u1"}, "dangerous", true},
		{"transfer-ownership group", accessStore, []string{"transfer-ownership", api, "--group", "g1"}, "dangerous", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, srv := runAdmin(t, c.st(), append(c.args, "--dry-run", "-o", "json")...)
			if r.Err != nil || len(srv.Mutating()) != 0 {
				t.Fatalf("dry run: %v %v", r.Err, srv.Mutating())
			}

			if tier := aioptest.DecodeJSON(t, r)["tier"]; tier != c.tier {
				t.Fatalf("tier = %v, want %s", tier, c.tier)
			}

			if !c.token {
				return
			}

			other := aioptest.Token(t, aioptest.Run(t, accessStore().adminServer(), "deployable", "member", "remove", api, user1))

			for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
				args := c.args
				if extra != "" {
					args = append(append([]string{}, c.args...), "--confirm", extra)
				}

				r, srv = runAdmin(t, c.st(), args...)
				if r.Code != code || len(srv.Mutating()) != 0 {
					t.Fatalf("token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
				}

				for _, call := range srv.Calls() {
					if !strings.HasPrefix(call, "GET ") {
						t.Fatalf("a refused run sent %s", call)
					}
				}
			}

			// With the token minted by the refusal the write goes through.
			st := c.st()
			srv = st.adminServer()
			refusal := aioptest.Run(t, srv, append([]string{"deployable"}, c.args...)...)

			r = aioptest.Run(t, srv, append(append([]string{"deployable"}, c.args...), "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
			if c.name == "transfer-ownership group" {
				return // the store accepts the group; covered below
			}

			if r.Err != nil || len(srv.Mutating()) == 0 {
				t.Fatalf("confirmed: %v %s, writes %v", r.Err, r.Stderr, srv.Mutating())
			}
		})
	}
}

// Route class: the exact request sequence of each leaf, the confirmed D
// runs included (plan reads, the confirmed run's reads, write, read-back),
// and the idempotent re-runs (reads only).
func TestLifecycleLeavesRoutes(t *testing.T) {
	general, notif, props := "GET "+depP+"/general", "GET "+depP+"/notifications", "GET "+depP+"/properties"
	event, events := "GET "+apiP+"/events/ev1", "GET "+apiP+"/events?page=1&perPage=1&types=PUBLISH_API"

	for _, c := range []struct {
		name string
		st   func() *depStore
		args []string
		want []string
	}{
		{"roles", accessStore, []string{"roles"}, []string{"GET " + aimP + "/api-roles"}},
		{"notification update", accessStore, []string{"notification", "update", api, "n1", "-f", file(t, notifUpdate)},
			[]string{notif, "PUT " + depP + "/notifications/generic/n1", notif}},
		{"notification update rerun", accessStore, []string{"notification", "update", api, "n1", "-f", file(t, notificationBody)}, []string{notif}},
		{"request-deployment", accessStore, []string{"request-deployment", api}, []string{general, "POST " + depP + "/deployment-request", general}},
		{"request-deployment rerun", startedStore, []string{"request-deployment", api}, []string{general}},
		{"score", accessStore, []string{"score", api}, []string{"POST " + depP + "/scoring/_evaluate"}},
		{"set", accessStore, []string{"set", api, "--section", "properties", "-f", file(t, propsBody)}, []string{props, "PUT " + depP + "/properties", props}},
		{"set rerun", accessStore, []string{"set", api, "--section", "properties", "-f", file(t, `{"properties":[]}`)}, []string{props}},
		{"start rerun", startedStore, []string{"start", api}, []string{general}},
		{"stop rerun", accessStore, []string{"stop", api}, []string{general}},
		{"transfer-ownership rerun", accessStore, []string{"transfer-ownership", api, "--user", "u0"}, []string{general}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, srv := runAdmin(t, c.st(), append(c.args, "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("%v: %s", r.Err, r.Stderr)
			}

			if got := srv.Calls(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("calls\n got %v\nwant %v", got, c.want)
			}
		})
	}

	for _, c := range []struct {
		name  string
		st    func() *depStore
		args  []string
		plan  []string
		write string
		back  []string
	}{
		{"start", accessStore, []string{"start", api}, []string{general}, "PATCH " + depP, []string{general}},
		{"stop", startedStore, []string{"stop", api}, []string{general}, "PATCH " + depP, []string{general}},
		{"transfer-ownership", accessStore, []string{"transfer-ownership", api, "--user", "u1"}, []string{general}, "POST " + depP + "/_transfer-ownership", []string{general}},
		{"rollback", accessStore, []string{"rollback", api, "--to", "ev1"}, []string{general, event, events}, "POST " + depP + "/_rollback", []string{general}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := c.st().adminServer()

			refusal := aioptest.Run(t, srv, append([]string{"deployable"}, c.args...)...)

			r := aioptest.Run(t, srv, append(append([]string{"deployable"}, c.args...), "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("%v: %s", r.Err, r.Stderr)
			}

			want := append(append(append(append([]string{}, c.plan...), c.plan...), c.write), c.back...)
			if !reflect.DeepEqual(srv.Calls(), want) {
				t.Fatalf("calls\n got %v\nwant %v", srv.Calls(), want)
			}
		})
	}
}

// Output class: roles in json and yaml carry the same data, -o id prints
// one role per line, the table has its header. A write result decodes the
// same in json and yaml.
func TestLifecycleOutputs(t *testing.T) {
	st := accessStore()

	js, _ := runAdmin(t, st, "roles", "-o", "json")
	ym, _ := runAdmin(t, st, "roles", "-o", "yaml")

	var fromJSON, fromYAML any
	if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
		t.Fatalf("decode: %s / %s", js.Stdout, ym.Stdout)
	}

	if !reflect.DeepEqual(normalise(t, fromJSON), normalise(t, fromYAML)) {
		t.Fatalf("json and yaml differ:\n%s\n%s", js.Stdout, ym.Stdout)
	}

	id, _ := runAdmin(t, st, "roles", "-o", "id")
	if got := strings.Fields(id.Stdout); !reflect.DeepEqual(got, []string{"OWNER", "REVIEWER", "USER"}) || strings.Count(id.Stdout, "\n") != 3 {
		t.Fatalf("-o id: %q", id.Stdout)
	}

	if tbl, _ := runAdmin(t, st, "roles"); tbl.Err != nil || !strings.Contains(tbl.Stdout, "ROLE") {
		t.Fatalf("table: %v %s", tbl.Err, tbl.Stdout)
	}

	for _, format := range []string{"json", "yaml"} {
		r, _ := runAdmin(t, accessStore(), "request-deployment", api, "-o", format)
		if r.Err != nil || !strings.Contains(r.Stdout, "DEPLOYED") {
			t.Fatalf("%s: %v %s", format, r.Err, r.Stdout)
		}
	}
}

// Errors class: the first call answering 401/403/404/500 gives exit
// 3/4/5/9 and no write (score's first call is its POST: the server's
// refusal is all there is).
func TestLifecycleErrorsMapToExitCodes(t *testing.T) {
	leaves := map[string]struct {
		args   []string
		method string
		route  string
	}{
		"roles":               {[]string{"roles"}, "GET", aimP + "/api-roles"},
		"notification update": {[]string{"notification", "update", api, "n1", "-f", file(t, notifUpdate)}, "GET", depP + "/notifications"},
		"request-deployment":  {[]string{"request-deployment", api}, "GET", depP + "/general"},
		"set":                 {[]string{"set", api, "--section", "properties", "-f", file(t, propsBody)}, "GET", depP + "/properties"},
		"start":               {[]string{"start", api}, "GET", depP + "/general"},
		"stop":                {[]string{"stop", api}, "GET", depP + "/general"},
		"rollback":            {[]string{"rollback", api, "--to", "ev1"}, "GET", depP + "/general"},
		"transfer-ownership":  {[]string{"transfer-ownership", api, "--user", "u1"}, "GET", depP + "/general"},
		"score":               {[]string{"score", api}, "POST", depP + "/scoring/_evaluate"},
	}

	for name, l := range leaves {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			srv := aioptest.New().Status(l.method, l.route, status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)

			r := aioptest.Run(t, srv, append([]string{"deployable"}, l.args...)...)
			if r.Code != code || (l.method == "GET" && len(srv.Mutating()) != 0) {
				t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
			}
		}
	}

	// Scoring disabled for the environment (the live answer, spikes.md
	// WP11 SB-DEP-1): exit 7 with the technical code.
	srv := aioptest.New().Status("POST", depP+"/scoring/_evaluate", 400,
		`{"message":"API scoring is disabled","technicalCode":"deployable.scoring.disabled","http_status":400}`)
	if r := aioptest.Run(t, srv, "deployable", "score", api, "-o", "json"); r.Code != 7 || !strings.Contains(r.Stderr, "deployable.scoring.disabled") {
		t.Fatalf("scoring disabled: exit %d %s", r.Code, r.Stderr)
	}
}

// Refusal class: malformed ids and flags exit 2 before any call.
func TestLifecycleUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"roles extra argument":           {"roles", api},
		"score missing argument":         {"score"},
		"start bad api":                  {"start", "a/b"},
		"stop bad api":                   {"stop", "a?b"},
		"request-deployment bad api":     {"request-deployment", "a#b"},
		"set no section":                 {"set", api, "-f", file(t, propsBody)},
		"set unknown section":            {"set", api, "--section", "secrets", "-f", file(t, propsBody)},
		"set read-only section":          {"set", api, "--section", "scoring", "-f", file(t, propsBody)},
		"set no file":                    {"set", api, "--section", "properties"},
		"set masked document":            {"set", api, "--section", "resources", "-f", file(t, `{"resources":[{"configuration":{"clientSecret":"********"}}]}`)},
		"notification update no file":    {"notification", "update", api, "n1"},
		"notification update bad id":     {"notification", "update", api, "n/1", "-f", file(t, notifUpdate)},
		"rollback no --to":               {"rollback", api},
		"rollback bad --to":              {"rollback", api, "--to", "ev/1"},
		"rollback bad api":               {"rollback", "a/b", "--to", "ev1"},
		"transfer-ownership neither":     {"transfer-ownership", api},
		"transfer-ownership both":        {"transfer-ownership", api, "--user", "u1", "--group", "g1"},
		"transfer-ownership bad role":    {"transfer-ownership", api, "--user", "u1", "--previous-owner-role", "PRIMARY_OWNER"},
		"transfer-ownership bad user id": {"transfer-ownership", api, "--user", "u%1"},
	} {
		if r, srv := runAdmin(t, accessStore(), args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// rollback reads the event first: an event the API does not have is exit
// 5, an event of another type exit 2, both with reads only; the event
// payload (a whole definition, secrets included) never reaches the output.
func TestRollbackChecksTheEvent(t *testing.T) {
	for to, c := range map[string]struct {
		code int
		msg  string
	}{"ev9": {5, "gctl apim api deployments " + api}, "ev3": {2, "is a START_API event"}} {
		r, srv := runAdmin(t, accessStore(), "rollback", api, "--to", to)
		if r.Code != c.code || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, c.msg) {
			t.Errorf("--to %s: exit %d (want %d), writes %v, stderr %s", to, r.Code, c.code, srv.Mutating(), r.Stderr)
		}
	}

	st := accessStore()

	r, _ := runAdmin(t, st, "rollback", api, "--to", "ev2", "--dry-run", "-o", "json")
	if r.Err != nil || strings.Contains(r.Stdout+r.Stderr, "CANARY-SECRET") {
		t.Fatalf("dry run: %v %s", r.Err, r.Stdout)
	}

	// ev2 is the newest deployment: the plan says only undeployed changes go.
	if !strings.Contains(r.Stdout, "only changes not deployed yet") || !strings.Contains(r.Stdout, "deployment 2") {
		t.Fatalf("plan notes: %s", r.Stdout)
	}

	srv := st.adminServer()
	refusal := aioptest.Run(t, srv, "deployable", "rollback", api, "--to", "ev1")

	r = aioptest.Run(t, srv, "deployable", "rollback", api, "--to", "ev1", "--confirm", aioptest.Token(t, refusal), "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v: %s", r.Err, r.Stderr)
	}

	doc := aioptest.DecodeJSON(t, r)
	if doc["status"] != "rolled-back" || doc["restoredFrom"] != "ev1" || doc["updatedAt"] != "2026-12-15T10:03:00Z" || doc["deploymentState"] != "NEED_REDEPLOY" {
		t.Fatalf("result: %v", doc)
	}
}

// A group the server refuses as primary owner (no member with the API
// PRIMARY_OWNER role: 400 api.transferNotAllowed, spikes.md WP11 r1s3) is
// exit 7 with a hint naming the role; a user transfer keeps the plain
// error.
func TestTransferToAGroupNeedsAPrimaryOwnerMember(t *testing.T) {
	refused := func() *aioptest.Server {
		st := accessStore()
		srv := aioptest.New()
		srv.Status("POST", depP+"/_transfer-ownership", 400,
			`{"message":"Transfer not allowed","technicalCode":"api.transferNotAllowed","http_status":400}`)
		srv.Handle("GET", depP+"/general", func(string, []byte) (int, string) { return 200, st.js(st.sections["general"]) })

		return srv
	}

	for flag, hint := range map[string]bool{"--group": true, "--user": false} {
		srv := refused()
		args := []string{"deployable", "transfer-ownership", api, flag, "x1"}
		refusal := aioptest.Run(t, srv, args...)

		r := aioptest.Run(t, srv, append(args, "--confirm", aioptest.Token(t, refusal))...)
		if r.Code != 7 || strings.Contains(r.Stderr, "PRIMARY_OWNER") != hint {
			t.Errorf("%s: exit %d, stderr %s", flag, r.Code, r.Stderr)
		}
	}

	// The store accepts a group: primaryOwner becomes the group.
	st := accessStore()
	srv := st.adminServer()
	refusal := aioptest.Run(t, srv, "deployable", "transfer-ownership", api, "--group", "g1")

	r := aioptest.Run(t, srv, "deployable", "transfer-ownership", api, "--group", "g1", "--confirm", aioptest.Token(t, refusal), "-o", "json")
	if doc := aioptest.DecodeJSON(t, r); r.Err != nil || doc["primaryOwner"] != "g1" || doc["type"] != "GROUP" {
		t.Fatalf("group transfer: %v %v", r.Err, doc)
	}
}

// lifecycleStuck answers every read with the startable access store state
// and accepts every write without changing it.
func lifecycleStuck() *aioptest.Server {
	st := accessStore()
	srv := aioptest.New()

	for _, w := range []struct{ method, path string }{
		{"PUT", depP + "/notifications/generic/n1"}, {"POST", depP + "/deployment-request"}, {"PUT", depP + "/properties"},
		{"PATCH", depP}, {"POST", depP + "/_transfer-ownership"}, {"POST", depP + "/_rollback"},
	} {
		srv.JSON(w.method, w.path, `{}`)
	}

	for path, section := range map[string]string{"/general": "general", "/notifications": "notifications", "/properties": "properties"} {
		srv.Handle("GET", depP+path, func(string, []byte) (int, string) { return 200, st.js(st.sections[section]) })
	}

	srv.Handle("GET", apiP+"/events/ev1", func(string, []byte) (int, string) { return 200, st.js(st.events[2]) })
	srv.Handle("GET", apiP+`/events\?.*`, func(string, []byte) (int, string) {
		return 200, st.js(map[string]any{"data": []any{st.events[1]}})
	})

	return srv
}

// Read-back class: a write the server accepted but did not apply is exit 6.
func TestLifecycleReadBackMismatchIsExit6(t *testing.T) {
	for name, args := range map[string][]string{
		"notification update": {"notification", "update", api, "n1", "-f", file(t, notifUpdate)},
		"request-deployment":  {"request-deployment", api},
		"set":                 {"set", api, "--section", "properties", "-f", file(t, propsBody)},
		"start":               {"start", api},
		"transfer-ownership":  {"transfer-ownership", api, "--user", "u1"},
		"rollback":            {"rollback", api, "--to", "ev1"},
	} {
		srv := lifecycleStuck()
		full := append([]string{"deployable"}, args...)

		r := aioptest.Run(t, srv, full...)
		if r.Code == 2 {
			r = aioptest.Run(t, srv, append(full, "--confirm", aioptest.Token(t, r))...)
		}

		if r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
			t.Errorf("%s: exit %d, writes %v, stderr %s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}

	// stop: the stuck API stays started.
	st := startedStore()
	srv := aioptest.New().JSON("PATCH", depP, `{}`)
	srv.Handle("GET", depP+"/general", func(string, []byte) (int, string) { return 200, st.js(st.sections["general"]) })

	refusal := aioptest.Run(t, srv, "deployable", "stop", api)
	if r := aioptest.Run(t, srv, "deployable", "stop", api, "--confirm", aioptest.Token(t, refusal)); r.Code != 6 {
		t.Fatalf("stop: exit %d", r.Code)
	}
}

// notification update reads back every field it sent, not only the name: a
// server that keeps the old hooks is a mismatch.
func TestNotificationUpdateReadsBackEveryField(t *testing.T) {
	st := accessStore()
	srv := aioptest.New().JSON("PUT", depP+"/notifications/generic/n1", `{}`)
	srv.Handle("GET", depP+"/notifications", func(string, []byte) (int, string) { return 200, st.js(st.sections["notifications"]) })

	// Same name, new hooks: the stuck server keeps API_STARTED only.
	if r := aioptest.Run(t, srv, "deployable", "notification", "update", api, "n1", "-f", file(t, notifUpdate)); r.Code != 6 {
		t.Fatalf("exit %d, want 6: %s", r.Code, r.Stderr)
	}
}
