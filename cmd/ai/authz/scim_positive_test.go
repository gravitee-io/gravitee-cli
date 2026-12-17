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
	"slices"
	"strings"
	"testing"
)

// The SCIM positive path: a directory that answers SCIM. The live stack
// cannot reach one (its SCIM client refuses private and loopback targets on
// a default install, and the e2e suite may only name example.com), so this
// branch is proved here with the live key names of authz 3.25.3: a
// reachable and authorized probe, discovered capabilities read back, a sync
// that writes principals and ends SUCCESS, and a purge that deletes them.

// scimWroteRun is a finished SYNC run that wrote principals.
const scimWroteRun = `{"id":"` + scimRunID + `","connectionId":"` + scimID + `","kind":"SYNC","mode":"FULL","status":"SUCCESS",` +
	`"cancelRequested":false,"processed":7,"fetched":7,"created":5,"updated":1,"unchanged":1,"deactivated":0,"deleted":0,` +
	`"skippedTotal":0,"changedTotal":6,"startedAt":"2026-12-15T10:00:00Z","finishedAt":"2026-12-15T10:00:03Z"}`

// scimPurgedRun is a finished PURGE run that deleted the synced principals.
const scimPurgedRun = `{"id":"` + purgeRunID + `","connectionId":"` + scimID + `","kind":"PURGE","status":"SUCCESS",` +
	`"cancelRequested":false,"processed":6,"deleted":6,"startedAt":"2026-12-15T10:01:00Z","finishedAt":"2026-12-15T10:01:01Z"}`

const scimDiscovered = `{"outcome":"SUCCESS","discovered":true,"fallback":false,"detail":"ServiceProviderConfig read"}`

func TestScimPositivePath(t *testing.T) {
	t.Run("probe reachable and authorized", scimPositiveProbe)
	t.Run("discover stores discovered capabilities and reads them back", scimPositiveDiscover)
	t.Run("sync writes principals and ends SUCCESS", scimPositiveSync)
	t.Run("purge deletes the synced principals", scimPositivePurge)
}

func scimPositiveProbe(t *testing.T) {
	fk := scimSyncFake(t, true, "SUCCESS")
	fk.routes["POST /scim/connections/_test"] = ok(`{"reachable":true,"authorized":true,"overLimit":false,"appliedLimit":1000,"detail":""}`)

	r := runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, scimProbeArgs...)...)
	if out := decodeOut(t, r); r.err != nil || out["reachable"] != true || out["authorized"] != true ||
		strings.Contains(r.out+r.errOut, scimToken) {
		t.Fatalf("test: %v %s", r.err, r.out)
	}
}

func scimPositiveDiscover(t *testing.T) {
	fk := scimSyncFake(t, true, "SUCCESS")
	fk.routes["POST /scim/connections/"+scimID+"/_discover"] = ok(`{"failure":null,"read":` + scimDiscovered + `}`)
	fk.routes["GET /scim/connections/"+scimID+"/_capabilities"] = ok(scimDiscovered)

	r := run(t, fk, "authz", "scim", "connection", "discover", scimID)
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /scim/connections/"+scimID+"/_discover" ||
		!slices.Contains(r.calls(), "GET /scim/connections/"+scimID+"/_capabilities") {
		t.Fatalf("discover: %v %v", r.err, r.calls())
	}

	if r = run(t, fk, "authz", "scim", "connection", "capabilities", scimID); r.err != nil || decodeOut(t, r)["discovered"] != true {
		t.Fatalf("capabilities: %v %s", r.err, r.out)
	}
}

func scimPositiveSync(t *testing.T) {
	fk := scimSyncFake(t, true, "SUCCESS")
	fk.routes["GET /scim/syncs/runs/"+scimRunID] = []reply{{body: scimSyncRun("RUNNING", false)}, {body: scimWroteRun}}

	r := run(t, fk, "authz", "scim", "sync", "start", scimID, "--full", "--wait", "30s")
	if out := decodeOut(t, r); r.err != nil || out["id"] != scimRunID || out["runStatus"] != "SUCCESS" ||
		out["status"] != "success" || out["processed"] != float64(7) {
		t.Fatalf("start --wait: %v %s", r.err, r.out)
	}

	if got := strings.Join(r.mutating(), ","); got != "POST /scim/syncs/"+scimID {
		t.Fatalf("writes = %s", got)
	}

	// The counters of what the sync wrote are on the run.
	if r = run(t, fk, "authz", "scim", "run", "get", scimRunID); r.err != nil {
		t.Fatalf("run get: %v", r.err)
	} else if out := decodeOut(t, r); out["created"] != float64(5) || out["updated"] != float64(1) {
		t.Fatalf("run get = %v", out)
	}
}

func scimPositivePurge(t *testing.T) {
	fk := scimSyncFake(t, false, "SUCCESS")
	fk.routes["GET /scim/syncs/runs/"+purgeRunID] = ok(scimPurgedRun)

	tok, _ := planToken(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "BOTH")

	r := run(t, fk, "authz", "scim", "sync", "purge", scimID, "--scope", "BOTH", "--confirm", tok)
	if out := decodeOut(t, r); r.err != nil || out["id"] != purgeRunID || out["kind"] != "PURGE" || out["runStatus"] != "SUCCESS" {
		t.Fatalf("purge: %v %s", r.err, r.out)
	}

	if r = run(t, fk, "authz", "scim", "run", "get", purgeRunID); r.err != nil || decodeOut(t, r)["deleted"] != float64(6) {
		t.Fatalf("run get purge: %v %s", r.err, r.out)
	}
}
