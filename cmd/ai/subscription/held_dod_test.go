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
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/subscription"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/factory"
)

// The held-plan check of transfer and the --status of export (wp11
// completion r2 s6, spikes.md WP11-R2S6): 4.14.3 refuses a transfer onto a
// plan where the application has a PENDING, ACCEPTED or PAUSED subscription
// (400 plan.subscribed) and moves it when the one there is CLOSED or
// REJECTED; the list and the export leave CLOSED and REJECTED out unless
// ?status names one.

// held is s2, another subscription of the API.
func held(app, plan, status string) map[string]any {
	return map[string]any{"id": "s2", "applicationId": app, "planId": plan, "status": status}
}

func TestTransferOntoAHeldPlanIsRefusedBeforeAnyWrite(t *testing.T) {
	for _, status := range []string{"PENDING", "ACCEPTED", "PAUSED"} {
		for name, args := range map[string][]string{
			"run":     transferArgs("p2"),
			"dry-run": append(transferArgs("p2"), "--dry-run"),
			// A D transfer (MANUAL target) is refused before the token is asked.
			"manual": transferArgs("p5"),
		} {
			st := newStore("ACCEPTED")

			plan := "p2"
			if name == "manual" {
				plan = "p5"
			}

			st.others = []map[string]any{held("app1", plan, status)}
			srv := st.server()

			r := aioptest.Run(t, srv, args...)
			if r.Code != 6 || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, "s2") ||
				!strings.Contains(r.Stderr, "gctl ai subscription close") {
				t.Errorf("%s held %s: exit %d, writes %v, %s", name, status, r.Code, srv.Mutating(), r.Stderr)
			}

			if st.sub["planId"] != "p1" {
				t.Errorf("%s held %s: moved to %v", name, status, st.sub["planId"])
			}
		}
	}
}

func TestTransferOntoAnEndedOrForeignSubscriptionsPlanMoves(t *testing.T) {
	for name, other := range map[string]map[string]any{
		"closed":     held("app1", "p2", "CLOSED"),
		"rejected":   held("app1", "p2", "REJECTED"),
		"other app":  held("app2", "p2", "ACCEPTED"),
		"other plan": held("app1", "p5", "ACCEPTED"),
	} {
		st := newStore("ACCEPTED")
		st.others = []map[string]any{other}
		srv := st.server()

		r := aioptest.Run(t, srv, append(transferArgs("p2"), "-o", "json")...)
		if r.Err != nil || len(srv.Mutating()) != 1 || aioptest.DecodeJSON(t, r)["planId"] != "p2" {
			t.Errorf("%s: %v, writes %v, %s", name, r.Err, srv.Mutating(), r.Stdout)
		}
	}
}

// A plan held after the check (a race the list did not show): the server's
// 400 plan.subscribed is the same exit 6 and hint after exactly one write,
// and nothing moved.
func TestTransferHeldAfterTheCheckIsAConflict(t *testing.T) {
	st := newStore("ACCEPTED")
	st.hidden = []map[string]any{held("app1", "p2", "ACCEPTED")}
	srv := st.server()

	r := aioptest.Run(t, srv, transferArgs("p2")...)
	if r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "gctl ai subscription close") ||
		st.sub["planId"] != "p1" {
		t.Errorf("race: exit %d, writes %v, plan %v, %s", r.Code, srv.Mutating(), st.sub["planId"], r.Stderr)
	}

	// Any other 400 is not reworded.
	srv = aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`).
		JSON("GET", plansP, `[{"id":"p1","status":"PUBLISHED","validation":"AUTO"},{"id":"p2","status":"PUBLISHED","validation":"AUTO"}]`).
		JSON("GET", subsP+`\?.*`, `{"content":[],"totalElements":0}`).
		JSON("GET", subsP+"/s1", `{"id":"s1","status":"ACCEPTED","planId":"p1","applicationId":"app1"}`).
		Status("POST", subsP+"/s1/_transfer", 400, `{"message":"no","technicalCode":"plan.transferNotAllowed","httpStatus":400}`)

	if r := aioptest.Run(t, srv, transferArgs("p2")...); r.Code != 7 || strings.Contains(r.Stderr, "subscription close") {
		t.Errorf("other 400: exit %d, %s", r.Code, r.Stderr)
	}
}

func TestExportStatus(t *testing.T) {
	dir := t.TempDir()

	for name, c := range map[string]struct {
		extra []string
		route string
		row   string
	}{
		"default":  {nil, "GET " + subsP + "/_export", "ACCEPTED"},
		"closed":   {[]string{"--status", "closed"}, "GET " + subsP + "/_export?status=CLOSED", "CLOSED"},
		"rejected": {[]string{"--status", "REJECTED"}, "GET " + subsP + "/_export?status=REJECTED", "REJECTED"},
	} {
		out := filepath.Join(dir, name+".csv")
		srv := newStore("ACCEPTED").server()

		r := aioptest.Run(t, srv, append(subArgs("export", "-f", out), c.extra...)...)
		if r.Err != nil || !reflect.DeepEqual(srv.Calls(), []string{readAPI, c.route}) {
			t.Errorf("%s: %v %v", name, r.Err, srv.Calls())
		}

		data, err := os.ReadFile(out) //nolint:gosec // test temp file
		if err != nil || !strings.HasSuffix(strings.TrimSpace(string(data)), ";"+c.row) {
			t.Errorf("%s: file %q (%v)", name, data, err)
		}
	}

	// A status outside the five is a usage error before any call.
	srv := newStore("ACCEPTED").server()
	if r := aioptest.Run(t, srv, subArgs("export", "-f", filepath.Join(dir, "x.csv"), "--status", "ended")...); r.Code != 2 ||
		len(srv.Calls()) != 0 {
		t.Errorf("bad status: exit %d, calls %v", r.Code, srv.Calls())
	}

	// The help names the statuses the server leaves out by default.
	root := subscription.NewSubscriptionCmd(&factory.Factory{})
	for _, verb := range []string{"export", "list"} {
		c, _, err := root.Find([]string{verb})
		if err != nil || !strings.Contains(c.Long, "only the PENDING, ACCEPTED and PAUSED") ||
			!strings.Contains(c.Long, "CLOSED or REJECTED") {
			t.Errorf("%s help: %v %q", verb, err, c.Long)
		}
	}

	if c, _, _ := root.Find([]string{"transfer"}); !strings.Contains(c.Long, "already has a PENDING, ACCEPTED or PAUSED subscription") {
		t.Errorf("transfer help: %q", c.Long)
	}
}
