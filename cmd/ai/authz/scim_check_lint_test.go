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
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

const scimToken = "scim-token-value-ABCDEF0123456789"

const scimConn = `{"id":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","name":"corp","slug":"corp","source":"scim.corp","baseUrl":"https://directory.example.com/scim",` +
	`"authType":"BEARER","enabled":false,"scope":"BOTH","syncLimit":1000,"identifierAttributePath":"externalId","paginationMode":"AUTO","deactivateAbsent":true}`

func TestScimReads(t *testing.T) {
	run1 := `{"id":"77777777-7777-4777-8777-777777777777","connectionId":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","kind":"SYNC","status":"SUCCESS","processed":3}`
	fk := newFake(t, map[string][]reply{
		"GET /scim/connections": ok(`[` + scimConn + `]`),
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc":               ok(scimConn),
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_capabilities": ok(`{"outcome":"FAILED","discovered":false}`),
		"GET /scim/connections/_limits":                                            ok(`{"maxSyncLimit":1000}`),
		"GET /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc":                     ok(run1),
		"GET /scim/syncs/runs":                                                     ok(listOf(run1)),
		"GET /scim/syncs/runs/_latest":                                             ok(`[` + run1 + `]`),
		"GET /scim/syncs/runs/77777777-7777-4777-8777-777777777777":                ok(run1),
	})

	for _, c := range []struct {
		args []string
		call string
	}{
		{[]string{"scim", "connection", "list"}, "GET /scim/connections"},
		{[]string{"scim", "connection", "get", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"}, "GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc"},
		{[]string{"scim", "connection", "capabilities", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"}, "GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_capabilities"},
		{[]string{"scim", "connection", "limits"}, "GET /scim/connections/_limits"},
		{[]string{"scim", "sync", "status", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"}, "GET /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc"},
		{[]string{"scim", "run", "list", "--connection", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--status", "failed"}, "GET /scim/syncs/runs?connectionId=cccccccc-cccc-4ccc-8ccc-cccccccccccc&page=1&perPage=10&status=FAILED"},
		{[]string{"scim", "run", "list", "--latest"}, "GET /scim/syncs/runs/_latest"},
		{[]string{"scim", "run", "get", "77777777-7777-4777-8777-777777777777"}, "GET /scim/syncs/runs/77777777-7777-4777-8777-777777777777"},
	} {
		if r := run(t, fk, append([]string{"authz"}, c.args...)...); r.err != nil || strings.Join(r.calls(), ",") != c.call {
			t.Fatalf("%v: %v %v", c.args, r.err, r.calls())
		}
	}
}

// The token enters only through stdin, is registered before any call, and
// never reaches stdout or stderr, even when the server echoes it.
func TestScimConnectionCreateToken(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /scim/connections":  ok(`[]`),
		"POST /scim/connections": ok(`{"id":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","echo":"` + scimToken + `"}`),
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(strings.Replace(scimConn, `"enabled":false`, `"enabled":false,"note":"`+scimToken+`"`, 1)),
	})
	args := []string{"authz", "scim", "connection", "create", "--name", "corp", "--slug", "corp", "--base-url", "https://directory.example.com/scim", "--token-stdin", "--enabled=false"}

	r := runWith(t, fk, runOpts{stdin: scimToken + "\n"}, args...)
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /scim/connections" {
		t.Fatalf("%v %v %s", r.err, r.mutating(), r.errOut)
	}

	if !strings.Contains(fk.bodies[0], `"token":"`+scimToken+`"`) {
		t.Fatal("the token must be sent")
	}

	if strings.Contains(r.out+r.errOut, scimToken) {
		t.Fatalf("the token leaked:\n%s%s", r.out, r.errOut)
	}

	// The dry-run plan never carries the token either.
	r = runWith(t, fk, runOpts{stdin: scimToken}, append(args, "--dry-run")...)
	if r.err != nil || strings.Contains(r.out+r.errOut, scimToken) || len(r.mutating()) != 0 {
		t.Fatalf("dry run: %v %v", r.err, r.mutating())
	}

	// A server error echoing the token is scrubbed in the rendered envelope.
	echo := newFake(t, map[string][]reply{
		"GET /scim/connections":  ok(`[]`),
		"POST /scim/connections": {{status: 400, body: `{"message":"bad token ` + scimToken + `"}`}},
	})
	r = runWith(t, echo, runOpts{stdin: scimToken}, args...)

	var buf bytes.Buffer

	_ = clierr.Render(&buf, clierr.Classify(r.err), "json")

	if r.err == nil || strings.Contains(buf.String(), scimToken) {
		t.Fatalf("envelope leaks the token: %s", buf.String())
	}

	if r = run(t, fk, "authz", "scim", "connection", "create", "--name", "corp", "--slug", "corp", "--base-url", "https://x.example.com"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("no token: %v", r.code())
	}

	if r = runWith(t, newFake(t, map[string][]reply{"GET /scim/connections": ok(`[` + scimConn + `]`)}), runOpts{stdin: scimToken}, args...); r.code() != clierr.CodeConflict {
		t.Fatalf("duplicate: %v", r.code())
	}
}

func TestScimConnectionUpdateAndDelete(t *testing.T) {
	updated := strings.Replace(scimConn, `"syncLimit":1000`, `"syncLimit":5`, 1)
	fk := newFake(t, map[string][]reply{
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": {{body: scimConn}, {body: updated}},
		"PUT /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(updated),
	})
	file := writeFile(t, "u.json", `{"syncLimit":5}`)

	r := run(t, fk, "authz", "scim", "connection", "update", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "-f", file)
	if r.err != nil || strings.Join(r.mutating(), ",") != "PUT /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc" {
		t.Fatalf("%v %v", r.err, r.mutating())
	}

	if strings.Contains(fk.bodies[0], `"token"`) || strings.Contains(fk.bodies[0], `"source"`) {
		t.Fatalf("PUT body = %s", fk.bodies[0])
	}

	same := newFake(t, map[string][]reply{"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(updated)})
	if r = run(t, same, "authz", "scim", "connection", "update", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "-f", file); r.err != nil || len(r.mutating()) != 0 {
		t.Fatalf("idempotent: %v %v", r.err, r.mutating())
	}

	if r = run(t, same, "authz", "scim", "connection", "update", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "-f", writeFile(t, "s.json", `{"slug":"x"}`)); r.code() != clierr.CodeUsage {
		t.Fatalf("slug change: %v", r.code())
	}

	del := newFake(t, map[string][]reply{
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc":    {{body: scimConn}, {body: scimConn}, {status: 404, body: `{}`}},
		"DELETE /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(``),
	})

	if r = run(t, del, "authz", "scim", "connection", "delete", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("delete without confirm: %v", r.code())
	}

	del.hits = map[string]int{}
	tok, _ := planToken(t, del, "authz", "scim", "connection", "delete", "cccccccc-cccc-4ccc-8ccc-cccccccccccc")

	if r = run(t, del, "authz", "scim", "connection", "delete", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--confirm", tok); r.err != nil || decodeOut(t, r)["status"] != "deleted" {
		t.Fatalf("delete: %v %s", r.err, r.out)
	}
}

func TestScimConnectionTestAndDiscover(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"POST /scim/connections/_test":                                             ok(`{"reachable":false,"authorized":false}`),
		"POST /scim/connections/_discover":                                         ok(`{"outcome":"FAILED"}`),
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc":               ok(scimConn),
		"POST /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_discover":    ok(`{"read":{"outcome":"FAILED"}}`),
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_capabilities": ok(`{"outcome":"FAILED","discovered":false}`),
	})

	r := runWith(t, fk, runOpts{stdin: scimToken}, "authz", "scim", "connection", "test", "--base-url", "https://directory.example.com/scim", "--token-stdin")
	if r.err != nil || decodeOut(t, r)["reachable"] != false || strings.Contains(r.out+r.errOut, scimToken) {
		t.Fatalf("test: %v %s", r.err, r.out)
	}

	if r = run(t, fk, "authz", "scim", "connection", "discover", "--base-url", "https://directory.example.com/scim"); r.err != nil ||
		strings.Join(r.mutating(), ",") != "POST /scim/connections/_discover" {
		t.Fatalf("discover draft: %v %v", r.err, r.mutating())
	}

	if r = run(t, fk, "authz", "scim", "connection", "discover", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"); r.err != nil || strings.Join(r.mutating(), ",") != "POST /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_discover" {
		t.Fatalf("discover stored: %v %v", r.err, r.mutating())
	}

	if r = run(t, fk, "authz", "scim", "connection", "discover"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("discover with nothing: %v", r.code())
	}

	// an outbound call is never read-only.
	if r = runWith(t, fk, runOpts{ro: true}, "authz", "scim", "connection", "test", "--base-url", "https://x.example.com"); r.code() != clierr.CodeUsage {
		t.Fatalf("gctl-ro has no test leaf: %v", r.code())
	}
}

// purgeRunID is the run a purge answers.
const purgeRunID = "88888888-8888-4888-8888-888888888888"

const purgeRun = `{"id":"` + purgeRunID + `","connectionId":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","kind":"PURGE","status":"RUNNING"}`

func TestScimSync(t *testing.T) {
	running := `{"id":"77777777-7777-4777-8777-777777777777","connectionId":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","kind":"SYNC","status":"RUNNING","cancelRequested":false}`
	enabledConn := strings.Replace(scimConn, `"enabled":false`, `"enabled":true`, 1)
	fk := newFake(t, map[string][]reply{
		"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc":   ok(enabledConn),
		"POST /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc":        ok(running),
		"GET /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc":         ok(running),
		"GET /scim/syncs/runs/77777777-7777-4777-8777-777777777777":    ok(running),
		"DELETE /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc":      ok(``),
		"POST /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc/_purge": ok(purgeRun),
		"GET /scim/syncs/runs/" + purgeRunID:                           ok(purgeRun),
		"GET /entities":                                                ok(listOf()),
	})

	r := run(t, fk, "authz", "scim", "sync", "start", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--full")
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc" || !strings.Contains(fk.bodies[0], `"full":true`) {
		t.Fatalf("start: %v %v %v", r.err, r.mutating(), fk.bodies)
	}

	fk.routes["GET /scim/syncs/runs/77777777-7777-4777-8777-777777777777"] = ok(strings.Replace(running, `"cancelRequested":false`, `"cancelRequested":true`, 1))
	if r = run(t, fk, "authz", "scim", "sync", "cancel", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"); r.err != nil || decodeOut(t, r)["cancelRequested"] != true {
		t.Fatalf("cancel: %v %s", r.err, r.out)
	}

	idle := newFake(t, map[string][]reply{"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(enabledConn), "GET /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc": {{status: 404, body: `{}`}}})
	if r = run(t, idle, "authz", "scim", "sync", "cancel", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("cancel with nothing running: %v", r.code())
	}

	fk.routes["GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc"] = ok(scimConn)

	if r = run(t, fk, "authz", "scim", "sync", "purge", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--scope", "users"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("purge without confirm: %v %v", r.code(), r.mutating())
	}

	tok, _ := planToken(t, fk, "authz", "scim", "sync", "purge", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--scope", "users")
	if r = run(t, fk, "authz", "scim", "sync", "purge", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--scope", "users", "--confirm", tok); r.err != nil ||
		!strings.Contains(strings.Join(fk.bodies, ","), `"scope":"USERS"`) {
		t.Fatalf("purge: %v %v", r.err, fk.bodies)
	}

	busy := newFake(t, map[string][]reply{"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(enabledConn), "POST /scim/syncs/cccccccc-cccc-4ccc-8ccc-cccccccccccc": {{status: 409, body: `{"error":"ScimSyncRunning"}`}}})
	if r = run(t, busy, "authz", "scim", "sync", "start", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"); r.code() != clierr.CodeConflict || !strings.Contains(clierr.Classify(r.err).Hint, "sync status") {
		t.Fatalf("409: %v", r.err)
	}

	if r = run(t, fk, "authz", "scim", "sync", "purge", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"); r.code() != clierr.CodeUsage {
		t.Fatalf("purge without scope: %v", r.code())
	}
}

// The server syncs only an enabled connection (409 ScimConnectionDisabled)
// and purges only a disabled one (409 ScimConnectionEnabled), live on authz
// 3.25.3: both leaves exit 6 before the plan, with no write and a hint.
func TestScimSyncNeedsTheRightEnabledState(t *testing.T) {
	enabled := strings.Replace(scimConn, `"enabled":false`, `"enabled":true`, 1)

	for _, c := range []struct {
		conn, hint string
		args       []string
	}{
		{scimConn, "--enabled true", []string{"start", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"}},
		{scimConn, "--enabled true", []string{"start", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--dry-run"}},
		{enabled, "--enabled false", []string{"purge", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--scope", "BOTH"}},
		{enabled, "--enabled false", []string{"purge", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "--scope", "BOTH", "--dry-run"}},
	} {
		fk := newFake(t, map[string][]reply{"GET /scim/connections/cccccccc-cccc-4ccc-8ccc-cccccccccccc": ok(c.conn)})
		r := run(t, fk, append([]string{"authz", "scim", "sync"}, c.args...)...)

		if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 || !strings.Contains(clierr.Classify(r.err).Hint, c.hint) {
			t.Errorf("%v: exit %v, writes %v, hint %q", c.args, r.code(), r.mutating(), clierr.Classify(r.err).Hint)
		}
	}
}

func TestCheck(t *testing.T) {
	fk := newFake(t, map[string][]reply{"POST /evaluate": {
		{body: `{"results":[{"decision":"PERMIT","reasons":[],"errors":[]}]}`},
		{body: `{"results":[{"decision":"FORBID","reasons":[],"errors":[]}]}`},
		{body: `{"results":[{"reasons":[],"errors":["Invalid request reference"]}]}`},
	}})

	r := run(t, fk, "authz", "check", "--principal", `User::"u1"`, "--action", "github.list_issues", "--resource", `MCPTool::"github.list_issues"`,
		"--context-attr", "n=30", "--context-attr", "flag=true", "--context-attr", "s=x", "--include-drafts", "--expect", "PERMIT")
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}

	var sent struct {
		Requests []struct {
			Action  string         `json:"action"`
			Context map[string]any `json:"context"`
		} `json:"requests"`
		IncludeDrafts bool `json:"includeDrafts"`
	}

	_ = json.Unmarshal([]byte(strings.SplitN(fk.bodies[0], " ", 3)[2]), &sent)

	if sent.Requests[0].Action != `Action::"github.list_issues"` || sent.Requests[0].Context["n"] != float64(30) ||
		sent.Requests[0].Context["flag"] != true || sent.Requests[0].Context["s"] != "x" || !sent.IncludeDrafts {
		t.Fatalf("sent = %+v", sent)
	}

	out := decodeOut(t, r)
	if res, _ := out["results"].([]any); len(res) != 1 || obj(res[0])["principal"] != `User::"u1"` {
		t.Fatalf("out = %v", out)
	}

	// DENY means FORBID; a mismatch exits 10.
	if r = run(t, fk, "authz", "check", "--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`, "--expect", "DENY"); r.err != nil {
		t.Fatalf("FORBID matches DENY: %v", r.err)
	}

	if r = run(t, fk, "authz", "check", "--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`); r.code() != clierr.CodeFindings {
		t.Fatalf("an unevaluated request: %v", r.code())
	}

	fk.hits = map[string]int{}
	if r = run(t, fk, "authz", "check", "--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`, "--expect", "FORBID"); r.code() != clierr.CodeFindings {
		t.Fatalf("expect mismatch: %v", r.code())
	}

	for _, bad := range [][]string{
		{"--principal", "u1", "--action", "a", "--resource", `MCPTool::"a"`},
		{"--principal", `User::"u1"`, "--action", "a"},
		{"--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`, "--expect", "MAYBE"},
		{"--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`, "--context-attr", "novalue"},
	} {
		if r = run(t, fk, append([]string{"authz", "check"}, bad...)...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
			t.Fatalf("%v: %v %v", bad, r.code(), r.calls())
		}
	}

	batch := writeFile(t, "b.json", `{"requests":[{"principal":"User::\"a\"","action":"x","resource":"MCPTool::\"x\""},{"principal":"User::\"b\"","action":"Action::\"y\"","resource":"MCPTool::\"y\""}],"includeDrafts":true}`)
	fk = newFake(t, map[string][]reply{"POST /evaluate": ok(`{"results":[{"decision":"PERMIT"},{"decision":"PERMIT"}]}`)})

	if r = run(t, fk, "authz", "check", "-f", batch, "-o", "table"); r.err != nil || strings.Count(r.out, "PERMIT") != 2 {
		t.Fatalf("batch: %v %q", r.err, r.out)
	}

	if r = runWith(t, fk, runOpts{ro: true}, "authz", "check", "-f", batch); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("gctl-ro check: %v %v", r.code(), r.calls())
	}
}

func TestPrincipals(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /users/sync":  ok(fixture(t, "authz.users-sync")),
		"POST /users/sync": ok(`{"jobId":"j2","status":"QUEUED"}`),
	})

	r := run(t, fk, "authz", "principals", "sync-status")
	if r.err != nil || decodeOut(t, r)["status"] != "SUCCESS" {
		t.Fatalf("%v %s", r.err, r.out)
	}

	if r = run(t, fk, "authz", "principals", "sync"); r.err != nil || strings.Join(r.mutating(), ",") != "POST /users/sync" {
		t.Fatalf("sync: %v %v", r.err, r.mutating())
	}

	if out := decodeOut(t, r); out["id"] != "j2" || out["status"] != "started" {
		t.Fatalf("out = %v", out)
	}

	// A sync that starts between the status read and the POST: the server's
	// 409 is exit 6 with the same hint.
	race := newFake(t, map[string][]reply{
		"GET /users/sync":  ok(fixture(t, "authz.users-sync")),
		"POST /users/sync": {{status: 409, body: `{"message":"already running"}`}},
	})
	if r = run(t, race, "authz", "principals", "sync"); r.code() != clierr.CodeConflict || !strings.Contains(clierr.Classify(r.err).Hint, "sync-status") {
		t.Fatalf("409: %v", r.err)
	}

	_, plan := planToken(t, fk, "authz", "principals", "sync")
	if plan["tier"] != "write" {
		t.Fatalf("tier = %v", plan["tier"])
	}
}

func TestLint(t *testing.T) {
	bad := writeFile(t, "bad.gapl", `permit(principal in Group::"engineering", action, resource == MCPTool::"a.b");`)
	good := writeFile(t, "good.gapl", harmless)
	fk := newFake(t, map[string][]reply{})

	r := run(t, fk, "authz", "lint", bad)
	if r.code() != clierr.CodeFindings || len(r.calls()) != 0 {
		t.Fatalf("bad: %v %v", r.code(), r.calls())
	}

	out := decodeOut(t, r)
	f0 := obj(arr(out["findings"])[0])

	if f0["rule"] != "GAPL-001" || f0["line"] != float64(1) || f0["col"] != float64(28) || f0["source"] != bad {
		t.Fatalf("finding = %v", f0)
	}

	if r = run(t, fk, "authz", "lint", good); r.err != nil {
		t.Fatalf("good: %v", r.err)
	}

	if r = runWith(t, fk, runOpts{stdin: harmless}, "authz", "lint", "-", "-o", "table"); r.err != nil || !strings.Contains(r.out, "No findings") {
		t.Fatalf("stdin: %v %q", r.err, r.out)
	}

	if r = run(t, fk, "authz", "lint", bad, "--rules", "GAPL-004"); r.err != nil {
		t.Fatalf("--rules filters: %v", r.err)
	}

	if r = run(t, fk, "authz", "lint"); r.code() != clierr.CodeUsage {
		t.Fatalf("no source: %v", r.code())
	}
}

// --all-deployed names the policy of each finding; GAPL-007 is reported
// only when an AGENT policy is deployed.
func TestLintAllDeployed(t *testing.T) {
	broadGroup := `permit(principal in Group::"e236ef3c-1111-4222-8333-444455556666", action, resource);`
	fk := newFake(t, map[string][]reply{"GET /policies": ok(listOf(policyJSON("11111111-1111-4111-8111-111111111111", "n1", "DEPLOYED", broadGroup), policyJSON("12121212-1212-4121-8121-121212121212", "n2", "DEPLOYED", "permit(principal, action, resource);")))})

	r := run(t, fk, "authz", "lint", "--all-deployed")
	if r.code() != clierr.CodeFindings || !strings.Contains(r.calls()[0], "status=DEPLOYED") {
		t.Fatalf("%v %v", r.code(), r.calls())
	}

	out := decodeOut(t, r)
	findings := arr(out["findings"])

	if len(findings) != 1 || obj(findings[0])["policyId"] != "12121212-1212-4121-8121-121212121212" || obj(findings[0])["rule"] != "GAPL-010" {
		t.Fatalf("findings = %v", findings)
	}

	agent := strings.Replace(policyJSON("p3", "n3", "DEPLOYED", harmless), `"MCP"`, `"AGENT"`, 1)
	fk = newFake(t, map[string][]reply{"GET /policies": ok(listOf(policyJSON("11111111-1111-4111-8111-111111111111", "n1", "DEPLOYED", broadGroup), agent))})

	if r = run(t, fk, "authz", "lint", "--all-deployed"); r.err != nil || !strings.Contains(r.out, "GAPL-007") {
		t.Fatalf("GAPL-007 with an AGENT policy: %v %s", r.err, r.out)
	}

	fk = newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n1", "DRAFT", "permit(principal, action, resource);"))})
	if r = run(t, fk, "authz", "lint", "--policy", "11111111-1111-4111-8111-111111111111"); r.code() != clierr.CodeFindings {
		t.Fatalf("--policy: %v", r.code())
	}
}

// An API-key or keyless caller has no subject: the gateway sends the
// principal with an empty id, so check takes User::"" for the principal
// (and sends it as given); an empty resource id is still refused.
func TestCheckTakesAnEmptyPrincipalID(t *testing.T) {
	fk := newFake(t, map[string][]reply{"POST /evaluate": {{body: `{"results":[{"decision":"FORBID","reasons":[],"errors":[]}]}`}}})

	r := run(t, fk, "authz", "check", "--principal", `User::""`, "--action", "a", "--resource", `MCPTool::"a"`, "--expect", "FORBID")
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}

	if !strings.Contains(fk.bodies[0], `"principal":"User::\"\""`) {
		t.Fatalf("sent %s", fk.bodies[0])
	}

	for _, bad := range [][]string{
		{"--principal", `User::""`, "--action", "a", "--resource", `MCPTool::""`},
		{"--principal", `::""`, "--action", "a", "--resource", `MCPTool::"a"`},
	} {
		if r = run(t, fk, append([]string{"authz", "check"}, bad...)...); r.code() != clierr.CodeUsage {
			t.Fatalf("%v: %v", bad, r.code())
		}
	}
}
