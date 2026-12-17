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
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// 07 §19 DoD for policy get|list|update|disable|validate, principals
// sync|sync-status and schema base get|create|get|list|validate.

const schemaID = "55555555-5555-4555-8555-555555555555"

// policySchemaFake answers every read these leaves make before their
// plan: a policy in the given status, an empty schema list and a finished
// principal sync.
func policySchemaFake(t *testing.T, status string) *fakeAuthz {
	t.Helper()

	return newFake(t, map[string][]reply{
		"GET /policies/" + polID:               ok(policyJSON(polID, "n", status, harmless)),
		"PUT /policies/" + polID:               ok(`{}`),
		"POST /policies/" + polID + "/disable": ok(`{}`),
		"GET /schemas":                         ok(`[]`),
		"POST /schemas/impact":                 ok(impact),
		"POST /schemas":                        ok(`{"id":"` + schemaID + `"}`),
		"GET /users/sync":                      ok(`{"jobId":"j1","status":"SUCCESS","entitiesUpserted":3}`),
		"POST /users/sync":                     ok(`{"jobId":"j2","status":"QUEUED"}`),
	})
}

// Escalation fixtures (07 §2): policy update escalates W→D on a DEPLOYED
// policy and on --allow-broad-permit; a DRAFT or DISABLED update stays W
// (negative fixtures); disable and schema create are D; principals sync is
// W. Every dry run sends no write; every D plan is refused without a token
// and with --yes but no TTY, with zero writes.
func TestPolicySchemaEscalationFixtures(t *testing.T) {
	text := writeFile(t, "p.gapl", `forbid(principal == User::"b", action, resource);`)
	broad := writeFile(t, "b.gapl", "permit(principal, action, resource);")
	schema := writeFile(t, "s.txt", "entity A;")

	for _, c := range []struct {
		name, status string
		args         []string
		tier         string
	}{
		{"update of a DRAFT (negative)", "DRAFT", []string{"policy", "update", polID, "--text-file", text}, "write"},
		{"update of a DISABLED (negative)", "DISABLED", []string{"policy", "update", polID, "--text-file", text}, "write"},
		{"update of a DRAFT name only (negative)", "DRAFT", []string{"policy", "update", polID, "--name", "m"}, "write"},
		{"update of a DEPLOYED (T: live enforcement)", "DEPLOYED", []string{"policy", "update", polID, "--text-file", text}, "dangerous"},
		{"update of a DEPLOYED name only", "DEPLOYED", []string{"policy", "update", polID, "--name", "m"}, "dangerous"},
		{"update --allow-broad-permit of a DRAFT", "DRAFT", []string{"policy", "update", polID, "--text-file", broad, "--allow-broad-permit"}, "dangerous"},
		{"disable", "DEPLOYED", []string{"policy", "disable", polID}, "dangerous"},
		{"schema create", "DRAFT", []string{"schema", "create", "--name", "s", "--schema-file", schema, "--target", "team"}, "dangerous"},
		{"principals sync", "DRAFT", []string{"principals", "sync"}, "write"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := policySchemaFake(t, c.status)
			args := append([]string{"authz"}, c.args...)

			r := run(t, fk, append(args, "--dry-run", "-o", "json")...)
			if r.err != nil || !allPreviews(r.mutating()) {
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
				if r = run(t, fk, append(args, extra...)...); r.code() != clierr.CodeUsage || !allPreviews(r.mutating()) {
					t.Fatalf("%v without a token: %v %v", extra, r.code(), r.mutating())
				}
			}
		})
	}

	// A broad permit without --allow-broad-permit is refused (exit 10).
	if r := run(t, policySchemaFake(t, "DRAFT"), "authz", "policy", "update", polID, "--text-file", broad); r.code() != clierr.CodeFindings || len(r.mutating()) != 0 {
		t.Fatalf("broad permit: %v %v", r.code(), r.mutating())
	}
}

// W leaves run without a token: update of a DRAFT and principals sync each
// send exactly their one write.
func TestPolicySchemaWriteLeavesNeedNoToken(t *testing.T) {
	fk := policySchemaFake(t, "DRAFT")
	fk.routes["GET /policies/"+polID] = []reply{{body: policyJSON(polID, "n", "DRAFT", harmless)}, {body: policyJSON(polID, "m", "DRAFT", harmless)}}

	if r := run(t, fk, "authz", "policy", "update", polID, "--name", "m"); r.err != nil || strings.Join(r.mutating(), ",") != "PUT /policies/"+polID {
		t.Fatalf("update: %v %v", r.err, r.mutating())
	}

	fk = policySchemaFake(t, "DRAFT")
	if r := run(t, fk, "authz", "principals", "sync"); r.err != nil || strings.Join(r.mutating(), ",") != "POST /users/sync" {
		t.Fatalf("sync: %v %v", r.err, r.mutating())
	}
}

// The server refuses DRAFT -> DISABLED (409 InvalidStatusTransition), so
// disable of a DRAFT exits 6 before the plan, with and without --dry-run.
func TestPolicyDisableOfADraftExits6(t *testing.T) {
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := policySchemaFake(t, "DRAFT")

		r := run(t, fk, append([]string{"authz", "policy", "disable", polID}, extra...)...)
		if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 || !strings.Contains(clierr.Classify(r.err).Hint, "policy delete") {
			t.Fatalf("%v: exit %v, mutating %v, err %v", extra, r.code(), r.mutating(), r.err)
		}
	}
}

// A target that already holds a schema exits 6 before the plan (the
// server's impact preview does not show it; the create would get 409).
func TestSchemaCreateOnATakenTargetExits6(t *testing.T) {
	text := writeFile(t, "s.txt", "entity B;")

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := policySchemaFake(t, "DRAFT")
		fk.routes["GET /schemas"] = ok(`[` + schemaDoc + `]`)

		r := run(t, fk, append([]string{"authz", "schema", "create", "--name", "other", "--schema-file", text, "--target", "team"}, extra...)...)
		if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
			t.Fatalf("%v: exit %v, mutating %v", extra, r.code(), r.mutating())
		}

		e := clierr.Classify(r.err)
		if d, _ := e.Details.(map[string]any); d["target"] != "team" || d["id"] != schemaID || !strings.Contains(e.Hint, "schema update "+schemaID) {
			t.Fatalf("details %v hint %q", e.Details, e.Hint)
		}
	}
}

// Read-back after a write: a stored state that does not match is exit 6.
func TestPolicySchemaReadBackMismatches(t *testing.T) {
	text := writeFile(t, "p.gapl", `forbid(principal == User::"b", action, resource);`)
	schema := writeFile(t, "s.txt", "entity A;")
	other := strings.Replace(schemaDoc, "entity A;", "entity Z;", 1)

	for _, c := range []struct {
		name   string
		status string
		setup  func(fk *fakeAuthz)
		args   []string
	}{
		{"update: the text is not stored", "DRAFT", nil, []string{"policy", "update", polID, "--text-file", text}},
		{"update: the targets are not stored", "DRAFT", nil, []string{"policy", "update", polID, "--target", "t2"}},
		{"update: the name is not stored", "DRAFT", nil, []string{"policy", "update", polID, "--name", "m"}},
		{"update of a DEPLOYED: the text is not stored", "DEPLOYED", nil, []string{"policy", "update", polID, "--text-file", text}},
		{"disable: stays DEPLOYED", "DEPLOYED", nil, []string{"policy", "disable", polID}},
		{"schema create: not listed after the POST", "DRAFT", nil,
			[]string{"schema", "create", "--name", "team-schema", "--schema-file", schema, "--target", "team"}},
		{"schema create: another text stored", "DRAFT", func(fk *fakeAuthz) {
			fk.routes["GET /schemas"] = []reply{{body: `[]`}, {body: `[]`}, {body: `[` + other + `]`}}
		}, []string{"schema", "create", "--name", "team-schema", "--schema-file", schema, "--target", "team"}},
		{"schema create: other targets stored", "DRAFT", func(fk *fakeAuthz) {
			fk.routes["GET /schemas"] = []reply{{body: `[]`}, {body: `[]`}, {body: `[` + strings.Replace(schemaDoc, `["team"]`, `["x"]`, 1) + `]`}}
		}, []string{"schema", "create", "--name", "team-schema", "--schema-file", schema, "--target", "team"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := policySchemaFake(t, c.status)
			if c.setup != nil {
				c.setup(fk)
			}

			args := append([]string{"authz"}, c.args...)
			if c.status == "DRAFT" && strings.HasPrefix(c.args[0], "policy") {
				// W: no token needed.
				if r := run(t, fk, args...); r.code() != clierr.CodeConflict || len(r.mutating()) != 1 {
					t.Fatalf("exit %v, mutating %v (%v)", r.code(), r.mutating(), r.err)
				}

				return
			}

			// Replies in order: the dry run's list read, the confirmed run's
			// pre-check, then its read-back.
			tok, _ := planToken(t, fk, args...)

			if r := run(t, fk, append(args, "--confirm", tok)...); r.code() != clierr.CodeConflict || allPreviews(r.mutating()) {
				t.Fatalf("exit %v, mutating %v (%v)", r.code(), r.mutating(), r.err)
			}
		})
	}
}

// A policy or schema that is gone is exit 5 with zero mutating calls, for
// the reads and for the W/D leaves (their idempotent rerun after a delete).
func TestPolicySchemaMissingObjectsExit5(t *testing.T) {
	text := writeFile(t, "p.gapl", harmless)
	fk := newFake(t, map[string][]reply{
		"GET /policies/" + goneID:            {{status: 404, body: `{"error":"PolicyNotFound","message":"m"}`}},
		"GET /schemas":                       ok(`[` + schemaDoc + `]`),
		"GET /schemas/" + goneID + "/parsed": {{status: 404, body: `{"error":"SchemaNotFound","message":"m"}`}},
	})

	for _, args := range [][]string{
		{"policy", "get", goneID},
		{"policy", "get", goneID, "--text"},
		{"policy", "update", goneID, "--text-file", text},
		{"policy", "update", goneID, "--text-file", text, "--dry-run"},
		{"policy", "disable", goneID},
		{"policy", "disable", goneID, "--dry-run"},
		{"schema", "get", goneID},
		{"schema", "get", goneID, "--parsed"},
	} {
		r := run(t, fk, append([]string{"authz"}, args...)...)
		if r.code() != clierr.CodeNotFound || len(r.mutating()) != 0 {
			t.Fatalf("%v: exit %v, mutating %v", args, r.code(), r.mutating())
		}
	}
}

// policy validate: the server's 400 for an unknown target or a syntax
// error is a not-valid result on stdout and exit 10, with the message.
func TestPolicyValidateServerRefusals(t *testing.T) {
	text := writeFile(t, "p.gapl", harmless)

	for _, c := range []struct{ errName, msg string }{
		{"UnknownTarget", "unknown target dr-x"},
		{"InvalidArgument", "line 1:8 unexpected end"},
	} {
		fk := newFake(t, map[string][]reply{"POST /policies/validate": {{status: 400, body: `{"error":"` + c.errName + `","message":"` + c.msg + `"}`}}})

		r := run(t, fk, "authz", "policy", "validate", "--text-file", text, "--target", "dr-x")
		if r.code() != clierr.CodeFindings {
			t.Fatalf("%s: exit %v", c.errName, r.code())
		}

		out := decodeOut(t, r)
		if out["valid"] != false || !strings.Contains(strings.Join(toStrings(arr(out["errors"])), " "), c.msg) {
			t.Fatalf("%s: out = %v", c.errName, out)
		}
	}

	// No text: usage error, nothing sent.
	if r := run(t, newFake(t, nil), "authz", "policy", "validate", "--name", "n"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("no text: %v %v", r.code(), r.calls())
	}
}

// policy list and get output shapes: the list is a page envelope with the
// policy columns; get --text prints only the sanitised policy text.
func TestPolicyReadShapes(t *testing.T) {
	ctrl := "forbid(principal == User::\"a\x1b[31m\", action, resource);\n"
	fk := newFake(t, map[string][]reply{
		"GET /policies":          ok(listOf(policyJSON(polID, "n", "DRAFT", harmless))),
		"GET /policies/" + polID: ok(policyJSON(polID, "n", "DRAFT", ctrl)),
	})

	out := decodeOut(t, run(t, fk, "authz", "policy", "list"))
	for _, k := range []string{"data", "pagination", "truncated"} {
		if _, ok := out[k]; !ok {
			t.Fatalf("list envelope has no %s: %v", k, out)
		}
	}

	if r := run(t, fk, "authz", "policy", "list", "-o", "id"); r.err != nil || strings.TrimSpace(r.out) != polID {
		t.Fatalf("-o id: %v %q", r.err, r.out)
	}

	r := run(t, fk, "authz", "policy", "get", polID, "--text", "-o", "table")
	if r.err != nil || strings.Contains(r.out, "\x1b") || !strings.Contains(r.out, `User::"a`) {
		t.Fatalf("--text: %v %q", r.err, r.out)
	}
}

// schema base get, list and get output shapes, and the principal sync
// status keys.
func TestSchemaAndPrincipalReadShapes(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /schema":     ok(`{"schema":"entity A;"}`),
		"GET /schemas":    ok(`[` + schemaDoc + `]`),
		"GET /users/sync": ok(fixture(t, "authz.users-sync")),
	})

	if out := decodeOut(t, run(t, fk, "authz", "schema", "base", "get")); out["schema"] != "entity A;" {
		t.Fatalf("base get: %v", out)
	}

	list := decodeOut(t, run(t, fk, "authz", "schema", "list"))
	if items := arr(list["data"]); len(items) != 1 || obj(items[0])["id"] != schemaID {
		t.Fatalf("list: %v", list)
	}

	if got := decodeOut(t, run(t, fk, "authz", "schema", "get", schemaID)); got["name"] != "team-schema" || got["schema"] != "entity A;" {
		t.Fatalf("get: %v", got)
	}

	if r := run(t, fk, "authz", "schema", "get", "not-a-uuid"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("non-UUID id: %v %v", r.code(), r.calls())
	}

	st := decodeOut(t, run(t, fk, "authz", "principals", "sync-status"))
	for _, k := range []string{"jobId", "status"} {
		if _, ok := st[k]; !ok {
			t.Fatalf("sync-status has no %s: %v", k, st)
		}
	}
}

// principals sync --wait polls the status until the started job ends and
// reports its final status.
func TestPrincipalsSyncWaitReportsTheEnd(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"POST /users/sync": ok(`{"jobId":"j2","status":"QUEUED"}`),
		"GET /users/sync": {
			{body: `{"jobId":"j1","status":"SUCCESS","entitiesUpserted":3}`},
			{body: `{"jobId":"j2","status":"RUNNING"}`},
			{body: `{"jobId":"j2","status":"SUCCESS","entitiesUpserted":4}`},
		},
	})

	r := run(t, fk, "authz", "principals", "sync", "--wait", "30s")
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}

	out := decodeOut(t, r)
	if out["status"] != "success" || out["syncJobId"] != "j2" || out["entitiesUpserted"] != float64(4) {
		t.Fatalf("out = %v", out)
	}

	// A status of another job is reported as started, not as its outcome.
	other := newFake(t, map[string][]reply{
		"POST /users/sync": ok(`{"jobId":"j3","status":"QUEUED"}`),
		"GET /users/sync":  ok(`{"jobId":"j1","status":"SUCCESS"}`),
	})
	if out = decodeOut(t, run(t, other, "authz", "principals", "sync")); out["status"] != "started" {
		t.Fatalf("other job: %v", out)
	}

	// The plan names the POST and its kind.
	_, plan := planToken(t, policySchemaFake(t, "DRAFT"), "authz", "principals", "sync")
	items, _ := json.Marshal(plan["items"])

	if !strings.Contains(string(items), `"method":"POST"`) || !strings.Contains(string(items), `users/sync"`) || !strings.Contains(string(items), "PrincipalSync") {
		t.Fatalf("plan items = %s", items)
	}
}

func toStrings(v []any) []string {
	out := make([]string, 0, len(v))
	for _, x := range v {
		s, _ := x.(string)
		out = append(out, s)
	}

	return out
}

// principals sync reads the last sync before it plans: a running one exits 6
// with no write (with and without --dry-run), a failed read exits with its
// class and no write, a server with no sync yet (404) still plans, and the
// plan says the write is environment-wide and what the last sync upserted.
func TestPrincipalsSyncReadsTheLastSyncFirst(t *testing.T) {
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		busy := newFake(t, map[string][]reply{
			"GET /users/sync":  ok(`{"jobId":"j1","status":"RUNNING"}`),
			"POST /users/sync": ok(`{"jobId":"j2","status":"QUEUED"}`),
		})

		r := run(t, busy, append([]string{"authz", "principals", "sync"}, extra...)...)
		if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 || !strings.Contains(clierr.Classify(r.err).Hint, "sync-status") ||
			strings.Contains(r.out, "PrincipalSync") {
			t.Fatalf("running %v: code %d, writes %v, out %s", extra, r.code(), r.mutating(), r.out)
		}
	}

	broken := newFake(t, map[string][]reply{
		"GET /users/sync":  {{status: 500, body: `{"message":"boom"}`}},
		"POST /users/sync": ok(`{"jobId":"j2","status":"QUEUED"}`),
	})
	if r := run(t, broken, "authz", "principals", "sync"); r.code() != clierr.CodeTransient || len(r.mutating()) != 0 {
		t.Fatalf("status 500: code %d, writes %v", r.code(), r.mutating())
	}

	_, plan := planToken(t, newFake(t, map[string][]reply{"GET /users/sync": ok(fixture(t, "authz.users-sync"))}), "authz", "principals", "sync")
	notes := fmt.Sprint(plan["notes"])

	if !strings.Contains(notes, "environment-wide") || !strings.Contains(notes, "upserted 9 entities") {
		t.Fatalf("notes = %s", notes)
	}

	never := newFake(t, map[string][]reply{
		"GET /users/sync":  {{status: 404, body: `{"message":"no sync"}`}},
		"POST /users/sync": ok(`{"jobId":"j2","status":"QUEUED"}`),
	})

	_, plan = planToken(t, never, "authz", "principals", "sync")
	if notes = fmt.Sprint(plan["notes"]); strings.Contains(notes, "upserted") || !strings.Contains(notes, "environment-wide") {
		t.Fatalf("never synced, notes = %s", notes)
	}

	r := run(t, never, "authz", "principals", "sync")
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /users/sync" {
		t.Fatalf("never synced: %v %v", r.err, r.mutating())
	}

	// The status read after the POST still answers 404: the job is reported started.
	if out := decodeOut(t, r); out["status"] != "started" || out["id"] != "j2" {
		t.Fatalf("never synced, out = %v", out)
	}
}
