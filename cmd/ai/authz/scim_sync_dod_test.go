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

package authz_test

import (
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// 07 §19 DoD for scim connection list|test|update, scim sync start|
// status|cancel|purge and scim run list|get.

const scimRunID = "77777777-7777-4777-8777-777777777777"

// scimSyncRun is a sync run of scimID in the given status (live keys,
// trimmed).
func scimSyncRun(status string, cancelRequested bool) string {
	c := "false"
	if cancelRequested {
		c = "true"
	}

	return `{"id":"` + scimRunID + `","connectionId":"` + scimID + `","kind":"SYNC","mode":"FULL","status":"` + status +
		`","cancelRequested":` + c + `,"processed":0,"fetched":0,"skippedTotal":0,"changedTotal":0,"startedAt":"2026-12-15T10:00:00Z"}`
}

// scimSyncFake answers every read and write of these leaves: one
// connection (enabled or not) whose latest run has the given status.
func scimSyncFake(t *testing.T, enabled bool, status string) *fakeAuthz {
	t.Helper()

	conn := scimConn
	if enabled {
		conn = strings.Replace(scimConn, `"enabled":false`, `"enabled":true`, 1)
	}

	return newFake(t, map[string][]reply{
		"GET /scim/connections":                              ok(`[` + conn + `]`),
		"GET /scim/connections/" + scimID:                    ok(conn),
		"PUT /scim/connections/" + scimID:                    ok(conn),
		"POST /scim/connections/_test":                       ok(`{"reachable":false,"authorized":false,"overLimit":false,"appliedLimit":1000,"detail":"the directory answered HTTP 404"}`),
		"GET /scim/syncs/" + scimID:                          ok(scimSyncRun(status, false)),
		"POST /scim/syncs/" + scimID:                         ok(scimSyncRun("RUNNING", false)),
		"DELETE /scim/syncs/" + scimID:                       ok(``),
		"GET /scim/syncs/runs/" + scimRunID:                  ok(scimSyncRun(status, status == "RUNNING")),
		"POST /scim/syncs/" + scimID + "/_purge":             ok(purgeRun),
		"GET /scim/syncs/runs/" + purgeRunID:                 ok(purgeRun),
		"GET /scim/syncs/runs":                               ok(listOf(scimSyncRun(status, false))),
		"GET /scim/syncs/runs/_latest":                       ok(`[` + scimSyncRun(status, false) + `]`),
		"GET /scim/connections/" + scimID + "/_capabilities": ok(`{"outcome":"FAILED","discovered":false,"fallback":false,"detail":"the directory answered HTTP 404"}`),
		"GET /entities":                                      ok(listOf()),
	})
}

var scimProbeArgs = []string{"scim", "connection", "test", "--base-url", "https://directory.example.com/scim", "--token-stdin"}

// Escalation fixtures (07 §2): purge is D; a connection update escalates
// W->D when the stored token would follow a new base URL or auth type,
// enabled or deactivateAbsent turns off, or the identity mapping changes.
// Negative fixtures stay W: sync start and cancel, test (draft and stored),
// update of the name, of the sync limit and of the base URL with a new
// token. Every dry run sends nothing; every D plan is refused without a
// token and with --yes but no TTY, with zero writes.
func TestScimSyncEscalationFixtures(t *testing.T) {
	for _, c := range []struct {
		name    string
		enabled bool
		status  string
		args    []string
		tier    string
	}{
		{"sync purge", false, "SUCCESS", []string{"scim", "sync", "purge", scimID, "--scope", "BOTH"}, "dangerous"},
		{"update: enabled turns off", true, "SUCCESS", []string{"scim", "connection", "update", scimID, "--enabled=false"}, "dangerous"},
		{"update: base URL keeps the stored token", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "--base-url", "https://other.example.com/scim"}, "dangerous"},
		{"update: auth type keeps the stored token", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "--auth-type", "BASIC"}, "dangerous"},
		{"update: deactivateAbsent turns off", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "-f", writeFile(t, "d.json", `{"deactivateAbsent":false}`)}, "dangerous"},
		{"update: identity mapping", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "-f", writeFile(t, "i.json", `{"identifierAttributePath":"userName"}`)}, "dangerous"},
		{"sync start (negative)", true, "SUCCESS", []string{"scim", "sync", "start", scimID, "--full"}, "write"},
		{"sync cancel (negative)", true, "RUNNING", []string{"scim", "sync", "cancel", scimID}, "write"},
		{"test --base-url (negative)", false, "SUCCESS", scimProbeArgs, "write"},
		{"test --connection-id (negative)", false, "SUCCESS", []string{"scim", "connection", "test", "--connection-id", scimID}, "write"},
		{"update: name (negative)", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "--name", "renamed"}, "write"},
		{"update: sync limit (negative)", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "-f", writeFile(t, "l.json", `{"syncLimit":5}`)}, "write"},
		{"update: enabled turns on (negative)", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "--enabled=true"}, "write"},
		{"update: base URL with a new token (negative)", false, "SUCCESS", []string{"scim", "connection", "update", scimID, "--base-url", "https://other.example.com/scim", "--token-stdin"}, "write"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := scimSyncFake(t, c.enabled, c.status)
			args := append([]string{"authz"}, c.args...)
			o := runOpts{stdin: scimToken}

			r := runWith(t, fk, o, append(args, "--dry-run", "-o", "json")...)
			if r.err != nil || len(r.mutating()) != 0 {
				t.Fatalf("dry run: %v %v %s", r.err, r.mutating(), r.errOut)
			}

			if plan := decodeOut(t, r); plan["tier"] != c.tier {
				t.Fatalf("tier = %v, want %s", plan["tier"], c.tier)
			}

			if c.tier != "dangerous" {
				return
			}

			for _, extra := range [][]string{nil, {"--yes"}} {
				fk.hits = map[string]int{}
				if r = runWith(t, fk, o, append(args, extra...)...); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
					t.Fatalf("%v without a token: %v %v", extra, r.code(), r.mutating())
				}
			}
		})
	}
}

// The W leaves run without a token and send exactly their one write.
func TestScimSyncWriteLeavesNeedNoToken(t *testing.T) {
	for _, c := range []struct {
		enabled bool
		status  string
		args    []string
		write   string
	}{
		{true, "SUCCESS", []string{"scim", "sync", "start", scimID}, "POST /scim/syncs/" + scimID},
		{true, "RUNNING", []string{"scim", "sync", "cancel", scimID}, "DELETE /scim/syncs/" + scimID},
		{false, "SUCCESS", scimProbeArgs, "POST /scim/connections/_test"},
		{false, "SUCCESS", []string{"scim", "connection", "test", "--connection-id", scimID}, "POST /scim/connections/_test"},
		{false, "SUCCESS", []string{"scim", "connection", "update", scimID, "--name", "corp"}, ""},
	} {
		fk := scimSyncFake(t, c.enabled, c.status)

		r := runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, c.args...)...)
		if r.err != nil || strings.Join(r.mutating(), ",") != c.write {
			t.Fatalf("%v: %v, writes %v, want %q", c.args, r.err, r.mutating(), c.write)
		}

		if strings.Contains(r.out+r.errOut, scimToken) {
			t.Fatalf("%v printed the token", c.args)
		}
	}

	// A real name change is one PUT (the stored name is "corp").
	fk := scimSyncFake(t, false, "SUCCESS")
	fk.routes["GET /scim/connections/"+scimID] = []reply{{body: scimConn}, {body: strings.Replace(scimConn, `"name":"corp"`, `"name":"renamed"`, 1)}}

	if r := run(t, fk, "authz", "scim", "connection", "update", scimID, "--name", "renamed"); r.err != nil ||
		strings.Join(r.mutating(), ",") != "PUT /scim/connections/"+scimID || decodeOut(t, r)["status"] != "updated" {
		t.Fatalf("update --name: %v %v", r.err, r.mutating())
	}
}

// Read-back after a write: sync start and purge read their own run back
// by id (it must exist, belong to the connection and be of the right
// kind), cancel reads the run it canceled, update reads the connection.
// A mismatch is exit 6 after exactly one write.
func TestScimSyncReadBackMismatches(t *testing.T) {
	otherConn := strings.Replace(scimSyncRun("RUNNING", false), `"connectionId":"`+scimID, `"connectionId":"`+goneID, 1)
	gone := []reply{{status: 404, body: `{"error":"ScimSyncRunNotFound","message":"m"}`}}

	for _, c := range []struct {
		name    string
		enabled bool
		status  string
		route   string
		replies []reply
		args    []string
	}{
		{"start: the run is gone", true, "SUCCESS", "GET /scim/syncs/runs/" + scimRunID, gone, []string{"scim", "sync", "start", scimID}},
		{"start: the run is another connection's", true, "SUCCESS", "GET /scim/syncs/runs/" + scimRunID, ok(otherConn), []string{"scim", "sync", "start", scimID}},
		{"start: the run is a purge", true, "SUCCESS", "GET /scim/syncs/runs/" + scimRunID, ok(strings.Replace(scimSyncRun("RUNNING", false), `"SYNC"`, `"PURGE"`, 1)), []string{"scim", "sync", "start", scimID}},
		{"cancel: not requested", true, "RUNNING", "GET /scim/syncs/runs/" + scimRunID, ok(scimSyncRun("RUNNING", false)), []string{"scim", "sync", "cancel", scimID}},
		{"cancel: the run is gone", true, "RUNNING", "GET /scim/syncs/runs/" + scimRunID, gone, []string{"scim", "sync", "cancel", scimID}},
		{"purge: the run is gone", false, "SUCCESS", "GET /scim/syncs/runs/" + purgeRunID, gone, []string{"scim", "sync", "purge", scimID, "--scope", "USERS"}},
		{"purge: the run is a sync", false, "SUCCESS", "GET /scim/syncs/runs/" + purgeRunID, ok(strings.Replace(purgeRun, `"PURGE"`, `"SYNC"`, 1)), []string{"scim", "sync", "purge", scimID, "--scope", "USERS"}},
		{"update: another name stored", false, "SUCCESS", "GET /scim/connections/" + scimID, []reply{{body: scimConn}, {body: scimConn}}, []string{"scim", "connection", "update", scimID, "--name", "renamed"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := scimSyncFake(t, c.enabled, c.status)
			fk.routes[c.route] = c.replies
			args := append([]string{"authz"}, c.args...)

			if strings.Contains(c.name, "purge") {
				tok, _ := planToken(t, fk, args...)
				fk.hits = map[string]int{}
				args = append(args, "--confirm", tok)
			}

			r := run(t, fk, args...)
			if r.code() != clierr.CodeConflict || len(r.mutating()) != 1 || !strings.Contains(r.err.Error(), "read-back mismatch") {
				t.Fatalf("exit %v, mutating %v (%v)", r.code(), r.mutating(), r.err)
			}
		})
	}
}

// A connection or run that is gone is exit 5 with zero writes, with and
// without --dry-run; a connection that never ran has no status (exit 5)
// and nothing to cancel (exit 6). Non-UUID ids are exit 2 with no call.
func TestScimSyncMissingObjectsExit5(t *testing.T) {
	notFound := func(code string) []reply {
		return []reply{{status: 404, body: `{"error":"` + code + `","message":"m"}`}}
	}
	fk := newFake(t, map[string][]reply{
		"GET /scim/connections/" + goneID:   notFound("ScimConnectionNotFound"),
		"GET /scim/syncs/" + goneID:         notFound("ScimSyncRunNotFound"),
		"GET /scim/syncs/runs/" + goneID:    notFound("ScimSyncRunNotFound"),
		"GET /scim/connections/" + scimID:   ok(strings.Replace(scimConn, `"enabled":false`, `"enabled":true`, 1)),
		"GET /scim/syncs/" + scimID:         notFound("ScimSyncRunNotFound"),
		"POST /scim/connections/_test":      notFound("ScimConnectionNotFound"),
		"GET /scim/syncs/runs/" + scimRunID: notFound("ScimSyncRunNotFound"),
	})

	for _, args := range [][]string{
		{"scim", "connection", "update", goneID, "--name", "x"},
		{"scim", "connection", "update", goneID, "--name", "x", "--dry-run"},
		{"scim", "connection", "test", "--connection-id", goneID},
		{"scim", "connection", "test", "--connection-id", goneID, "--dry-run"},
		{"scim", "sync", "start", goneID},
		{"scim", "sync", "start", goneID, "--dry-run"},
		{"scim", "sync", "cancel", goneID},
		{"scim", "sync", "cancel", goneID, "--dry-run"},
		{"scim", "sync", "purge", goneID, "--scope", "BOTH"},
		{"scim", "sync", "purge", goneID, "--scope", "BOTH", "--dry-run"},
		{"scim", "sync", "status", goneID},
		{"scim", "sync", "status", scimID},
		{"scim", "run", "get", goneID},
	} {
		r := run(t, fk, append([]string{"authz"}, args...)...)
		if r.code() != clierr.CodeNotFound || len(r.mutating()) != 0 {
			t.Fatalf("%v: exit %v, mutating %v (%v)", args, r.code(), r.mutating(), r.err)
		}
	}

	// A connection that exists but never ran: cancel has nothing to stop.
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		if r := run(t, fk, append([]string{"authz", "scim", "sync", "cancel", scimID}, extra...)...); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
			t.Fatalf("cancel of a never-run connection %v: exit %v, mutating %v", extra, r.code(), r.mutating())
		}
	}

	for _, args := range [][]string{
		{"scim", "connection", "update", "not-a-uuid", "--name", "x"},
		{"scim", "connection", "test", "--connection-id", "not-a-uuid"},
		{"scim", "sync", "start", "not-a-uuid"},
		{"scim", "sync", "cancel", "not-a-uuid"},
		{"scim", "sync", "purge", "not-a-uuid", "--scope", "BOTH"},
		{"scim", "sync", "status", "not-a-uuid"},
		{"scim", "run", "get", "not-a-uuid"},
		{"scim", "run", "list", "--connection", "not-a-uuid"},
	} {
		if r := run(t, fk, append([]string{"authz"}, args...)...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
			t.Fatalf("%v: exit %v, calls %v", args, r.code(), r.calls())
		}
	}
}

// Reruns: a cancel with nothing running and a start while a sync runs are
// exit 6 with no further write; an update to the stored values is
// unchanged with no write. A cancel token stays valid while the run's
// counters move (the plan digests the run's id and status only).
func TestScimSyncIdempotentReruns(t *testing.T) {
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := scimSyncFake(t, true, "CANCELED")
		if r := run(t, fk, append([]string{"authz", "scim", "sync", "cancel", scimID}, extra...)...); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
			t.Fatalf("cancel again %v: exit %v, mutating %v", extra, r.code(), r.mutating())
		}
	}

	fk := scimSyncFake(t, true, "RUNNING")
	fk.routes["POST /scim/syncs/"+scimID] = []reply{{status: 409, body: `{"error":"ScimSyncRunning","message":"m"}`}}

	if r := run(t, fk, "authz", "scim", "sync", "start", scimID); r.code() != clierr.CodeConflict || len(r.mutating()) != 1 {
		t.Fatalf("start while running: exit %v, mutating %v", r.code(), r.mutating())
	}

	fk = scimSyncFake(t, false, "SUCCESS")
	if r := run(t, fk, "authz", "scim", "connection", "update", scimID, "--name", "corp", "--enabled=false"); r.err != nil ||
		len(r.mutating()) != 0 || decodeOut(t, r)["status"] != "unchanged" {
		t.Fatalf("update to the stored values: %v %v", r.err, r.mutating())
	}

	fk = scimSyncFake(t, true, "RUNNING")
	tok, _ := planToken(t, fk, "authz", "scim", "sync", "cancel", scimID)
	fk.routes["GET /scim/syncs/"+scimID] = ok(strings.Replace(scimSyncRun("RUNNING", false), `"processed":0`, `"processed":42`, 1))

	if r := run(t, fk, "authz", "scim", "sync", "cancel", scimID, "--confirm", tok); r.err != nil || decodeOut(t, r)["cancelRequested"] != true {
		t.Fatalf("cancel with a token while the run moves: %v", r.err)
	}
}

// sync start --wait follows the run it started (by id), not the
// connection's latest run, and reports its end.
func TestScimSyncWaitFollowsItsOwnRun(t *testing.T) {
	fk := scimSyncFake(t, true, "SUCCESS")
	fk.routes["GET /scim/syncs/runs/"+scimRunID] = []reply{{body: scimSyncRun("RUNNING", false)}, {body: scimSyncRun("FAILED", false)}}
	fk.routes["GET /scim/syncs/"+scimID] = ok(strings.Replace(scimSyncRun("RUNNING", false), scimRunID, purgeRunID, 1))

	r := run(t, fk, "authz", "scim", "sync", "start", scimID, "--wait", "30s")
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}

	if out := decodeOut(t, r); out["id"] != scimRunID || out["runStatus"] != "FAILED" || out["status"] != "failed" {
		t.Fatalf("out = %v", out)
	}

	for _, c := range r.calls() {
		if c == "GET /scim/syncs/"+scimID {
			t.Fatalf("--wait read the latest run instead of its own: %v", r.calls())
		}
	}
}

// Read shapes: the reads print the server's keys (live on authz 3.25.3),
// a list never shows a token, test prints the probe result, and the plans
// name the run and the principals' source.
func TestScimSyncReadShapes(t *testing.T) {
	fk := scimSyncFake(t, true, "RUNNING")

	for _, c := range []struct {
		args []string
		keys []string
	}{
		{[]string{"scim", "sync", "status", scimID}, []string{"id", "connectionId", "kind", "status", "cancelRequested", "processed"}},
		{[]string{"scim", "run", "get", scimRunID}, []string{"id", "connectionId", "kind", "mode", "status", "startedAt"}},
		{[]string{"scim", "run", "list"}, []string{"data", "pagination"}},
		{[]string{"scim", "run", "list", "--latest"}, []string{"data"}},
		{[]string{"scim", "connection", "list"}, []string{"data"}},
		{scimProbeArgs, []string{"reachable", "authorized", "overLimit", "appliedLimit"}},
	} {
		r := runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, c.args...)...)

		out := decodeOut(t, r)
		for _, k := range c.keys {
			if _, ok := out[k]; !ok {
				t.Fatalf("%v: no %s in %v", c.args, k, out)
			}
		}

		if strings.Contains(r.out, `"token"`) || strings.Contains(r.out, scimToken) {
			t.Fatalf("%v prints a token", c.args)
		}
	}

	if r := run(t, fk, "authz", "scim", "run", "list", "-o", "id"); r.err != nil || strings.TrimSpace(r.out) != scimRunID {
		t.Fatalf("run list -o id: %v %q", r.err, r.out)
	}

	_, plan := planToken(t, fk, "authz", "scim", "sync", "cancel", scimID)
	if items := arr(plan["items"]); len(items) != 1 || !strings.Contains(fmt.Sprint(obj(items[0])["description"]), scimRunID) {
		t.Fatalf("cancel plan items: %v", plan["items"])
	}

	_, plan = planToken(t, fk, "authz", "scim", "sync", "start", scimID)
	if notes := strings.Join(toStrings(arr(plan["notes"])), " "); !strings.Contains(notes, "scim.corp") {
		t.Fatalf("start notes: %v", plan["notes"])
	}

	fk = scimSyncFake(t, false, "SUCCESS")
	if _, plan = planToken(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "GROUPS"); !strings.Contains(strings.Join(toStrings(arr(plan["notes"])), " "), "groups principals with the source scim.corp") {
		t.Fatalf("purge notes: %v", plan["notes"])
	}
}
