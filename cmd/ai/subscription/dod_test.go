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

package subscription_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// subscription accept, change-end-date, close, create, export, get and key
// reveal|renew|revoke|set-expiry against the unit classes (platform
// completion r1 s5).

const (
	readAPI  = "GET " + apiP
	readSub  = "GET " + subsP + "/s1"
	readKeys = "GET " + keysP + "?perPage=100"
	// readMeta is the v2 read of the subscription metadata (get).
	readMeta = "GET /management/v2/environments/DEFAULT/apis/a1/subscriptions/s1"
	later    = "2030-06-30T00:00:00Z"
	first    = "2030-01-31T00:00:00Z"
)

func keyArgs(verb string, extra ...string) []string {
	return append([]string{"subscription", "key", verb, "--api", api, "s1"}, extra...)
}

func subArgs(verb string, extra ...string) []string {
	return append([]string{"subscription", verb, "--api", api}, extra...)
}

// confirmRun refuses once (exit 2, no write) and runs again with the token.
func confirmRun(t *testing.T, srv *aioptest.Server, args ...string) aioptest.Result {
	t.Helper()

	refusal := aioptest.Run(t, srv, args...)
	if refusal.Code != 2 || len(srv.Mutating()) != 0 {
		t.Fatalf("%v without a token: exit %d, writes %v", args[1:3], refusal.Code, srv.Mutating())
	}

	return aioptest.Run(t, srv, append(args, "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
}

// Route class: the exact calls of each leaf, its confirmed run and its
// re-run (W and D re-runs read only).
func TestSubscriptionDoDRoutes(t *testing.T) {
	list := "GET " + subsP + "?page=0&perPage=100"

	for name, c := range map[string]struct {
		status string
		args   []string
		want   []string
		rerun  []string
		d      bool
	}{
		"get": {"ACCEPTED", subArgs("get", "s1"), []string{readAPI, readSub, readMeta}, nil, false},
		"export": {"ACCEPTED", subArgs("export", "-f", filepath.Join(t.TempDir(), "s.csv")),
			[]string{readAPI, "GET " + subsP + "/_export"}, nil, false},
		"create": {"CLOSED", subArgs("create", "--plan", "p1", "--application", "app1"),
			[]string{readAPI, list, "GET " + plansP, "POST " + subsP, readSub}, []string{readAPI, list}, false},
		"change-end-date": {"ACCEPTED", subArgs("change-end-date", "s1", "--at", first),
			[]string{readAPI, readSub, "POST " + subsP + "/s1/_change_end_date", readSub}, []string{readAPI, readSub}, false},
		"set-expiry": {"ACCEPTED", keyArgs("set-expiry", "k1", "--at", first),
			[]string{readAPI, readKeys, "POST " + subsP + "/s1/api-keys/k1/_set_expiry", readKeys}, []string{readAPI, readKeys}, false},
		"renew": {"ACCEPTED", keyArgs("renew"),
			[]string{readAPI, readSub, "POST " + subsP + "/s1/api-keys/_renew", readKeys}, nil, false},
		"accept": {"PENDING", subArgs("accept", "s1"),
			[]string{readAPI, readSub, readAPI, readSub, "POST " + subsP + "/s1/_accept", readSub}, []string{readAPI, readSub}, true},
		"close": {"ACCEPTED", subArgs("close", "s1"),
			[]string{readAPI, readSub, readAPI, readSub, "POST " + subsP + "/s1/_close", readSub}, []string{readAPI, readSub}, true},
		"revoke": {"ACCEPTED", keyArgs("revoke", "k1"),
			[]string{readAPI, readKeys, readAPI, readKeys, "POST " + subsP + "/s1/api-keys/k1/_revoke", readKeys}, []string{readAPI, readKeys}, true},
		"reveal": {"ACCEPTED", keyArgs("reveal", "-f", filepath.Join(t.TempDir(), "k.txt")),
			[]string{readAPI, readKeys, readAPI, readKeys, readKeys}, nil, true},
	} {
		st := newStore(c.status)
		srv := st.server()

		var r aioptest.Result
		if c.d {
			r = confirmRun(t, srv, c.args...)
		} else {
			r = aioptest.Run(t, srv, append(c.args, "-o", "json")...)
		}

		if r.Err != nil || !reflect.DeepEqual(srv.Calls(), c.want) {
			t.Errorf("%s: %v\n got %v\nwant %v", name, r.Err, srv.Calls(), c.want)
		}

		noKey(t, r)

		if c.rerun == nil {
			continue
		}

		srv = st.server()
		if r := aioptest.Run(t, srv, append(c.args, "-o", "json")...); r.Err != nil || !reflect.DeepEqual(srv.Calls(), c.rerun) {
			t.Errorf("%s re-run: %v %v", name, r.Err, srv.Calls())
		}
	}

	// LLM and A2A proxies use their own collection.
	for apiType, coll := range map[string]string{"LLM_PROXY": "llm-proxies", "A2A_PROXY": "a2a-proxies"} {
		srv := aioptest.New().JSON("GET", apiP, `{"type":"`+apiType+`"}`).
			JSON("GET", aioptest.AIMBase+"/"+coll+"/a1/subscriptions/s1", `{"id":"s1","status":"ACCEPTED"}`)
		if r := aioptest.Run(t, srv, "subscription", "get", "--api", api, "s1", "-o", "json"); r.Err != nil ||
			!reflect.DeepEqual(srv.Calls(), []string{readAPI, "GET " + aioptest.AIMBase + "/" + coll + "/a1/subscriptions/s1", readMeta}) {
			t.Errorf("%s get: %v %v", apiType, r.Err, srv.Calls())
		}
	}
}

// Tier class: the base tiers; the D leaves refused without a token, with a
// malformed or another leaf's token, reads only; escalation fixtures for
// change-end-date and set-expiry (a write token does not confirm the plan
// once the stored date makes it dangerous).
func TestSubscriptionDoDTiers(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		args   []string
		want   string
	}{
		"create":          {"CLOSED", subArgs("create", "--plan", "p1", "--application", "app1"), "write"},
		"change-end-date": {"ACCEPTED", subArgs("change-end-date", "s1", "--at", first), "write"},
		"set-expiry":      {"ACCEPTED", keyArgs("set-expiry", "k1", "--at", first), "write"},
		"renew":           {"ACCEPTED", keyArgs("renew"), "write"},
		"accept":          {"PENDING", subArgs("accept", "s1"), "dangerous"},
		"close":           {"ACCEPTED", subArgs("close", "s1"), "dangerous"},
		"revoke":          {"ACCEPTED", keyArgs("revoke", "k1"), "dangerous"},
		"reveal":          {"ACCEPTED", keyArgs("reveal", "-f", filepath.Join(t.TempDir(), "k")), "dangerous"},
	} {
		srv := newStore(c.status).server()
		if r := aioptest.Run(t, srv, append(c.args, "--dry-run", "-o", "json")...); r.Err != nil ||
			aioptest.DecodeJSON(t, r)["tier"] != c.want || len(srv.Mutating()) != 0 {
			t.Errorf("%s: %v %s", name, r.Err, r.Stdout)
		}
	}

	other := aioptest.Token(t, aioptest.Run(t, newStore("PAUSED").server(), "subscription", "resume", "--api", api, "s1"))

	for name, c := range map[string]struct {
		status string
		args   []string
	}{
		"accept": {"PENDING", subArgs("accept", "s1")},
		"close":  {"ACCEPTED", subArgs("close", "s1")},
		"revoke": {"ACCEPTED", keyArgs("revoke", "k1")},
		"reveal": {"ACCEPTED", keyArgs("reveal", "-f", filepath.Join(t.TempDir(), "k"))},
	} {
		for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
			args := c.args
			if extra != "" {
				args = append(append([]string{}, c.args...), "--confirm", extra)
			}

			srv := newStore(c.status).server()
			if r := aioptest.Run(t, srv, args...); r.Code != code || len(srv.Mutating()) != 0 {
				t.Errorf("%s token %q: exit %d (want %d), writes %v", name, extra, r.Code, code, srv.Mutating())
			}
		}
	}

	// Escalation fixtures: the token of the first-date write plan does not
	// confirm the same command once a date is set (moving it later is D).
	for name, c := range map[string]struct {
		args []string
		set  func(st *subStore)
	}{
		"change-end-date": {subArgs("change-end-date", "s1", "--at", later), func(st *subStore) { st.sub["endingAt"] = first }},
		"set-expiry":      {keyArgs("set-expiry", "k1", "--at", later), func(st *subStore) { st.keys[0]["expireAt"] = first }},
	} {
		st := newStore("ACCEPTED")
		tok, _ := aioptest.DecodeJSON(t, aioptest.Run(t, st.server(), append(c.args, "--dry-run", "-o", "json")...))["confirmToken"].(string)

		c.set(st)
		srv := st.server()

		if r := aioptest.Run(t, srv, append(c.args, "--confirm", tok)...); r.Code != 6 || len(srv.Mutating()) != 0 {
			t.Errorf("%s: write token on the escalated plan: exit %d, writes %v", name, r.Code, srv.Mutating())
		}

		r := confirmRun(t, st.server(), c.args...)
		if r.Err != nil {
			t.Errorf("%s escalated, confirmed: %v", name, r.Err)
		}
	}
}

// Output class: reads and write results carry equal data in json and yaml;
// -o id prints the id; get has a table header; no key on any stream.
func TestSubscriptionDoDOutputs(t *testing.T) {
	dir := t.TempDir()

	for name, c := range map[string]struct {
		status string
		args   []string
		id     string
	}{
		"get":             {"ACCEPTED", subArgs("get", "s1"), "s1"},
		"export":          {"ACCEPTED", subArgs("export", "-f", filepath.Join(dir, "s.csv"), "--force"), "a1"},
		"create":          {"CLOSED", subArgs("create", "--plan", "p1", "--application", "app1"), "s1"},
		"change-end-date": {"ACCEPTED", subArgs("change-end-date", "s1", "--at", first), "s1"},
		"set-expiry":      {"ACCEPTED", keyArgs("set-expiry", "k1", "--at", first), "k1"},
		"renew":           {"ACCEPTED", keyArgs("renew"), "k2"},
	} {
		js := aioptest.Run(t, newStore(c.status).server(), append(c.args, "-o", "json")...)
		ym := aioptest.Run(t, newStore(c.status).server(), append(c.args, "-o", "yaml")...)

		var fromJSON, fromYAML map[string]any
		if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
			t.Fatalf("%s decode: %s / %s", name, js.Stdout, ym.Stdout)
		}

		a, _ := json.Marshal(fromJSON)
		b, _ := json.Marshal(fromYAML)

		if string(a) != string(b) {
			t.Errorf("%s: json and yaml differ\n%s\n%s", name, a, b)
		}

		id := aioptest.Run(t, newStore(c.status).server(), append(c.args, "-o", "id")...)
		if id.Stdout != c.id+"\n" {
			t.Errorf("%s -o id: %q (want %q)", name, id.Stdout, c.id)
		}

		for _, r := range []aioptest.Result{js, ym, id} {
			noKey(t, r)
		}
	}

	tbl := aioptest.Run(t, newStore("ACCEPTED").server(), "subscription", "get", "--api", api, "s1", "-o", "table")
	if tbl.Err != nil || !strings.Contains(tbl.Stdout, "s1") {
		t.Fatalf("get table: %v %q", tbl.Err, tbl.Stdout)
	}
}

// Errors class: the type read, then the leaf's first read, answering
// 401/403/404/500 gives exit 3/4/5/9 and no write.
func TestSubscriptionDoDErrors(t *testing.T) {
	dir := t.TempDir()

	for name, c := range map[string]struct {
		args  []string
		route string
	}{
		"get":             {subArgs("get", "s1"), subsP + "/s1"},
		"export":          {subArgs("export", "-f", filepath.Join(dir, "e.csv"), "--force"), subsP + "/_export"},
		"create":          {subArgs("create", "--plan", "p1", "--application", "app1"), subsP + `\?.*`},
		"create plans":    {subArgs("create", "--plan", "p1", "--application", "app1"), plansP},
		"accept":          {subArgs("accept", "s1"), subsP + "/s1"},
		"close":           {subArgs("close", "s1"), subsP + "/s1"},
		"change-end-date": {subArgs("change-end-date", "s1", "--at", first), subsP + "/s1"},
		"renew":           {keyArgs("renew"), subsP + "/s1"},
		"revoke":          {keyArgs("revoke", "k1"), keysP + `\?perPage=100`},
		"set-expiry":      {keyArgs("set-expiry", "k1", "--at", first), keysP + `\?perPage=100`},
		"reveal":          {keyArgs("reveal", "-f", filepath.Join(dir, "k"), "--force"), keysP + `\?perPage=100`},
	} {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			body := `{"message":"x","http_status":` + strconv.Itoa(status) + `}`

			typeFails := aioptest.New().Status("GET", apiP, status, body)

			st := newStore("CLOSED")
			if name == "accept" {
				st = newStore("PENDING")
			} else if name != "create" && name != "create plans" {
				st = newStore("ACCEPTED")
			}

			st.failRoute, st.failStatus = c.route, status
			readFails := st.server()

			for _, srv := range []*aioptest.Server{typeFails, readFails} {
				if r := aioptest.Run(t, srv, c.args...); r.Code != code || len(srv.Mutating()) != 0 {
					t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
				}
			}
		}
	}

	// An unknown key: exit 5 before any write.
	for _, args := range [][]string{keyArgs("revoke", "k9"), keyArgs("set-expiry", "k9", "--at", first)} {
		srv := newStore("ACCEPTED").server()
		if r := aioptest.Run(t, srv, args...); r.Code != 5 || len(srv.Mutating()) != 0 {
			t.Errorf("%v: exit %d", args[2], r.Code)
		}
	}
}

// Refusal class: malformed ids, missing or bad flags and dates that are
// not in the future exit 2 with no call.
func TestSubscriptionDoDUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"get no id":           subArgs("get"),
		"get bad id":          subArgs("get", "s/1"),
		"get two ids":         subArgs("get", "s1", "s2"),
		"get no api":          {"subscription", "get", "s1"},
		"export no file":      subArgs("export"),
		"export arg":          subArgs("export", "s1", "-f", "x.csv"),
		"create no plan":      subArgs("create", "--application", "app1"),
		"create bad app":      subArgs("create", "--plan", "p1", "--application", "a?1"),
		"accept bad id":       subArgs("accept", "s?1"),
		"close no id":         subArgs("close"),
		"close bad id":        subArgs("close", ".."),
		"end date no at":      subArgs("change-end-date", "s1"),
		"end date bad at":     subArgs("change-end-date", "s1", "--at", "2030-01-31"),
		"end date past":       subArgs("change-end-date", "s1", "--at", "2020-01-31T00:00:00Z"),
		"renew bad id":        keyArgs("renew")[:4],
		"revoke no key":       keyArgs("revoke"),
		"revoke bad key":      keyArgs("revoke", "k/1"),
		"set-expiry past":     keyArgs("set-expiry", "k1", "--at", "2020-01-31T00:00:00Z"),
		"set-expiry bad key":  keyArgs("set-expiry", "k?1", "--at", first),
		"set-expiry no at":    keyArgs("set-expiry", "k1"),
		"reveal no file":      keyArgs("reveal"),
		"reveal bad key flag": keyArgs("reveal", "-f", "k.txt", "--key", "k/1"),
	} {
		if name == "renew bad id" {
			args = []string{"subscription", "key", "renew", "--api", api, "s/1"}
		}

		srv := newStore("ACCEPTED").server()
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}

	// The past-date refusals point at the leaf that ends access now.
	r := aioptest.Run(t, newStore("ACCEPTED").server(), subArgs("change-end-date", "s1", "--at", "2020-01-31T00:00:00Z")...)
	if !strings.Contains(r.Stderr, "subscription close") {
		t.Errorf("past end date hint: %s", r.Stderr)
	}

	r = aioptest.Run(t, newStore("ACCEPTED").server(), keyArgs("set-expiry", "k1", "--at", "2020-01-31T00:00:00Z")...)
	if !strings.Contains(r.Stderr, "key revoke") {
		t.Errorf("past expiry hint: %s", r.Stderr)
	}
}

// Read-back class: a write the server accepted but did not apply is exit 6
// after exactly one write.
func TestSubscriptionDoDReadBackMismatch(t *testing.T) {
	lying := func(status string) *subStore {
		st := newStore(status)
		st.lie = true

		return st
	}

	for name, c := range map[string]struct {
		status string
		args   []string
		d      bool
	}{
		"create":          {"CLOSED", subArgs("create", "--plan", "p1", "--application", "app1"), false},
		"change-end-date": {"ACCEPTED", subArgs("change-end-date", "s1", "--at", first), false},
		"set-expiry":      {"ACCEPTED", keyArgs("set-expiry", "k1", "--at", first), false},
		"renew":           {"ACCEPTED", keyArgs("renew"), false},
		"accept":          {"PENDING", subArgs("accept", "s1"), true},
		"close":           {"ACCEPTED", subArgs("close", "s1"), true},
		"revoke":          {"ACCEPTED", keyArgs("revoke", "k1"), true},
	} {
		srv := lying(c.status).server()

		var r aioptest.Result
		if c.d {
			r = confirmRun(t, srv, c.args...)
		} else {
			r = aioptest.Run(t, srv, c.args...)
		}

		if r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
			t.Errorf("%s: exit %d, writes %v, %s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}
}

// State pre-checks: each stops before any write where 4.14.3 would
// refuse, answer misleadingly, or do something else.
func TestSubscriptionStateIsCheckedBeforeAnyWrite(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		args   []string
		code   int
		hint   string
		setup  func(st *subStore)
	}{
		// 4.14.3 turns _close of a PENDING subscription into REJECTED.
		"close pending":  {"PENDING", subArgs("close", "s1"), 6, "subscription reject", nil},
		"close rejected": {"REJECTED", subArgs("close", "s1"), 6, "", nil},
		// 400 "should be paused or accepted".
		"renew pending": {"PENDING", keyArgs("renew"), 6, "", nil},
		"renew closed":  {"CLOSED", keyArgs("renew"), 6, "", nil},
		// 400 subscription.notUpdatable.
		"end date closed":   {"CLOSED", subArgs("change-end-date", "s1", "--at", first), 6, "", nil},
		"end date rejected": {"REJECTED", subArgs("change-end-date", "s1", "--at", first), 6, "", nil},
		// 400 apiKey.expired.
		"expiry revoked": {"ACCEPTED", keyArgs("set-expiry", "k1", "--at", first), 6, "key renew",
			func(st *subStore) { st.keys[0]["revoked"] = true }},
		"expiry expired": {"ACCEPTED", keyArgs("set-expiry", "k1", "--at", first), 6, "key renew",
			func(st *subStore) { st.keys[0]["expired"] = true }},
		// 400 plan.notPublished / 404 plan.notFound for a DEPRECATED plan.
		"create staging plan":    {"CLOSED", subArgs("create", "--plan", "p3", "--application", "app1"), 6, "plan publish", nil},
		"create deprecated plan": {"CLOSED", subArgs("create", "--plan", "p4", "--application", "app1"), 6, "", nil},
		"create unknown plan":    {"CLOSED", subArgs("create", "--plan", "p7", "--application", "app1"), 5, "plan list", nil},
	} {
		st := newStore(c.status)
		if c.setup != nil {
			c.setup(st)
		}

		srv := st.server()
		if r := aioptest.Run(t, srv, c.args...); r.Code != c.code || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, c.hint) {
			t.Errorf("%s: exit %d (want %d), writes %v, %s", name, r.Code, c.code, srv.Mutating(), r.Stderr)
		}
	}

	// An expired key is already unusable for good: revoke sends nothing
	// (4.14.3 answers 204 and keeps it revoked=false), no token needed.
	st := newStore("ACCEPTED")
	st.keys[0]["expired"] = true
	srv := st.server()

	if r := aioptest.Run(t, srv, keyArgs("revoke", "k1", "-o", "json")...); r.Err != nil || len(srv.Mutating()) != 0 ||
		aioptest.DecodeJSON(t, r)["status"] != "unchanged" || aioptest.DecodeJSON(t, r)["expired"] != true {
		t.Fatalf("revoke of an expired key: %v %v %s", r.Err, srv.Mutating(), r.Stdout)
	}

	// An existing live subscription is still "exists" on a plan that was
	// deprecated since (the idempotent re-run does not read the plans).
	st = newStore("ACCEPTED")
	st.sub["planId"] = "p4"
	srv = st.server()

	if r := aioptest.Run(t, srv, subArgs("create", "--plan", "p4", "--application", "app1", "-o", "json")...); r.Err != nil ||
		aioptest.DecodeJSON(t, r)["status"] != "exists" || len(srv.Mutating()) != 0 {
		t.Fatalf("create re-run on a deprecated plan: %v %s", r.Err, r.Stdout)
	}

	// renew notes that the previous keys expire soon.
	r := aioptest.Run(t, newStore("ACCEPTED").server(), keyArgs("renew", "--dry-run", "-o", "json")...)
	if r.Err != nil || !strings.Contains(r.Stdout, "previous keys to expire soon") {
		t.Fatalf("renew plan note: %v %s", r.Err, r.Stdout)
	}
}
