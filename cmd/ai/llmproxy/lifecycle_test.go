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

package llmproxy_test

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

// envelope is an export envelope as the server writes it (SB-LLM-5): server
// ids, timestamps, derived names and the export stamp included.
const envelope = `{"api":{"id":"` + id + `","name":"copy","description":"d1","createdAt":"2026-01-01T00:00:00Z",` +
	`"updatedAt":"2026-01-01T00:00:00Z","listeners":[{"type":"HTTP","paths":[{"path":"/copy/"}]}],` +
	`"endpointGroups":[{"name":"llm-proxy.copy","type":"llm-proxy"}],"flows":[{"id":"f1","name":"Prompt","enabled":true}]},` +
	`"plans":[{"id":"p1","apiId":"` + id + `","name":"default","createdAt":"x","updatedAt":"x","publishedAt":"x","security":{"type":"API_KEY"}}],` +
	`"gamma":{"entityId":"llm-proxy.copy","providers":[]},"export":{"date":"2026-01-01T00:00:00Z","source":"gamma"}}`

// requested is the envelope as a user edits it for a copy: no ids, new name.
const requested = `{"api":{"name":"copy","description":"d1","listeners":[{"type":"HTTP","paths":[{"path":"/copy/"}]}],` +
	`"endpointGroups":[{"name":"llm-proxy.source","type":"llm-proxy"}],"flows":[{"name":"Prompt","enabled":true}]},` +
	`"plans":[{"name":"default","security":{"type":"API_KEY"}}],"gamma":{"entityId":"llm-proxy.source","providers":[]},` +
	`"export":{"date":"2025-01-01T00:00:00Z","source":"gamma"}}`

func lifecycleFake() *kittest.Fake {
	return kittest.New().
		On("POST", lp+"/_verify/paths", 200, `{"ok":true}`).
		On("POST", lp+"/_verify/entity-id", 200, `{"available":true,"entityId":"llm-proxy.copy"}`).
		On("POST", lp+"/_import/definition", 201, `{"id":"`+id+`"}`).
		On("PUT", pxy+"/_import/definition", 200, `{"id":"`+id+`"}`).
		On("POST", pxy+"/_duplicate", 201, `{"id":"`+id+`"}`).
		On("GET", pxy+"/plans", 200, `[{"name":"default","security":{"type":"API_KEY"},"status":"PUBLISHED"}]`).
		On("GET", pxy, 200, `{"id":"`+id+`","name":"copy","contextPath":"/copy/"}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"NEED_REDEPLOY"}`)
}

func TestImportChecksThePathsAndNameFirst(t *testing.T) {
	fk := lifecycleFake()
	env := writeBody(t, requested)

	tier, methods, _ := kittest.Run(t, fk, "llm-proxy", "import", "-f", env, "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "write" || strings.Join(methods, ",") != "POST,POST,POST" {
		t.Fatalf("plan = %s %v", tier, methods)
	}

	kittest.AssertNoCalls(t, fk)

	r := kittest.Run(t, fk, "llm-proxy", "import", "-f", env).WantCode(t, 0).JSON(t)
	if r["status"] != "imported" || r["name"] != "copy" {
		t.Fatalf("import = %v", r)
	}

	kittest.AssertCalls(t, fk, "POST "+lp+"/_verify/paths", "POST "+lp+"/_verify/entity-id", "POST "+lp+"/_import/definition",
		"GET "+pxy, "GET "+dep+"/general")

	if p := kittest.Obj(kittest.LastBody(t, fk, "POST", lp+"/_verify/paths")); kittest.Must(p["paths"]) != `[{"path":"/copy/"}]` {
		t.Fatalf("verify body = %v", p)
	}

	// The second run: the path is taken → exit 6 before the import.
	fk.Reset()
	fk.On("POST", lp+"/_verify/paths", 200, `{"ok":false,"reason":"Path [/copy/] already exists"}`)
	kittest.Run(t, fk, "llm-proxy", "import", "-f", env).WantCode(t, 6)
	kittest.AssertCalls(t, fk, "POST "+lp+"/_verify/paths")

	// The name's entity id is taken → exit 6 before the import.
	fk.Reset()
	fk.On("POST", lp+"/_verify/paths", 200, `{"ok":true}`).
		On("POST", lp+"/_verify/entity-id", 200, `{"available":false,"entityId":"llm-proxy.copy"}`)
	kittest.Run(t, fk, "llm-proxy", "import", "-f", env).WantCode(t, 6)
	kittest.AssertCalls(t, fk, "POST "+lp+"/_verify/paths", "POST "+lp+"/_verify/entity-id")

	// No listener path: only the name is verified.
	fk = lifecycleFake()
	kittest.Run(t, fk, "llm-proxy", "import", "-f", writeBody(t, `{"api":{"name":"copy"},"plans":[]}`)).WantCode(t, 0)
	kittest.AssertCalls(t, fk, "POST "+lp+"/_verify/entity-id", "POST "+lp+"/_import/definition", "GET "+pxy, "GET "+dep+"/general")

	// Usage errors: no api.name, not an object.
	kittest.Run(t, fk, "llm-proxy", "import", "-f", writeBody(t, `{"plans":[]}`)).WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "import", "-f", writeBody(t, `[1]`)).WantCode(t, 2)
}

func TestImportReadBackMismatchIsExit6(t *testing.T) {
	fk := lifecycleFake().On("GET", pxy, 200, `{"id":"`+id+`","name":"other"}`)
	kittest.Run(t, fk, "llm-proxy", "import", "-f", writeBody(t, requested)).WantCode(t, 6)
}

// T7: an envelope with a KEY_LESS plan imports only with a token; a closed
// KEY_LESS plan, or one of another type, stays a write.
func TestImportKeylessPlanIsDangerous(t *testing.T) {
	fk := lifecycleFake()
	keyless := strings.Replace(requested, `"type":"API_KEY"`, `"type":"KEY_LESS"`, 1)
	env := writeBody(t, keyless)

	kittest.Run(t, fk, "llm-proxy", "import", "-f", env).Refused(t)
	kittest.AssertNoCalls(t, fk)

	dry, done := kittest.Confirmed(t, fk, "llm-proxy", "import", "-f", env)
	if tier, _, notes := dry.Plan(t); tier != "dangerous" || !strings.Contains(strings.Join(notes, " "), "KEY_LESS") {
		t.Fatalf("plan = %s %v", tier, notes)
	}

	if done.WantCode(t, 0).JSON(t)["status"] != "imported" {
		t.Fatal("confirmed keyless import")
	}

	closed := strings.Replace(keyless, `"type":"KEY_LESS"}`, `"type":"key-less"},"status":"CLOSED"`, 1)
	if tier, _, _ := kittest.Run(t, fk, "llm-proxy", "import", "-f", writeBody(t, closed), "--dry-run").WantCode(t, 0).Plan(t); tier != "write" {
		t.Fatalf("a closed keyless plan: tier %s", tier)
	}
}

// reimport: dangerous (T9); an envelope equal to the stored export (server
// keys aside) is a no-op without a token; the read-back must hold it.
func TestReimportIdempotentAndReadBack(t *testing.T) {
	var puts, reads atomic.Int32

	// Every export carries a new export.date, as the server's does: the
	// token must still hold between the dry-run and the confirmed run.
	fk := lifecycleFake().Handle("GET", pxy+"/_export", func(kittest.Call) (int, string) {
		stamped := strings.Replace(envelope, `"date":"2026-01-01T00:00:00Z"`, fmt.Sprintf(`"date":"2026-01-01T00:00:%02dZ"`, reads.Add(1)), 1)
		if puts.Load() == 0 {
			return 200, strings.Replace(stamped, `"description":"d1"`, `"description":"old"`, 1)
		}

		return 200, stamped
	}).Handle("PUT", pxy+"/_import/definition", func(kittest.Call) (int, string) {
		puts.Add(1)

		return 200, `{"id":"` + id + `"}`
	})
	env := writeBody(t, requested)

	kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env).Refused(t)
	kittest.AssertNoMutations(t, fk)

	dry, done := kittest.Confirmed(t, fk, "llm-proxy", "reimport", id, "-f", env)
	if tier, methods, notes := dry.Plan(t); tier != "dangerous" || strings.Join(methods, ",") != "PUT" ||
		!strings.Contains(strings.Join(notes, " "), "whole definition") {
		t.Fatalf("plan = %s %v %v", tier, methods, notes)
	}

	if r := done.WantCode(t, 0).JSON(t); r["status"] != "reimported" {
		t.Fatalf("reimport = %v", r)
	}

	// Second run: the stored export now holds the envelope → no call, no token.
	fk.Reset()

	if r := kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env).WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
		t.Fatalf("second reimport = %v", r)
	}

	kittest.AssertNoMutations(t, fk)

	// --dry-run of a no-op is an empty plan.
	if _, methods, notes := kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env, "--dry-run").WantCode(t, 0).Plan(t); len(methods) != 0 ||
		!strings.Contains(strings.Join(notes, " "), "nothing to change") {
		t.Fatalf("no-op plan = %v %v", methods, notes)
	}

	// A removed plan is a change.
	noPlan := writeBody(t, strings.Replace(requested, `"plans":[{"name":"default","security":{"type":"API_KEY"}}]`, `"plans":[]`, 1))
	kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", noPlan).Refused(t)
}

// credentialEnvelope puts one inline provider credential into the gamma part
// of an envelope (from: the entityId the envelope carries).
func credentialEnvelope(env, entityID, secret string) string {
	return strings.Replace(env, `"gamma":{"entityId":"`+entityID+`","providers":[]}`,
		`"gamma":{"entityId":"`+entityID+`","providers":[{"kind":"inline","authentication":{"type":"API_KEY","apiKey":"`+secret+`"}}]}`, 1)
}

// SEC-WP4C1-03 (a): the stored export masks a credential, so an envelope
// that carries a real one can never compare equal: it is refused without a
// token (not "unchanged"), writes once when confirmed, never prints the
// secret, and a second run writes again (the rotation is never skipped).
func TestReimportCredentialOverAMaskAlwaysWrites(t *testing.T) {
	const secret = "synthetic-wp4-reimport-credential-0001"

	var puts atomic.Int32

	fk := lifecycleFake().
		On("GET", pxy+"/_export", 200, credentialEnvelope(envelope, "llm-proxy.copy", "********")).
		Handle("PUT", pxy+"/_import/definition", func(kittest.Call) (int, string) {
			puts.Add(1)

			return 200, `{"id":"` + id + `"}`
		})
	env := writeBody(t, credentialEnvelope(requested, "llm-proxy.source", secret))

	first := kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env)
	first.Refused(t)
	kittest.AssertNoMutations(t, fk)

	for round := int32(1); round <= 2; round++ {
		dry, done := kittest.Confirmed(t, fk, "llm-proxy", "reimport", id, "-f", env)
		if r := done.WantCode(t, 0).JSON(t); r["status"] != "reimported" {
			t.Fatalf("round %d: reimport = %v", round, r)
		}

		if puts.Load() != round {
			t.Fatalf("round %d: %d PUT(s), want %d", round, puts.Load(), round)
		}

		for _, r := range []kittest.Result{first, dry, done} {
			if strings.Contains(r.Stdout+r.Stderr+r.Rendered(), secret) {
				t.Fatal("the credential reached the output")
			}
		}
	}
}

// SEC-WP4C1-03 (b): the confirm token binds the stored export: a plan
// changed by another writer between the dry run and the confirm stops the
// confirmed run with exit 6 and no call.
func TestReimportTokenBindsTheStoredExport(t *testing.T) {
	var changed, written atomic.Bool

	old := strings.Replace(envelope, `"description":"d1"`, `"description":"old"`, 1)
	fk := lifecycleFake().Handle("GET", pxy+"/_export", func(kittest.Call) (int, string) {
		switch {
		case written.Load():
			return 200, envelope
		case changed.Load():
			return 200, strings.Replace(old, `"type":"API_KEY"`, `"type":"JWT"`, 1)
		}

		return 200, old
	}).Handle("PUT", pxy+"/_import/definition", func(kittest.Call) (int, string) {
		written.Store(true)

		return 200, `{"id":"` + id + `"}`
	})
	env := writeBody(t, requested)

	tok := kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env, "--dry-run").WantCode(t, 0).Token(t)
	changed.Store(true)

	kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env, "--confirm", tok).WantCode(t, 6)
	kittest.AssertNoMutations(t, fk)

	// Control: the same token is good while the stored export is unchanged.
	changed.Store(false)
	kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", env, "--confirm", tok).WantCode(t, 0)

	if !written.Load() {
		t.Fatal("the control run sent no PUT")
	}
}

func TestReimportReadBackMismatchIsExit6(t *testing.T) {
	// The export never changes: the write did not take.
	fk := lifecycleFake().On("GET", pxy+"/_export", 200, strings.Replace(envelope, `"description":"d1"`, `"description":"old"`, 1))
	_, done := kittest.Confirmed(t, fk, "llm-proxy", "reimport", id, "-f", writeBody(t, requested))

	done.WantCode(t, 6)

	if !strings.Contains(done.Err.Error(), "differs in api") {
		t.Fatalf("mismatch error = %v", done.Err)
	}
}

func TestReimportRefusals(t *testing.T) {
	fk := lifecycleFake().On("GET", pxy+"/_export", 404, `{"message":"not found"}`)

	kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", writeBody(t, requested)).WantCode(t, 5)
	kittest.AssertNoMutations(t, fk)

	kittest.Run(t, fk, "llm-proxy", "reimport", id, "-f", writeBody(t, `{"api":{}}`)).WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "reimport", id).WantCode(t, 2)
}

func TestDuplicate(t *testing.T) {
	fk := lifecycleFake()

	tier, methods, _ := kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy", "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "write" || strings.Join(methods, ",") != "POST,POST" {
		t.Fatalf("plan = %s %v", tier, methods)
	}

	r := kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy", "--exclude", "members,groups").WantCode(t, 0).JSON(t)
	if r["status"] != "duplicated" || r["sourceId"] != id {
		t.Fatalf("duplicate = %v", r)
	}

	body := kittest.Obj(kittest.LastBody(t, fk, "POST", pxy+"/_duplicate"))
	if body["contextPath"] != "/copy" || len(kittest.List(body["filteredFields"])) != 2 {
		t.Fatalf("duplicate body = %v", body)
	}

	// Second run: the path is taken → exit 6, no duplicate.
	fk.Reset()
	fk.On("POST", lp+"/_verify/paths", 200, `{"ok":false}`)
	kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy").WantCode(t, 6)

	for _, m := range fk.Mutations() {
		if strings.HasSuffix(m.Path, "/_duplicate") {
			t.Fatal("duplicated although the path is taken")
		}
	}

	kittest.Run(t, fk, "llm-proxy", "duplicate", id).WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/c", "--exclude", "secrets").WantCode(t, 2)
}

func TestDuplicateReadBackMismatchIsExit6(t *testing.T) {
	fk := lifecycleFake().On("GET", pxy, 200, `{"id":"`+id+`","name":"copy","contextPath":"/elsewhere/"}`)
	kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy").WantCode(t, 6)
}

// T7: copying a KEY_LESS plan is dangerous; excluding the plans is not.
func TestDuplicateKeylessPlanIsDangerous(t *testing.T) {
	fk := lifecycleFake().On("GET", pxy+"/plans", 200, kittest.Fixture(t, "aim.llm-proxy.plans"))

	kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy").Refused(t)
	kittest.AssertNoMutations(t, fk)

	dry, done := kittest.Confirmed(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy")
	if tier, _, notes := dry.Plan(t); tier != "dangerous" || !strings.Contains(strings.Join(notes, " "), "KEY_LESS") {
		t.Fatalf("plan = %s %v", tier, notes)
	}

	done.WantCode(t, 0)

	fk.Reset()

	if tier, _, _ := kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy", "--exclude", "PLANS", "--dry-run").WantCode(t, 0).Plan(t); tier != "write" {
		t.Fatalf("plans excluded: tier %s", tier)
	}

	for _, c := range fk.Calls() {
		if strings.HasSuffix(c.Path, "/plans") {
			t.Fatal("read the plans although they are excluded")
		}
	}

	// A failing plans read stops before any write.
	fk = lifecycleFake().On("GET", pxy+"/plans", 500, `{"message":"boom"}`)
	if r := kittest.Run(t, fk, "llm-proxy", "duplicate", id, "--context-path", "/copy"); r.Code == 0 {
		t.Fatal("a failing plans read passed")
	}

	kittest.AssertNoMutations(t, fk)
}
