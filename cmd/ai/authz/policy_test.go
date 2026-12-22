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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

const harmless = `forbid(principal == User::"nobody", action, resource == MCPTool::"none.tool");`

// Route + page base: CLI page 1 is server page 1; page 0 is a usage error
// with zero calls.
func TestPolicyListRouteAndPageBase(t *testing.T) {
	fk := newFake(t, map[string][]reply{"GET /policies": ok(fixture(t, "authz.policies.page1"))})

	r := run(t, fk, "authz", "policy", "list", "--status", "deployed")
	if r.err != nil {
		t.Fatal(r.err)
	}

	if got := strings.Join(r.calls(), ","); got != "GET /policies?page=1&perPage=10&status=DEPLOYED" {
		t.Fatalf("calls = %s", got)
	}

	env := decodeOut(t, r)
	if pg, _ := env["pagination"].(map[string]any); pg["totalCount"] != float64(16) {
		t.Fatalf("pagination = %v", env["pagination"])
	}

	r = run(t, fk, "authz", "policy", "list", "--page", "0")
	if r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("--page 0: code %v calls %v", r.code(), r.calls())
	}
}

// the server ignores a policy-type filter (recorded fixture: every
// type comes back). --type therefore filters on the client and is never
// sent; totals are the filtered count.
func TestPolicyListTypeFiltersOnTheClient(t *testing.T) {
	mixed := listOf(policyJSON("a", "a", "DEPLOYED", "x"), strings.Replace(policyJSON("b", "b", "DEPLOYED", "x"), `"MCP"`, `"AGENT"`, 1),
		policyJSON("c", "c", "DRAFT", "x"))
	fk := newFake(t, map[string][]reply{"GET /policies": ok(mixed)})

	r := run(t, fk, "authz", "policy", "list", "--type", "agent")
	if r.err != nil {
		t.Fatal(r.err)
	}

	for _, c := range r.calls() {
		if strings.Contains(c, "policyType") || strings.Contains(c, "type=") {
			t.Fatalf("the type filter reached the server: %s", c)
		}
	}

	env := decodeOut(t, r)
	data, _ := env["data"].([]any)
	pg, _ := env["pagination"].(map[string]any)

	if len(data) != 1 {
		t.Fatalf("env = %v", env)
	}

	if first, _ := data[0].(map[string]any); first["id"] != "b" || pg["totalCount"] != float64(1) {
		t.Fatalf("env = %v", env)
	}

	// The recorded fixture where the server ignored policyType=API holds MCP
	// policies only: the client filter leaves none.
	fk = newFake(t, map[string][]reply{"GET /policies": ok(fixture(t, "authz.policies.policyType-filter-ignored"))})
	r = run(t, fk, "authz", "policy", "list", "--type", "API", "--all")

	if data := arr(decodeOut(t, r)["data"]); len(data) != 0 {
		t.Fatalf("API policies from an MCP-only fixture: %d", len(data))
	}

	if r := run(t, fk, "authz", "policy", "list", "--type", "BOGUS"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("invalid --type: %v %v", r.code(), r.calls())
	}
}

func TestPolicyGetOutputsAndErrors(t *testing.T) {
	text := "permit(\n\tprincipal == User::\"u\",\x1b[2J action, resource);"
	fk := newFake(t, map[string][]reply{
		"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "pol", "DRAFT", text)),
		"GET /policies/99999999-9999-4999-8999-999999999999": {{status: 404, body: `{"error":"PolicyNotFound","message":"m"}`}},
	})

	j := run(t, fk, "authz", "policy", "get", "11111111-1111-4111-8111-111111111111", "-o", "json")
	y := run(t, fk, "authz", "policy", "get", "11111111-1111-4111-8111-111111111111", "-o", "yaml")

	if !strings.Contains(y.out, "name: pol") || decodeOut(t, j)["name"] != "pol" {
		t.Fatalf("json/yaml:\n%s\n%s", j.out, y.out)
	}

	if id := run(t, fk, "authz", "policy", "get", "11111111-1111-4111-8111-111111111111", "-o", "id"); id.out != "11111111-1111-4111-8111-111111111111\n" {
		t.Fatalf("-o id = %q", id.out)
	}

	txt := run(t, fk, "authz", "policy", "get", "11111111-1111-4111-8111-111111111111", "--text")
	if txt.out != "permit(\n\tprincipal == User::\"u\", action, resource);\n" {
		t.Fatalf("--text = %q (escape sequences must be removed, lines kept)", txt.out)
	}

	if r := run(t, fk, "authz", "policy", "get", "99999999-9999-4999-8999-999999999999"); r.code() != clierr.CodeNotFound {
		t.Fatalf("missing: %v", r.code())
	}

	if r := run(t, fk, "authz", "policy", "get", "a/b"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("slash id: %v %v", r.code(), r.calls())
	}
}

func TestPolicyValidate(t *testing.T) {
	file := writeFile(t, "p.gapl", harmless)
	fk := newFake(t, map[string][]reply{"POST /policies/validate": {
		{body: `{"valid":true,"violations":[]}`},
		{body: `{"valid":false,"violations":[{"kind":"POLICY","message":"m"}]}`},
		{status: 400, body: `{"error":"InvalidArgument","message":"line 1:25 missing ','"}`},
		{body: `{"valid":true,"violations":[]}`},
	}})

	if r := run(t, fk, "authz", "policy", "validate", "--text-file", file, "--target", "t1"); r.err != nil || decodeOut(t, r)["valid"] != true {
		t.Fatalf("valid: %v %s", r.err, r.out)
	}

	if !strings.Contains(fk.bodies[0], `"targets":["t1"]`) || !strings.Contains(fk.bodies[0], "policyText") {
		t.Fatalf("body = %s", fk.bodies[0])
	}

	if r := run(t, fk, "authz", "policy", "validate", "--text-file", file); r.code() != clierr.CodeFindings {
		t.Fatalf("not valid: %v", r.code())
	}

	r := run(t, fk, "authz", "policy", "validate", "--text-file", file)
	if r.code() != clierr.CodeFindings || decodeOut(t, r)["valid"] != false {
		t.Fatalf("syntax error: %v %s", r.code(), r.out)
	}

	// the read-only POST allow-list admits policies/validate, so
	// gctl-ro sends it (and only it) through the guard.
	r = runWith(t, fk, runOpts{ro: true}, "authz", "policy", "validate", "--text-file", file)
	if r.err != nil || decodeOut(t, r)["valid"] != true || strings.Join(r.calls(), ",") != "POST /policies/validate" {
		t.Fatalf("gctl-ro: %v %v", r.err, r.calls())
	}
}

func createFake(t *testing.T, existing string) *fakeAuthz {
	return newFake(t, map[string][]reply{
		"GET /policies":  ok(listOf(existing)),
		"POST /policies": ok(`{"id":"22222222-2222-4222-8222-222222222222"}`),
		"POST /policies/22222222-2222-4222-8222-222222222222/deploy": ok(`{"id":"22222222-2222-4222-8222-222222222222","status":"DEPLOYED"}`),
		"GET /policies/22222222-2222-4222-8222-222222222222":         {{body: policyJSON("22222222-2222-4222-8222-222222222222", "dr", "DRAFT", harmless)}},
	})
}

// create is W; it lints, checks the name, never sends kind, and reads back.
func TestPolicyCreateWrite(t *testing.T) {
	file := writeFile(t, "p.gapl", harmless)
	body := writeFile(t, "p.json", `{"name":"dr","policyText":"x","kind":"RESOURCE","policyType":"MCP"}`)
	fk := createFake(t, policyJSON("old", "other", "DRAFT", "x"))

	r := run(t, fk, "authz", "policy", "create", "-f", body, "--text-file", file, "--target", "t1")
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}

	if got := strings.Join(r.mutating(), ","); got != "POST /policies" {
		t.Fatalf("mutating = %s", got)
	}

	for _, b := range fk.bodies {
		if strings.Contains(b, `"kind"`) {
			t.Fatalf("kind was sent: %s", b)
		}
	}

	out := decodeOut(t, r)
	if out["id"] != "22222222-2222-4222-8222-222222222222" || out["status"] != "created" || out["policyStatus"] != "DRAFT" {
		t.Fatalf("action = %v", out)
	}

	if !strings.Contains(r.errOut, "kind is not sent") {
		t.Fatalf("the dropped kind must be reported: %s", r.errOut)
	}
}

// A policy with the same name exits 6 with zero mutating calls.
func TestPolicyCreateRefusesADuplicateName(t *testing.T) {
	fk := createFake(t, policyJSON("old", "dr", "DRAFT", "x"))

	r := run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", writeFile(t, "p.gapl", harmless))
	if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("duplicate: %v %v", r.code(), r.mutating())
	}
}

// --deploy and --allow-broad-permit escalate to D; GAPL-010 without the
// flag is exit 10 with zero calls, even with --no-lint.
func TestPolicyCreateEscalation(t *testing.T) {
	file := writeFile(t, "p.gapl", harmless)
	broad := writeFile(t, "b.gapl", "permit(principal, action, resource);")
	unless := writeFile(t, "u.gapl", `permit(principal == User::"u", action, resource) unless { true };`)

	fk := createFake(t, policyJSON("old", "other", "DRAFT", "x"))

	r := run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--deploy")
	if r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("--deploy without confirm: %v %v", r.code(), r.mutating())
	}

	for _, extra := range [][]string{{}, {"--no-lint"}} {
		r = run(t, fk, append([]string{"authz", "policy", "create", "--name", "dr", "--text-file", broad}, extra...)...)
		if r.code() != clierr.CodeFindings || len(r.calls()) != 0 {
			t.Fatalf("GAPL-010 %v: %v %v", extra, r.code(), r.calls())
		}
	}

	r = run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", unless)
	if r.code() != clierr.CodeFindings || len(r.calls()) != 0 {
		t.Fatalf("GAPL-004: %v %v", r.code(), r.calls())
	}

	if r = run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", unless, "--no-lint"); r.err != nil {
		t.Fatalf("--no-lint skips GAPL-004: %v", r.err)
	}

	tok, plan := planToken(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", broad, "--allow-broad-permit")
	if plan["tier"] != "dangerous" {
		t.Fatalf("broad permit plan tier = %v", plan["tier"])
	}

	if r = run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", broad, "--allow-broad-permit"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("broad permit without confirm: %v %v", r.code(), r.mutating())
	}

	if r = run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", broad, "--allow-broad-permit", "--confirm", tok); r.err != nil {
		t.Fatalf("confirmed: %v", r.err)
	}
}

func TestPolicyCreateDeployConfirmedReadsBack(t *testing.T) {
	file := writeFile(t, "p.gapl", harmless)
	fk := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
	fk.routes["GET /policies/22222222-2222-4222-8222-222222222222"] = ok(policyJSON("22222222-2222-4222-8222-222222222222", "dr", "DEPLOYED", harmless))

	tok, plan := planToken(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--deploy")
	if items, _ := plan["items"].([]any); len(items) != 2 {
		t.Fatalf("plan items = %v", plan["items"])
	}

	r := run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--deploy", "--confirm", tok)
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /policies,POST /policies/22222222-2222-4222-8222-222222222222/deploy" {
		t.Fatalf("%v %v", r.err, r.mutating())
	}

	if decodeOut(t, r)["status"] != "deployed" {
		t.Fatalf("out = %s", r.out)
	}

	// A changed body needs a new token.
	other := writeFile(t, "o.gapl", `forbid(principal == User::"other", action, resource);`)
	if r = run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", other, "--deploy", "--confirm", tok); r.code() != clierr.CodeConflict {
		t.Fatalf("token reuse on another body: %v", r.code())
	}
}

// Read-back: a policy that is not DRAFT after create is exit 6.
func TestPolicyCreateReadBackMismatch(t *testing.T) {
	fk := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
	fk.routes["GET /policies/22222222-2222-4222-8222-222222222222"] = ok(policyJSON("22222222-2222-4222-8222-222222222222", "dr", "DISABLED", harmless))

	if r := run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", writeFile(t, "p.gapl", harmless)); r.code() != clierr.CodeConflict {
		t.Fatalf("read-back mismatch: %v", r.code())
	}
}

// update is GET → merge → PUT; a DEPLOYED policy escalates to D; no change
// sends nothing.
func TestPolicyUpdate(t *testing.T) {
	newText := `forbid(principal == User::"b", action, resource);`
	file := writeFile(t, "p.gapl", newText)

	fk := newFake(t, map[string][]reply{
		"GET /policies/11111111-1111-4111-8111-111111111111": {{body: policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", harmless)}, {body: policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", harmless)}, {body: policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", newText)}},
		"PUT /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", newText)),
	})

	r := run(t, fk, "authz", "policy", "update", "11111111-1111-4111-8111-111111111111", "--text-file", file)
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}

	if got := strings.Join(r.calls(), ","); got != "GET /policies/11111111-1111-4111-8111-111111111111,GET /policies/11111111-1111-4111-8111-111111111111,PUT /policies/11111111-1111-4111-8111-111111111111,GET /policies/11111111-1111-4111-8111-111111111111" {
		t.Fatalf("calls = %s", got)
	}

	var put map[string]any
	_ = json.Unmarshal([]byte(strings.SplitN(fk.bodies[0], " ", 3)[2]), &put)

	if put["policyText"] != newText || put["name"] != "n" || put["kind"] != nil {
		t.Fatalf("PUT body = %v", put)
	}

	// Same values: zero PUTs, status unchanged.
	fk = newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", newText))})
	if r = run(t, fk, "authz", "policy", "update", "11111111-1111-4111-8111-111111111111", "--text-file", file, "--target", "t1"); r.err != nil || len(r.mutating()) != 0 || decodeOut(t, r)["status"] != "unchanged" {
		t.Fatalf("idempotent update: %v %v %s", r.err, r.mutating(), r.out)
	}

	// DEPLOYED: dangerous, refused without a token, zero mutating calls.
	fk = newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", "DEPLOYED", harmless))})
	if r = run(t, fk, "authz", "policy", "update", "11111111-1111-4111-8111-111111111111", "--text-file", file); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("update of a DEPLOYED policy: %v %v", r.code(), r.mutating())
	}

	if r = run(t, fk, "authz", "policy", "update", "11111111-1111-4111-8111-111111111111", "--type", "API"); r.code() != clierr.CodeUsage {
		t.Fatalf("--type is not an update flag: %v", r.code())
	}
}

// deploy, disable and delete are D: zero mutating calls without a token;
// already in the wanted state sends nothing.
func TestPolicyDangerousTransitions(t *testing.T) {
	for _, c := range []struct {
		verb, from, to, method, path string
	}{
		{"deploy", "DRAFT", "DEPLOYED", "POST", "/policies/11111111-1111-4111-8111-111111111111/deploy"},
		{"disable", "DEPLOYED", "DISABLED", "POST", "/policies/11111111-1111-4111-8111-111111111111/disable"},
	} {
		t.Run(c.verb, func(t *testing.T) {
			fk := newFake(t, map[string][]reply{
				"GET /policies/11111111-1111-4111-8111-111111111111": {{body: policyJSON("11111111-1111-4111-8111-111111111111", "n", c.from, harmless)}, {body: policyJSON("11111111-1111-4111-8111-111111111111", "n", c.to, harmless)}},
				c.method + " " + c.path[0:0] + c.path:                ok(`{}`),
			})

			r := run(t, fk, "authz", "policy", c.verb, "11111111-1111-4111-8111-111111111111")
			if r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
				t.Fatalf("no confirm: %v %v", r.code(), r.mutating())
			}

			fk.hits = map[string]int{}
			if r = run(t, fk, "authz", "policy", c.verb, "11111111-1111-4111-8111-111111111111", "--yes"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
				t.Fatalf("--yes without a TTY: %v %v", r.code(), r.mutating())
			}

			fk.hits = map[string]int{}
			tok, _ := planToken(t, fk, "authz", "policy", c.verb, "11111111-1111-4111-8111-111111111111")
			fk.hits = map[string]int{}

			r = run(t, fk, "authz", "policy", c.verb, "11111111-1111-4111-8111-111111111111", "--confirm", tok)
			if r.err != nil || strings.Join(r.mutating(), ",") != c.method+" "+c.path {
				t.Fatalf("confirmed: %v %v", r.err, r.mutating())
			}

			out := decodeOut(t, r)
			if out["policyStatus"] != c.to {
				t.Fatalf("read-back = %v", out)
			}

			same := newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", c.to, harmless))})
			if r = run(t, same, "authz", "policy", c.verb, "11111111-1111-4111-8111-111111111111"); r.err != nil || len(r.mutating()) != 0 || decodeOut(t, r)["status"] != "unchanged" {
				t.Fatalf("already %s: %v %v", c.to, r.err, r.mutating())
			}
		})
	}
}

func TestPolicyDisableOfAForbidWarnsThatAccessCanOpen(t *testing.T) {
	fk := newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", "DEPLOYED", "// c\n@id(\"x\")\n"+harmless))})

	_, plan := planToken(t, fk, "authz", "policy", "disable", "11111111-1111-4111-8111-111111111111")
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "OPEN access") {
		t.Fatalf("notes = %s", notes)
	}
}

func TestPolicyDelete(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /policies/11111111-1111-4111-8111-111111111111":    {{body: policyJSON("11111111-1111-4111-8111-111111111111", "n", "DEPLOYED", harmless)}, {body: policyJSON("11111111-1111-4111-8111-111111111111", "n", "DEPLOYED", harmless)}, {status: 404, body: `{}`}},
		"DELETE /policies/11111111-1111-4111-8111-111111111111": ok(``),
	})

	if r := run(t, fk, "authz", "policy", "delete", "11111111-1111-4111-8111-111111111111"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("no confirm: %v", r.code())
	}

	tok, plan := planToken(t, fk, "authz", "policy", "delete", "11111111-1111-4111-8111-111111111111")
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "DEPLOYED") {
		t.Fatalf("notes = %s", notes)
	}

	fk.hits = map[string]int{"GET /policies/11111111-1111-4111-8111-111111111111": 1}

	r := run(t, fk, "authz", "policy", "delete", "11111111-1111-4111-8111-111111111111", "--confirm", tok)
	if r.err != nil || decodeOut(t, r)["status"] != "deleted" {
		t.Fatalf("%v %s", r.err, r.out)
	}

	// Still there after the DELETE: exit 6.
	fk = newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", harmless)), "DELETE /policies/11111111-1111-4111-8111-111111111111": ok(``)})
	tok, _ = planToken(t, fk, "authz", "policy", "delete", "11111111-1111-4111-8111-111111111111")

	if r = run(t, fk, "authz", "policy", "delete", "11111111-1111-4111-8111-111111111111", "--confirm", tok); r.code() != clierr.CodeConflict {
		t.Fatalf("read-back: %v", r.code())
	}
}

// A confirm token is bound to the target: another org refuses it.
func TestConfirmTokenIsBoundToThePolicyState(t *testing.T) {
	fk := newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "n", "DRAFT", harmless)), "POST /policies/11111111-1111-4111-8111-111111111111/deploy": ok(`{}`)})
	tok, _ := planToken(t, fk, "authz", "policy", "deploy", "11111111-1111-4111-8111-111111111111")

	changed := newFake(t, map[string][]reply{"GET /policies/11111111-1111-4111-8111-111111111111": ok(policyJSON("11111111-1111-4111-8111-111111111111", "renamed", "DRAFT", harmless))})
	if r := run(t, changed, "authz", "policy", "deploy", "11111111-1111-4111-8111-111111111111", "--confirm", tok); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("stale token: %v %v", r.code(), r.mutating())
	}
}

// GAPL-001 asks the server: a group that exists under a readable id is
// accepted, one that does not is still refused, and so is every named
// group when the list cannot be read.
func TestPolicyCreateNamedGroup(t *testing.T) {
	file := writeFile(t, "g.gapl", `permit(principal in Group::"support", action, resource == MCPTool::"a.b");`)

	for name, c := range map[string]struct {
		groups reply
		want   bool
	}{
		"exists":     {reply{body: `{"data":[{"entityId":"support","entityType":"Group"}],"pagination":{"page":1,"perPage":100,"pageCount":1,"pageItemsCount":1,"totalCount":1}}`}, true},
		"unknown":    {reply{body: `{"data":[],"pagination":{"page":1,"perPage":100,"pageCount":0,"pageItemsCount":0,"totalCount":0}}`}, false},
		"unreadable": {reply{status: 403, body: `{}`}, false},
	} {
		fk := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
		fk.routes["GET /entities"] = []reply{c.groups}

		r := run(t, fk, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--dry-run")
		if (r.err == nil) != c.want || (!c.want && r.code() != clierr.CodeFindings) || len(r.mutating()) != 0 {
			t.Errorf("%s: code %v, err %v, calls %v", name, r.code(), r.err, r.calls())
		}
	}
}
