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

// The access and configuration leaves of `deployable` (groups, group set,
// lineage, member add|list|remove|update, metadata list|set|delete,
// notification add|remove) against the 05 §4.2 unit classes and the 07 §2
// tier rules (wp11 completion r1 s2).

const (
	aimP  = aioptest.AIMBase + "/deployable"
	user1 = "u1"
)

// notificationBody is a notification the store's API offers (notifier and
// hooks listed in its notifications section).
const notificationBody = `{"name":"ops","notifier":"default-webhook","config":"https://example.com/hook","hooks":["API_STARTED"]}`

// accessStore is the depStore with the members, metadata and
// notifications the W/D leaves act on: u1 is a USER member, "team" an API
// metadata entry, n1 a notification, and the section offers the
// default-webhook notifier and two hooks.
func accessStore() *depStore {
	st := newStore()
	st.members = append(st.members, map[string]any{"id": user1, "roleName": "USER", "primaryOwner": false, "displayName": "dev"})
	st.metadata = append(st.metadata, map[string]any{"key": "team", "name": "team", "format": "STRING", "value": "platform"})
	st.sections["notifications"] = map[string]any{
		"generic":   []any{map[string]any{"id": "n1", "name": "ops", "notifier": "default-webhook", "config": "https://example.com/hook", "hooks": []any{"API_STARTED"}, "groups": []any{}}},
		"notifiers": []any{map[string]any{"id": "default-webhook", "type": "WEBHOOK"}, map[string]any{"id": "default-email", "type": "EMAIL"}},
		"hooks":     []any{map[string]any{"id": "API_STARTED"}, map[string]any{"id": "API_STOPPED"}},
	}

	return st
}

// Every W leaf of the group plans as write (07 §2: none of them is W→D,
// T6 grants stay W + securityRelevant); every D leaf plans as dangerous, is
// refused without a token and with a wrong token, and sends only the reads
// its plan needs. A dry run sends no write.
func TestAccessLeavesTiers(t *testing.T) {
	nf := file(t, `{"name":"pager","notifier":"default-webhook","hooks":["API_STOPPED"]}`)

	for _, c := range []struct {
		name string
		args []string
		tier string
	}{
		{"member add (T6)", []string{"member", "add", api, "--user", "u2", "--role", "USER"}, "write"},
		{"member update", []string{"member", "update", api, user1, "--role", "REVIEWER"}, "write"},
		{"group set (T6)", []string{"group", "set", api, "--group", "g1"}, "write"},
		{"metadata set (create)", []string{"metadata", "set", api, "owner", "--value", "ai"}, "write"},
		{"metadata set (update)", []string{"metadata", "set", api, "team", "--value", "ai"}, "write"},
		{"notification add", []string{"notification", "add", api, "-f", nf}, "write"},
		{"member remove (T1)", []string{"member", "remove", api, user1}, "dangerous"},
		{"metadata delete (T1)", []string{"metadata", "delete", api, "team"}, "dangerous"},
		{"notification remove (T1)", []string{"notification", "remove", api, "n1"}, "dangerous"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, srv := runAdmin(t, accessStore(), append(c.args, "--dry-run", "-o", "json")...)
			if r.Err != nil || len(srv.Mutating()) != 0 {
				t.Fatalf("dry run: %v %v", r.Err, srv.Mutating())
			}

			if tier := aioptest.DecodeJSON(t, r)["tier"]; tier != c.tier {
				t.Fatalf("tier = %v, want %s", tier, c.tier)
			}

			if c.tier != "dangerous" {
				return
			}

			// No token: exit 2 (the plan and a token). A malformed token, or
			// one minted for another plan (here: deployable start): exit 6
			// (aicmd.verifyToken). Nothing is written in any case.
			other := aioptest.Token(t, aioptest.Run(t, accessStore().adminServer(), "deployable", "start", api))

			for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
				args := c.args
				if extra != "" {
					args = append(append([]string{}, c.args...), "--confirm", extra)
				}

				r, srv = runAdmin(t, accessStore(), args...)
				if r.Code != code || len(srv.Mutating()) != 0 {
					t.Fatalf("token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
				}

				for _, call := range srv.Calls() {
					if !strings.HasPrefix(call, "GET ") {
						t.Fatalf("%v: a refused run sent %s", extra, call)
					}
				}
			}
		})
	}
}

// Route class: the exact request sequence of each leaf, the confirmed D
// leaves included (plan reads, then the confirmed run's reads, write and
// read-back).
func TestAccessLeavesRoutes(t *testing.T) {
	members, general := "GET "+depP+"/members", "GET "+depP+"/general"
	metadata := "GET " + depP + "/metadata?page=1&perPage=100"
	notif := "GET " + depP + "/notifications"

	for _, c := range []struct {
		name string
		args []string
		want []string
	}{
		{"groups", []string{"groups"}, []string{"GET " + aimP + "/groups"}},
		{"lineage", []string{"lineage", api, "--from", "2026-01-01T00:00:00Z", "--to", "2026-01-02T00:00:00Z"},
			[]string{"GET " + depP + "/lineage?from=1767225600000&to=1767312000000"}},
		{"member list", []string{"member", "list", api}, []string{members}},
		{"metadata list", []string{"metadata", "list", api, "--page", "2", "--per-page", "5"}, []string{"GET " + depP + "/metadata?page=2&perPage=5"}},
		{"member add", []string{"member", "add", api, "--user", "u2", "--role", "USER"}, []string{members, "POST " + depP + "/members", members}},
		{"member update", []string{"member", "update", api, user1, "--role", "REVIEWER"}, []string{members, "PUT " + depP + "/members/u1", members}},
		{"group set", []string{"group", "set", api, "--group", "g2", "--group", "g1"}, []string{general, "PUT " + depP + "/groups", general}},
		{"metadata set (create)", []string{"metadata", "set", api, "owner", "--value", "ai"}, []string{metadata, "POST " + depP + "/metadata", metadata}},
		{"metadata set (update)", []string{"metadata", "set", api, "team", "--value", "ai"}, []string{metadata, "PUT " + depP + "/metadata/team", metadata}},
		{"notification add", []string{"notification", "add", api, "-f", file(t, `{"name":"pager","notifier":"default-webhook"}`)},
			[]string{notif, "POST " + depP + "/notifications/generic", notif}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, srv := runAdmin(t, accessStore(), append(c.args, "-o", "json")...)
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
		args  []string
		read  string
		write string
	}{
		{"member remove", []string{"member", "remove", api, user1}, members, "DELETE " + depP + "/members/u1"},
		{"metadata delete", []string{"metadata", "delete", api, "team"}, metadata, "DELETE " + depP + "/metadata/team"},
		{"notification remove", []string{"notification", "remove", api, "n1"}, notif, "DELETE " + depP + "/notifications/generic/n1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := accessStore()
			srv := st.adminServer()

			refusal := aioptest.Run(t, srv, append([]string{"deployable"}, c.args...)...)
			r := aioptest.Run(t, srv, append(append([]string{"deployable"}, c.args...), "--confirm", aioptest.Token(t, refusal), "-o", "json")...)

			if r.Err != nil {
				t.Fatalf("%v: %s", r.Err, r.Stderr)
			}

			if want := []string{c.read, c.read, c.write, c.read}; !reflect.DeepEqual(srv.Calls(), want) {
				t.Fatalf("calls\n got %v\nwant %v", srv.Calls(), want)
			}

			// The re-run finds nothing to remove: exit 5, reads only.
			again, srv2 := runAdmin(t, st, c.args...)
			if again.Code != 5 || len(srv2.Mutating()) != 0 {
				t.Fatalf("re-run: exit %d, writes %v", again.Code, srv2.Mutating())
			}
		})
	}
}

// Output class: json and yaml carry the same data, -o id prints one id per
// line and nothing else, the table has its header.
func TestAccessReadOutputs(t *testing.T) {
	for _, c := range []struct {
		args   []string
		ids    []string
		header string
	}{
		{[]string{"groups"}, []string{"g1"}, "NAME"},
		{[]string{"member", "list", api}, []string{"u0", user1}, "PRIMARY OWNER"},
		{[]string{"metadata", "list", api}, []string{"email-support", "team"}, "FORMAT"},
		{[]string{"lineage", api, "--since", "7d"}, nil, "nodes"},
	} {
		t.Run(c.args[0], func(t *testing.T) {
			st := accessStore()

			js, _ := runAdmin(t, st, append(c.args, "-o", "json")...)
			ym, _ := runAdmin(t, st, append(c.args, "-o", "yaml")...)

			var fromJSON, fromYAML any
			if err := json.Unmarshal([]byte(js.Stdout), &fromJSON); err != nil {
				t.Fatalf("json: %v", err)
			}

			if err := yaml.Unmarshal([]byte(ym.Stdout), &fromYAML); err != nil {
				t.Fatalf("yaml: %v", err)
			}

			if !reflect.DeepEqual(normalise(t, fromJSON), normalise(t, fromYAML)) {
				t.Fatalf("json and yaml differ:\n%s\n%s", js.Stdout, ym.Stdout)
			}

			if tbl, _ := runAdmin(t, st, c.args...); tbl.Err != nil || !strings.Contains(tbl.Stdout, c.header) {
				t.Fatalf("table: %v %s", tbl.Err, tbl.Stdout)
			}

			if c.ids == nil {
				return
			}

			id, _ := runAdmin(t, st, append(c.args, "-o", "id")...)
			if got := strings.Fields(id.Stdout); id.Err != nil || !reflect.DeepEqual(got, c.ids) || strings.Count(id.Stdout, "\n") != len(c.ids) {
				t.Fatalf("-o id: %v %q", id.Err, id.Stdout)
			}
		})
	}
}

// normalise round-trips a decoded document through JSON so numbers and
// maps compare equal whichever decoder produced them.
func normalise(t *testing.T, v any) any {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}

	return out
}

// Errors class: the first read answering 401/403/404/500 gives exit
// 3/4/5/9 and no write.
func TestAccessErrorsMapToExitCodes(t *testing.T) {
	leaves := map[string]struct {
		args  []string
		route string
	}{
		"groups":              {[]string{"groups"}, aimP + "/groups"},
		"lineage":             {[]string{"lineage", api}, depP + `/lineage\?.*`},
		"member list":         {[]string{"member", "list", api}, depP + "/members"},
		"member add":          {[]string{"member", "add", api, "--user", "u2", "--role", "USER"}, depP + "/members"},
		"member update":       {[]string{"member", "update", api, user1, "--role", "USER"}, depP + "/members"},
		"member remove":       {[]string{"member", "remove", api, user1}, depP + "/members"},
		"group set":           {[]string{"group", "set", api, "--group", "g1"}, depP + "/general"},
		"metadata list":       {[]string{"metadata", "list", api}, depP + `/metadata\?.*`},
		"metadata set":        {[]string{"metadata", "set", api, "k", "--value", "v"}, depP + `/metadata\?.*`},
		"metadata delete":     {[]string{"metadata", "delete", api, "team"}, depP + `/metadata\?.*`},
		"notification add":    {[]string{"notification", "add", api, "-f", file(t, notificationBody)}, depP + "/notifications"},
		"notification remove": {[]string{"notification", "remove", api, "n1"}, depP + "/notifications"},
	}

	for name, l := range leaves {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			srv := aioptest.New().Status("GET", l.route, status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)

			r := aioptest.Run(t, srv, append([]string{"deployable"}, l.args...)...)
			if r.Code != code || len(srv.Mutating()) != 0 {
				t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
			}
		}
	}
}

// Refusal class: malformed ids and flags exit 2 before any call.
func TestAccessUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"member add bad user":           {"member", "add", api, "--user", "a/b", "--role", "USER"},
		"member add no role":            {"member", "add", api, "--user", "u2"},
		"member add PRIMARY_OWNER":      {"member", "add", api, "--user", "u2", "--role", "PRIMARY_OWNER"},
		"member add primary_owner":      {"member", "add", api, "--user", "u2", "--role", "primary_owner"},
		"member update PRIMARY_OWNER":   {"member", "update", api, user1, "--role", "PRIMARY_OWNER"},
		"member update no role":         {"member", "update", api, user1},
		"member remove bad api":         {"member", "remove", "a/b", user1},
		"member remove bad member":      {"member", "remove", api, "u?1"},
		"group set bad group":           {"group", "set", api, "--group", "g#1"},
		"group set both":                {"group", "set", api, "--group", "g1", "--none"},
		"metadata set no value":         {"metadata", "set", api, "k"},
		"metadata set bad format":       {"metadata", "set", api, "k", "--value", "v", "--format", "JSON"},
		"metadata delete bad key":       {"metadata", "delete", api, "a/b"},
		"metadata list page 0":          {"metadata", "list", api, "--page", "0"},
		"notification add no file":      {"notification", "add", api},
		"notification remove bad id":    {"notification", "remove", api, "n%1"},
		"lineage bad window":            {"lineage", api, "--since", "forever"},
		"groups extra argument":         {"groups", api},
		"member list missing argument":  {"member", "list"},
		"notification add unknown keys": {"notification", "add", api, "-f", file(t, `{"name":"a","notifier":"n","x":1}`)},
	} {
		if r, srv := runAdmin(t, accessStore(), args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// accessStuck answers every read with the accessStore state and accepts
// every write without changing it: the read-back of each W/D leaf then
// differs from the intended state.
func accessStuck() *aioptest.Server {
	st := accessStore()
	srv := aioptest.New()

	for _, w := range []struct{ method, path string }{
		{"POST", depP + "/members"}, {"PUT", depP + "/members/u[0-9]"}, {"DELETE", depP + "/members/u[0-9]"},
		{"PUT", depP + "/groups"}, {"POST", depP + "/metadata"}, {"PUT", depP + "/metadata/[a-z-]+"},
		{"DELETE", depP + "/metadata/[a-z-]+"}, {"DELETE", depP + "/notifications/generic/n1"},
	} {
		srv.JSON(w.method, w.path, `{}`)
	}

	srv.JSON("POST", depP+"/notifications/generic", `{"id":"n9","name":"pager"}`)
	srv.Handle("GET", depP+"/general", func(string, []byte) (int, string) { return 200, st.js(st.sections["general"]) })
	srv.Handle("GET", depP+"/notifications", func(string, []byte) (int, string) { return 200, st.js(st.sections["notifications"]) })
	srv.Handle("GET", depP+"/members", func(string, []byte) (int, string) { return 200, st.js(map[string]any{"members": st.members}) })
	srv.Handle("GET", depP+`/metadata\?.*`, func(string, []byte) (int, string) {
		return 200, st.js(map[string]any{"data": st.metadata, "page": 1, "perPage": 100, "totalCount": len(st.metadata), "pageCount": 1})
	})

	return srv
}

// Read-back class: a write the server accepted but did not apply is exit 6.
func TestAccessReadBackMismatchIsExit6(t *testing.T) {
	for name, args := range map[string][]string{
		"member add":          {"member", "add", api, "--user", "u2", "--role", "USER"},
		"member update":       {"member", "update", api, user1, "--role", "REVIEWER"},
		"member remove":       {"member", "remove", api, user1},
		"group set":           {"group", "set", api, "--group", "g1"},
		"metadata set create": {"metadata", "set", api, "owner", "--value", "ai"},
		"metadata set update": {"metadata", "set", api, "team", "--value", "ai"},
		"metadata delete":     {"metadata", "delete", api, "team"},
		"notification add":    {"notification", "add", api, "-f", file(t, `{"name":"pager","notifier":"default-webhook"}`)},
		"notification remove": {"notification", "remove", api, "n1"},
	} {
		srv := accessStuck()
		full := append([]string{"deployable"}, args...)

		r := aioptest.Run(t, srv, full...)
		if r.Code == 2 {
			r = aioptest.Run(t, srv, append(full, "--confirm", aioptest.Token(t, r))...)
		}

		if r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
			t.Errorf("%s: exit %d, writes %v, stderr %s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}
}

// A notifier or hook the API does not offer is refused after the section
// read, before any write (the server stores it: spikes.md WP11 r1s2). A
// section that lists none is not checked.
func TestNotificationRefsAreChecked(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		body string
	}{
		"add, unknown notifier":    {[]string{"notification", "add", api}, `{"name":"pager","notifier":"slack"}`},
		"add, unknown hook":        {[]string{"notification", "add", api}, `{"name":"pager","notifier":"default-webhook","hooks":["API_EXPLODED"]}`},
		"add, hook not a string":   {[]string{"notification", "add", api}, `{"name":"pager","notifier":"default-webhook","hooks":[1]}`},
		"update, unknown notifier": {[]string{"notification", "update", api, "n1"}, `{"name":"ops","notifier":"slack"}`},
		"update, unknown hook":     {[]string{"notification", "update", api, "n1"}, `{"name":"ops","notifier":"default-webhook","hooks":["NOPE"]}`},
	} {
		r, srv := runAdmin(t, accessStore(), append(c.args, "-f", file(t, c.body))...)
		if r.Code != 2 || len(srv.Mutating()) != 0 || len(srv.Calls()) != 1 || !strings.Contains(r.Stderr, "not offered") {
			t.Errorf("%s: exit %d, calls %v, stderr %s", name, r.Code, srv.Calls(), r.Stderr)
		}
	}

	// WP11-SEC-R1-04: the server's notifier ids never reach the
	// gctl-authored message (SEC-03), however many the API offers.
	st0 := accessStore()
	notifiers := []any{}

	for i := range 50 {
		notifiers = append(notifiers, map[string]any{"id": "srv-notifier-" + strconv.Itoa(i)})
	}

	st0.sections["notifications"]["notifiers"] = notifiers

	r, _ := runAdmin(t, st0, "notification", "add", api, "-f", file(t, `{"name":"pager","notifier":"slack"}`), "-o", "json")
	if r.Code != 2 || strings.Contains(r.Stderr, "srv-notifier") || !strings.Contains(r.Stderr, "--section notifications") {
		t.Errorf("unknown notifier message: exit %d, stderr %s", r.Code, r.Stderr)
	}

	// The same name already exists: "exists" wins, nothing is checked or sent.
	if r, srv := runAdmin(t, accessStore(), "notification", "add", api, "-f", file(t, `{"name":"ops","notifier":"slack"}`), "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "exists" || len(srv.Mutating()) != 0 {
		t.Fatalf("existing name: %v %s", r.Err, r.Stdout)
	}

	// A section without notifiers or hooks lists nothing to check against.
	st := accessStore()
	st.sections["notifications"] = map[string]any{"generic": []any{}}

	if r, srv := runAdmin(t, st, "notification", "add", api, "-f", file(t, `{"name":"pager","notifier":"anything","hooks":["ANY"]}`), "-o", "json"); r.Err != nil || len(srv.Mutating()) != 1 {
		t.Fatalf("unchecked section: %v %v", r.Err, srv.Mutating())
	}
}

// metadata delete of an environment key (listed with a defaultValue) says
// in its plan and result that only the API's value goes, and the key still
// listed with its default afterwards is not a read-back mismatch; an API
// key says nothing of the kind.
func TestMetadataDeleteOfAnEnvironmentKey(t *testing.T) {
	// The environment key stays listed after the DELETE (the server keeps
	// the environment entry).
	envSrv := func() *aioptest.Server {
		return aioptest.New().
			JSON("GET", depP+`/metadata\?.*`, `{"data":[{"key":"email-support","name":"email-support","format":"MAIL","value":"x","defaultValue":"d"}],"page":1,"perPage":100,"totalCount":1,"pageCount":1}`).
			Status("DELETE", depP+"/metadata/email-support", 204, ``)
	}

	for key, env := range map[string]bool{"email-support": true, "team": false} {
		srv := accessStore().adminServer()
		if env {
			srv = envSrv()
		}

		refusal := aioptest.Run(t, srv, "deployable", "metadata", "delete", api, key)
		if plan := aioptest.PlanText(t, refusal); strings.Contains(plan, "environment default") != env {
			t.Errorf("%s: plan %s", key, plan)
		}

		r := aioptest.Run(t, srv, "deployable", "metadata", "delete", api, key, "--confirm", aioptest.Token(t, refusal), "-o", "json")
		if r.Err != nil || aioptest.DecodeJSON(t, r)["environmentDefault"] != env {
			t.Errorf("%s: %v %s", key, r.Err, r.Stdout)
		}
	}
}

// member add and update never send PRIMARY_OWNER; transfer-ownership is
// named in the hint.
func TestPrimaryOwnerRoleIsRefused(t *testing.T) {
	for _, args := range [][]string{
		{"member", "add", api, "--user", "u2", "--role", "PRIMARY_OWNER"},
		{"member", "update", api, user1, "--role", "Primary_Owner"},
	} {
		r, srv := runAdmin(t, accessStore(), args...)
		if r.Code != 2 || len(srv.Calls()) != 0 || !strings.Contains(r.Stderr, "transfer-ownership") {
			t.Errorf("%v: exit %d, calls %v, stderr %s", args, r.Code, srv.Calls(), r.Stderr)
		}
	}
}

// group set --none clears the groups (W); the same empty set sends nothing.
func TestGroupSetNone(t *testing.T) {
	st := accessStore()
	st.sections["general"]["groups"] = []any{"g1"}

	r, srv := runAdmin(t, st, "group", "set", api, "--none", "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 1 || st.sections["general"]["groups"] == nil {
		t.Fatalf("--none: %v %v", r.Err, srv.Mutating())
	}

	if g, _ := st.sections["general"]["groups"].([]any); len(g) != 0 {
		t.Fatalf("groups after --none: %v", g)
	}

	if r, srv = runAdmin(t, st, "group", "set", api, "--none", "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 || aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatalf("--none re-run: %v %v", r.Err, srv.Mutating())
	}
}
