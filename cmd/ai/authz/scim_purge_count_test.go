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
	"net/url"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/authz"
	"gravitee.io/gctl/internal/clierr"
)

// The purge plan counts what it deletes, its token is bound to that count,
// --wait checks that nothing of the scope is left, the sync and purge
// outputs carry the run's counters, and a probe of a stored connection
// reads back what it stored. The authz module purges PRINCIPAL entities of
// type User (USERS), Group (GROUPS) or both carrying the connection's
// source (authz 3.25.3 module code); GET /entities filters on source.

// entityTotal is one page of an entity count (perPage 1).
func entityTotal(n int) []reply {
	return ok(fmt.Sprintf(`{"data":[],"page":1,"perPage":1,"total":%d}`, n))
}

// entityQueries returns the query of every GET /entities call.
func entityQueries(r result) []url.Values {
	var out []url.Values

	for _, c := range r.rec.Calls() {
		if c.Method == "GET" && strings.HasSuffix(c.Path, "/modules/authz/entities") {
			q, _ := url.ParseQuery(c.Query)
			out = append(out, q)
		}
	}

	return out
}

func purgeNotes(plan map[string]any) string {
	return strings.Join(toStrings(arr(plan["notes"])), " | ")
}

func TestScimPurgePlanCountsThePrincipals(t *testing.T) {
	for _, c := range []struct {
		scope string
		types []string
		note  string
	}{
		{"BOTH", []string{"User", "Group"}, "(User 3, Group 1 now)"},
		{"USERS", []string{"User"}, "(User 3 now)"},
		{"GROUPS", []string{"Group"}, "(Group 3 now)"},
	} {
		t.Run(c.scope, func(t *testing.T) {
			fk := scimSyncFake(t, false, "SUCCESS")
			fk.routes["GET /entities"] = []reply{entityTotal(3)[0], entityTotal(1)[0]}

			r := run(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", c.scope, "--dry-run")
			if r.err != nil || len(r.mutating()) != 0 {
				t.Fatalf("dry run: %v %v", r.err, r.mutating())
			}

			plan := decodeOut(t, r)
			if notes := purgeNotes(plan); !strings.Contains(notes, "principals with the source scim.corp "+c.note) || strings.Contains(notes, "deletes nothing") {
				t.Fatalf("notes = %s", notes)
			}

			qs := entityQueries(r)
			if len(qs) != len(c.types) {
				t.Fatalf("%d entity reads, want %d", len(qs), len(c.types))
			}

			for i, q := range qs {
				if q.Get("kind") != "PRINCIPAL" || q.Get("entityType") != c.types[i] || q.Get("source") != "scim.corp" || q.Get("perPage") != "1" {
					t.Fatalf("entity read %d: %v", i, q)
				}
			}
		})
	}

	fk := scimSyncFake(t, false, "SUCCESS")
	if _, plan := planToken(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "BOTH"); !strings.Contains(purgeNotes(plan), "(User 0, Group 0 now)") ||
		!strings.Contains(purgeNotes(plan), "the run deletes nothing") {
		t.Fatalf("notes with nothing to delete: %s", purgeNotes(plan))
	}
}

// A token approved for one count is void once the count moves (exit 6,
// no write); a connection without a source and a failed count send no
// write either.
func TestScimPurgeTokenIsBoundToTheCount(t *testing.T) {
	fk := scimSyncFake(t, false, "SUCCESS")
	tok, _ := planToken(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "USERS")

	fk.routes["GET /entities"] = entityTotal(2)
	if r := run(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "USERS", "--confirm", tok); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("stale count: exit %v, writes %v", r.code(), r.mutating())
	}

	fk.routes["GET /scim/connections/"+scimID] = ok(strings.Replace(scimConn, `"source":"scim.corp"`, `"source":""`, 1))
	if r := run(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "USERS", "--dry-run"); r.code() != clierr.CodeConflict || len(entityQueries(r)) != 0 {
		t.Fatalf("no source: exit %v, entity reads %d", r.code(), len(entityQueries(r)))
	}

	fk = scimSyncFake(t, false, "SUCCESS")
	fk.routes["GET /entities"] = []reply{{status: 500, body: `{"message":"boom"}`}}

	if r := run(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "BOTH", "--dry-run"); r.err == nil || len(r.mutating()) != 0 {
		t.Fatalf("count read fails: %v %v", r.err, r.mutating())
	}
}

// --wait follows the purge run to its end, then re-counts: nothing left is
// success; a principal left is a read-back mismatch after one write; a run
// that did not succeed is reported without a re-count.
func TestScimPurgeWaitChecksNothingIsLeft(t *testing.T) {
	t.Cleanup(authz.FastPoll())

	for _, c := range []struct {
		name  string
		final string
		left  int
		code  clierr.Code
		count int
	}{
		{"nothing left", scimPurgedRun, 0, clierr.CodeOK, 2},
		{"a principal left", scimPurgedRun, 1, clierr.CodeConflict, 2},
		{"the run failed", strings.Replace(scimPurgedRun, `"SUCCESS"`, `"FAILED"`, 1), 1, clierr.CodeOK, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := scimSyncFake(t, false, "SUCCESS")
			fk.routes["GET /entities"] = entityTotal(6)
			tok, _ := planToken(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "USERS")

			fk.hits = map[string]int{}
			fk.routes["GET /entities"] = []reply{entityTotal(6)[0], entityTotal(c.left)[0]}
			fk.routes["GET /scim/syncs/runs/"+purgeRunID] = []reply{{body: strings.Replace(scimPurgedRun, `"SUCCESS"`, `"RUNNING"`, 1)}, {body: c.final}}

			r := run(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "USERS", "--confirm", tok, "--wait", "30s")
			if r.code() != c.code || len(r.mutating()) != 1 || len(entityQueries(r)) != c.count {
				t.Fatalf("exit %v (%v), writes %v, entity reads %d", r.code(), r.err, r.mutating(), len(entityQueries(r)))
			}

			if c.code == clierr.CodeConflict {
				if !strings.Contains(r.err.Error(), "read-back mismatch") || !strings.Contains(r.err.Error(), "User 1") {
					t.Fatalf("err = %v", r.err)
				}

				return
			}

			out := decodeOut(t, r)
			if out["kind"] != "PURGE" || out["runStatus"] == "RUNNING" || out["deleted"] != float64(6) {
				t.Fatalf("out = %v", out)
			}
		})
	}
}

// sync start --wait and purge print what the run wrote (counters) and why
// it failed (error), so an agent needs no run get.
func TestScimRunOutputCarriesTheCounters(t *testing.T) {
	t.Cleanup(authz.FastPoll())

	fk := scimSyncFake(t, true, "SUCCESS")
	fk.routes["GET /scim/syncs/runs/"+scimRunID] = []reply{{body: scimSyncRun("RUNNING", false)}, {body: scimWroteRun}}

	r := run(t, fk, "authz", "scim", "sync", "start", scimID, "--wait", "30s")
	if out := decodeOut(t, r); r.err != nil || out["created"] != float64(5) || out["updated"] != float64(1) ||
		out["unchanged"] != float64(1) || out["deleted"] != float64(0) {
		t.Fatalf("start --wait: %v %v", r.err, out)
	}

	failed := strings.Replace(scimSyncRun("FAILED", false), `"processed":0`, `"processed":0,"error":"GET /Groups?startIndex=1 — the directory answered HTTP 404"`, 1)
	fk.routes["GET /scim/syncs/runs/"+scimRunID] = []reply{{body: failed}}

	r = run(t, fk, "authz", "scim", "sync", "start", scimID, "--wait", "30s")
	if out := decodeOut(t, r); r.err != nil || out["status"] != "failed" || !strings.Contains(fmt.Sprint(out["error"]), "HTTP 404") {
		t.Fatalf("start --wait of a failed run: %v %v", r.err, out)
	}

	// A run without counters (an old server) prints no counter keys.
	fk.routes["GET /scim/syncs/runs/"+scimRunID] = ok(`{"id":"` + scimRunID + `","connectionId":"` + scimID + `","kind":"SYNC","status":"RUNNING"}`)
	if out := decodeOut(t, run(t, fk, "authz", "scim", "sync", "start", scimID)); out["created"] != nil || out["error"] != nil {
		t.Fatalf("start without counters: %v", out)
	}
}

// test --connection-id reads back the capabilities the server stores for
// the connection (its own discovery beside the probe) and prints them under
// storedCapabilities; a draft probe stores nothing and reads nothing back.
func TestScimTestReadsBackStoredCapabilities(t *testing.T) {
	stored := []string{"scim", "connection", "test", "--connection-id", scimID}

	fk := scimSyncFake(t, false, "SUCCESS")

	r := run(t, fk, append([]string{"authz"}, stored...)...)
	if r.err != nil {
		t.Fatal(r.err)
	}

	out := decodeOut(t, r)
	if caps := obj(out["storedCapabilities"]); caps["outcome"] != "FAILED" || caps["detail"] != "the directory answered HTTP 404" || out["reachable"] != false {
		t.Fatalf("out = %v", out)
	}

	calls := r.calls()
	if last := calls[len(calls)-1]; last != "GET /scim/connections/"+scimID+"/_capabilities" {
		t.Fatalf("the read-back does not follow the probe: %v", calls)
	}

	for name, caps := range map[string][]reply{
		"gone":       {{status: 404, body: `{"error":"ScimConnectionNotFound","message":"m"}`}},
		"no outcome": ok(`{}`),
	} {
		fk = scimSyncFake(t, false, "SUCCESS")
		fk.routes["GET /scim/connections/"+scimID+"/_capabilities"] = caps

		if r = run(t, fk, append([]string{"authz"}, stored...)...); r.code() != clierr.CodeConflict || len(r.mutating()) != 1 ||
			!strings.Contains(r.err.Error(), "read-back mismatch") {
			t.Fatalf("%s: exit %v, writes %v (%v)", name, r.code(), r.mutating(), r.err)
		}
	}

	fk = scimSyncFake(t, false, "SUCCESS")

	r = runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, scimProbeArgs...)...)
	if out := decodeOut(t, r); r.err != nil || out["storedCapabilities"] != nil {
		t.Fatalf("draft probe: %v %v", r.err, out)
	}

	for _, c := range r.calls() {
		if strings.HasSuffix(c, "/_capabilities") {
			t.Fatalf("a draft probe read capabilities back: %v", r.calls())
		}
	}
}
