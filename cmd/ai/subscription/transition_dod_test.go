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
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// subscription list, pause, reject, resume and transfer against the 05 §4.2
// unit classes (wp11 completion r1 s6). Plans of the fake: p1, p2 API_KEY
// AUTO, p3 STAGING, p4 DEPRECATED, p5 API_KEY MANUAL, p6 KEY_LESS, p8
// API_KEY without a validation.

func transferArgs(plan string) []string { return subArgs("transfer", "s1", "--plan", plan) }

// listAll is the every-page subscription list read (create's exists check,
// transfer's held-plan check).
const listAll = "GET " + subsP + "?page=0&perPage=100"

// Route class: exact calls, confirmed runs and read-only re-runs.
func TestTransitionDoDRoutes(t *testing.T) {
	post := func(a string) string { return "POST " + subsP + "/s1/" + a }

	for name, c := range map[string]struct {
		status string
		args   []string
		want   []string
		rerun  []string
		d      bool
	}{
		"list":            {"ACCEPTED", subArgs("list"), []string{readAPI, "GET " + subsP + "?page=0&perPage=10"}, nil, false},
		"list status all": {"ACCEPTED", subArgs("list", "--status", "paused", "--all"), []string{readAPI, "GET " + subsP + "?page=0&perPage=100&status=PAUSED"}, nil, false},
		"pause":           {"ACCEPTED", subArgs("pause", "s1"), []string{readAPI, readSub, post("_pause"), readSub}, []string{readAPI, readSub}, false},
		"reject": {"PENDING", subArgs("reject", "s1", "--reason", "no"),
			[]string{readAPI, readSub, post("_reject"), readSub}, []string{readAPI, readSub}, false},
		"resume": {"PAUSED", subArgs("resume", "s1"),
			[]string{readAPI, readSub, readAPI, readSub, post("_resume"), readSub}, []string{readAPI, readSub}, true},
		"transfer": {"ACCEPTED", transferArgs("p2"),
			[]string{readAPI, readSub, "GET " + plansP, listAll, post("_transfer"), readSub}, []string{readAPI, readSub}, false},
		"transfer manual": {"ACCEPTED", transferArgs("p5"),
			[]string{readAPI, readSub, "GET " + plansP, listAll, readAPI, readSub, "GET " + plansP, listAll, post("_transfer"), readSub},
			[]string{readAPI, readSub}, true},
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
		if r := aioptest.Run(t, srv, append(c.args, "-o", "json")...); r.Err != nil || !reflect.DeepEqual(srv.Calls(), c.rerun) ||
			aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
			t.Errorf("%s re-run: %v %v %s", name, r.Err, srv.Calls(), r.Stdout)
		}
	}

	// The bodies: reject sends the reason, transfer the plan, pause none.
	bodies := map[string]string{}
	srv := aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`).
		JSON("GET", plansP, `[{"id":"p1","status":"PUBLISHED","validation":"AUTO"},{"id":"p2","status":"PUBLISHED","validation":"AUTO"}]`).
		JSON("GET", subsP+`\?.*`, `{"content":[],"totalElements":0}`)
	state := `{"id":"s1","status":"PENDING","planId":"p1"}`
	srv.Handle("GET", subsP+"/s1", func(string, []byte) (int, string) { return 200, state })
	srv.Handle("POST", subsP+"/s1/_.*", func(path string, body []byte) (int, string) {
		bodies[path[strings.LastIndex(path, "/")+1:]] = string(body)

		switch {
		case strings.HasSuffix(path, "_reject"):
			state = `{"id":"s1","status":"REJECTED","planId":"p1"}`
		case strings.HasSuffix(path, "_transfer"):
			state = `{"id":"s1","status":"REJECTED","planId":"p2"}`
		}

		return 200, `{}`
	})

	aioptest.Run(t, srv, subArgs("reject", "s1", "--reason", "rejected-by-policy")...)

	state = `{"id":"s1","status":"ACCEPTED","planId":"p1"}`
	aioptest.Run(t, srv, transferArgs("p2")...)

	state = `{"id":"s1","status":"ACCEPTED","planId":"p1"}`
	aioptest.Run(t, srv, subArgs("pause", "s1")...)

	if bodies["_reject"] != `{"reason":"rejected-by-policy"}` || bodies["_transfer"] != `{"planId":"p2"}` || bodies["_pause"] != "" {
		t.Errorf("bodies: %q", bodies)
	}
}

// Tier class: pause, reject and transfer are W, resume is D, transfer of a
// live subscription to a MANUAL plan escalates to D (escalation fixture).
func TestTransitionDoDTiers(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		args   []string
		want   string
	}{
		"pause":            {"ACCEPTED", subArgs("pause", "s1"), "write"},
		"reject":           {"PENDING", subArgs("reject", "s1", "--reason", "no"), "write"},
		"resume":           {"PAUSED", subArgs("resume", "s1"), "dangerous"},
		"transfer":         {"ACCEPTED", transferArgs("p2"), "write"},
		"transfer manual":  {"ACCEPTED", transferArgs("p5"), "dangerous"},
		"transfer paused":  {"PAUSED", transferArgs("p5"), "dangerous"},
		"transfer pending": {"PENDING", transferArgs("p5"), "write"},
		// WP11-SEC-R1-05: no validation is not AUTO: fail closed.
		"transfer no validation": {"ACCEPTED", transferArgs("p8"), "dangerous"},
	} {
		srv := newStore(c.status).server()
		if r := aioptest.Run(t, srv, append(c.args, "--dry-run", "-o", "json")...); r.Err != nil ||
			aioptest.DecodeJSON(t, r)["tier"] != c.want || len(srv.Mutating()) != 0 {
			t.Errorf("%s: %v %s", name, r.Err, r.Stdout)
		}
	}

	// The escalated plan names the skipped approval.
	r := aioptest.Run(t, newStore("ACCEPTED").server(), append(transferArgs("p5"), "--dry-run", "-o", "json")...)
	if !strings.Contains(r.Stdout, "approval is skipped") {
		t.Errorf("transfer manual note: %s", r.Stdout)
	}

	other := aioptest.Token(t, aioptest.Run(t, newStore("ACCEPTED").server(), subArgs("close", "s1")...))

	for name, c := range map[string]struct {
		status string
		args   []string
	}{
		"resume":          {"PAUSED", subArgs("resume", "s1")},
		"transfer manual": {"ACCEPTED", transferArgs("p5")},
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

	// Escalation fixture: the token of the W plan (a PENDING subscription
	// moves to the MANUAL plan) does not confirm the same command once the
	// subscription is ACCEPTED (it would keep its access: D).
	st := newStore("PENDING")
	tok, _ := aioptest.DecodeJSON(t, aioptest.Run(t, st.server(), append(transferArgs("p5"), "--dry-run", "-o", "json")...))["confirmToken"].(string)

	st.sub["status"] = "ACCEPTED"
	srv := st.server()

	if r := aioptest.Run(t, srv, append(transferArgs("p5"), "--confirm", tok)...); r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Errorf("write token on the escalated transfer: exit %d, writes %v", r.Code, srv.Mutating())
	}

	if r := confirmRun(t, st.server(), transferArgs("p5")...); r.Err != nil || aioptest.DecodeJSON(t, r)["planId"] != "p5" {
		t.Errorf("escalated transfer, confirmed: %v %s", r.Err, r.Stdout)
	}
}

// Output class: json equals yaml, -o id prints the id, list has a table.
func TestTransitionDoDOutputs(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		args   []string
	}{
		"list":     {"ACCEPTED", subArgs("list")},
		"pause":    {"ACCEPTED", subArgs("pause", "s1")},
		"reject":   {"PENDING", subArgs("reject", "s1", "--reason", "no")},
		"transfer": {"ACCEPTED", transferArgs("p2")},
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

		if id := aioptest.Run(t, newStore(c.status).server(), append(c.args, "-o", "id")...); id.Stdout != "s1\n" {
			t.Errorf("%s -o id: %q", name, id.Stdout)
		}
	}

	tbl := aioptest.Run(t, newStore("ACCEPTED").server(), subArgs("list", "-o", "table")...)
	if tbl.Err != nil || !strings.Contains(tbl.Stdout, "STATUS") || !strings.Contains(tbl.Stdout, "ACCEPTED") {
		t.Fatalf("list table: %v %q", tbl.Err, tbl.Stdout)
	}

	// The result carries the new state and plan.
	r := aioptest.Run(t, newStore("ACCEPTED").server(), append(transferArgs("p2"), "-o", "json")...)
	if d := aioptest.DecodeJSON(t, r); d["status"] != "transferred" || d["planId"] != "p2" || d["state"] != "ACCEPTED" {
		t.Errorf("transfer result: %s", r.Stdout)
	}
}

// Errors class: 401/403/404/500 on the type read and on each leaf's own
// reads give exit 3/4/5/9 and no write.
func TestTransitionDoDErrors(t *testing.T) {
	for name, c := range map[string]struct {
		status, route string
		args          []string
	}{
		"list":           {"ACCEPTED", subsP + `\?.*`, subArgs("list")},
		"pause":          {"ACCEPTED", subsP + "/s1", subArgs("pause", "s1")},
		"reject":         {"PENDING", subsP + "/s1", subArgs("reject", "s1", "--reason", "no")},
		"resume":         {"PAUSED", subsP + "/s1", subArgs("resume", "s1")},
		"transfer":       {"ACCEPTED", subsP + "/s1", transferArgs("p2")},
		"transfer plans": {"ACCEPTED", plansP, transferArgs("p2")},
		"transfer list":  {"ACCEPTED", subsP + `\?.*`, transferArgs("p2")},
	} {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			typeFails := aioptest.New().Status("GET", apiP, status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)

			st := newStore(c.status)
			st.failRoute, st.failStatus = c.route, status

			for _, srv := range []*aioptest.Server{typeFails, st.server()} {
				if r := aioptest.Run(t, srv, c.args...); r.Code != code || len(srv.Mutating()) != 0 {
					t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
				}
			}
		}
	}
}

// Refusal class: malformed ids and missing or bad flags exit 2, no call.
func TestTransitionDoDUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"list arg":           subArgs("list", "s1"),
		"list no api":        {"subscription", "list"},
		"list bad status":    subArgs("list", "--status", "ACCEPTED,PENDING"),
		"list bad page":      subArgs("list", "--page", "0"),
		"pause no id":        subArgs("pause"),
		"pause bad id":       subArgs("pause", "s/1"),
		"reject no reason":   subArgs("reject", "s1"),
		"reject bad id":      subArgs("reject", "..", "--reason", "no"),
		"resume bad id":      subArgs("resume", "s?1"),
		"resume two ids":     subArgs("resume", "s1", "s2"),
		"transfer no plan":   subArgs("transfer", "s1"),
		"transfer bad plan":  transferArgs("p/2"),
		"transfer bad id":    subArgs("transfer", "s#1", "--plan", "p2"),
		"transfer no api":    {"subscription", "transfer", "s1", "--plan", "p2"},
		"transfer bad api":   {"subscription", "transfer", "--api", "a/1", "s1", "--plan", "p2"},
		"pause no api":       {"subscription", "pause", "s1"},
		"reject reason only": subArgs("reject", "--reason", "no"),
	} {
		srv := newStore("ACCEPTED").server()
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// Read-back class: a write the server accepted but did not apply is exit 6
// after exactly one write.
func TestTransitionDoDReadBackMismatch(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		args   []string
		d      bool
	}{
		"pause":    {"ACCEPTED", subArgs("pause", "s1"), false},
		"reject":   {"PENDING", subArgs("reject", "s1", "--reason", "no"), false},
		"resume":   {"PAUSED", subArgs("resume", "s1"), true},
		"transfer": {"ACCEPTED", transferArgs("p2"), false},
	} {
		st := newStore(c.status)
		st.lie = true
		srv := st.server()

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

	// A transfer that changes the subscription's status is a mismatch too.
	srv := aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`).
		JSON("GET", plansP, `[{"id":"p1","status":"PUBLISHED","validation":"AUTO","security":{"type":"API_KEY"}},{"id":"p2","status":"PUBLISHED","validation":"AUTO","security":{"type":"API_KEY"}}]`).
		JSON("GET", subsP+`\?.*`, `{"content":[],"totalElements":0}`)
	moved := false
	srv.Handle("GET", subsP+"/s1", func(string, []byte) (int, string) {
		if moved {
			return 200, `{"id":"s1","status":"PENDING","planId":"p2"}`
		}

		return 200, `{"id":"s1","status":"ACCEPTED","planId":"p1"}`
	})
	srv.Handle("POST", subsP+"/s1/_transfer", func(string, []byte) (int, string) { moved = true; return 200, `{}` })

	if r := aioptest.Run(t, srv, transferArgs("p2")...); r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "status") {
		t.Errorf("transfer status change: exit %d, %s", r.Code, r.Stderr)
	}
}

// State pre-checks (spikes.md WP11-C5, WP11-C6): each stops before any
// write where 4.14.3 would refuse (400/500) or move an ended subscription.
func TestTransitionStateIsCheckedBeforeAnyWrite(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		args   []string
		code   int
		hint   string
	}{
		// 400 subscription.notPausable / subscription.notPaused.
		"pause pending":  {"PENDING", subArgs("pause", "s1"), 6, "subscription accept"},
		"pause closed":   {"CLOSED", subArgs("pause", "s1"), 6, ""},
		"resume pending": {"PENDING", subArgs("resume", "s1"), 6, "subscription accept"},
		"resume closed":  {"CLOSED", subArgs("resume", "s1"), 6, ""},
		// 500 "Cannot reject subscription".
		"reject accepted": {"ACCEPTED", subArgs("reject", "s1", "--reason", "no"), 6, "subscription close"},
		"reject paused":   {"PAUSED", subArgs("reject", "s1", "--reason", "no"), 6, "subscription close"},
		"reject closed":   {"CLOSED", subArgs("reject", "s1", "--reason", "no"), 6, ""},
		// 200: 4.14.3 moves an ended subscription.
		"transfer closed":   {"CLOSED", transferArgs("p2"), 6, "subscription create"},
		"transfer rejected": {"REJECTED", transferArgs("p2"), 6, "subscription create"},
		// 400 plan.transferNotAllowed / 404 plan.notFound.
		"transfer staging":    {"ACCEPTED", transferArgs("p3"), 6, "plan publish"},
		"transfer deprecated": {"ACCEPTED", transferArgs("p4"), 6, ""},
		"transfer keyless":    {"ACCEPTED", transferArgs("p6"), 6, "same security type"},
		"transfer unknown":    {"ACCEPTED", transferArgs("p9"), 5, "plan list"},
	} {
		srv := newStore(c.status).server()
		if r := aioptest.Run(t, srv, c.args...); r.Code != c.code || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, c.hint) {
			t.Errorf("%s: exit %d (want %d), writes %v, %s", name, r.Code, c.code, srv.Mutating(), r.Stderr)
		}
	}

	// Already in the target state or plan: unchanged, nothing sent, no
	// token needed (resume of an ACCEPTED subscription, any transfer to
	// the current plan, even of a CLOSED one).
	for name, c := range map[string]struct {
		status string
		args   []string
	}{
		"pause paused":     {"PAUSED", subArgs("pause", "s1")},
		"resume accepted":  {"ACCEPTED", subArgs("resume", "s1")},
		"reject rejected":  {"REJECTED", subArgs("reject", "s1", "--reason", "no")},
		"transfer current": {"CLOSED", transferArgs("p1")},
	} {
		srv := newStore(c.status).server()
		if r := aioptest.Run(t, srv, append(c.args, "-o", "json")...); r.Err != nil || len(srv.Mutating()) != 0 ||
			aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
			t.Errorf("%s: %v %v %s", name, r.Err, srv.Mutating(), r.Stdout)
		}
	}
}
