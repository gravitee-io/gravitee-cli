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

const (
	pdpID  = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	epID   = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	polID  = "11111111-1111-4111-8111-111111111111"
	newID  = "22222222-2222-4222-8222-222222222222"
	goneID = "99999999-9999-4999-8999-999999999999"
)

// pdpPolicyFake answers every read the PDP and policy W/D leaves make
// before their plan: a non-strict PDP with one endpoint, a DRAFT policy,
// and no policy named "dr".
func pdpPolicyFake(t *testing.T) *fakeAuthz {
	t.Helper()

	return newFake(t, map[string][]reply{
		"GET /pdps":                               ok(`[]`),
		"GET /pdps/" + pdpID:                      ok(pdpJSON(false)),
		"GET /pdps/" + pdpID + "/endpoints":       ok(`[{"id":"` + epID + `","path":"/x/"}]`),
		"GET /policies":                           ok(listOf()),
		"GET /policies/" + polID:                  ok(policyJSON(polID, "n", "DRAFT", harmless)),
		"POST /policies":                          ok(`{"id":"` + newID + `"}`),
		"GET /policies/" + newID:                  ok(policyJSON(newID, "dr", "DRAFT", harmless)),
		"POST /pdps":                              ok(`{"id":"` + pdpID + `"}`),
		"POST /pdps/" + pdpID + "/endpoints":      ok(`{"id":"` + epID + `"}`),
		"PUT /pdps/" + pdpID + "/strict":          ok(pdpJSON(true)),
		"DELETE /pdps/" + pdpID:                   ok(``),
		"DELETE /policies/" + polID:               ok(``),
		"POST /policies/" + polID + "/deploy":     ok(`{}`),
		"DELETE /pdps/" + pdpID + "/endpoints/.*": ok(``),
	})
}

// Escalation fixtures (07 §2): each trigger of a W→D leaf plans as
// dangerous, its negative fixture stays W, and every D leaf plans as D.
// A dry run sends no write.
func TestPdpPolicyEscalationFixtures(t *testing.T) {
	text := writeFile(t, "p.gapl", harmless)
	broad := writeFile(t, "b.gapl", "permit(principal, action, resource);")

	for _, c := range []struct {
		name string
		args []string
		tier string
	}{
		{"pdp create", []string{"pdp", "create", "--name", "team", "--target-pdp-id", "team"}, "write"},
		{"pdp create --strict", []string{"pdp", "create", "--name", "team", "--strict"}, "write"},
		{"pdp set-strict true (negative)", []string{"pdp", "set-strict", pdpID, "--strict=true"}, "write"},
		{"pdp set-strict false (T2)", []string{"pdp", "set-strict", pdpID, "--strict=false"}, "dangerous"},
		{"pdp delete", []string{"pdp", "delete", pdpID}, "dangerous"},
		{"pdp endpoint add (T6)", []string{"pdp", "endpoint", "add", pdpID, "--path", "/y"}, "write"},
		{"pdp endpoint remove", []string{"pdp", "endpoint", "remove", pdpID, epID}, "dangerous"},
		{"policy create (negative)", []string{"policy", "create", "--name", "dr", "--text-file", text}, "write"},
		{"policy create --deploy", []string{"policy", "create", "--name", "dr", "--text-file", text, "--deploy"}, "dangerous"},
		{"policy create --allow-broad-permit", []string{"policy", "create", "--name", "dr", "--text-file", broad, "--allow-broad-permit"}, "dangerous"},
		{"policy deploy", []string{"policy", "deploy", polID}, "dangerous"},
		{"policy delete", []string{"policy", "delete", polID}, "dangerous"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := pdpPolicyFake(t)
			if strings.Contains(c.name, "endpoint add") {
				fk.routes["GET /pdps/"+pdpID+"/endpoints"] = ok(`[]`)
			}

			if strings.Contains(c.name, "strict false") {
				fk.routes["GET /pdps/"+pdpID] = ok(pdpJSON(true))
			}

			r := run(t, fk, append(append([]string{"authz"}, c.args...), "--dry-run", "-o", "json")...)
			if r.err != nil || len(r.mutating()) != 0 {
				t.Fatalf("dry run: %v %v %s", r.err, r.mutating(), r.errOut)
			}

			plan := decodeOut(t, r)
			if plan["tier"] != c.tier {
				t.Fatalf("tier = %v, want %s", plan["tier"], c.tier)
			}

			if c.tier == "dangerous" {
				// Without a token: refused, nothing sent.
				fk.hits = map[string]int{}
				if r = run(t, fk, append([]string{"authz"}, c.args...)...); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
					t.Fatalf("without a token: %v %v", r.code(), r.mutating())
				}
			}
		})
	}
}

// pdp create --strict sends strict true and says what strict does.
func TestPdpCreateStrictBodyAndNote(t *testing.T) {
	fk := pdpPolicyFake(t)
	fk.routes["GET /pdps/"+pdpID] = ok(pdpJSON(true))

	_, plan := planToken(t, fk, "authz", "pdp", "create", "--name", "team", "--strict")
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "strict PDP refuses") {
		t.Fatalf("notes = %s", notes)
	}

	r := run(t, fk, "authz", "pdp", "create", "--name", "team", "--target-pdp-id", "team", "--strict")
	if r.err != nil || !strings.Contains(fk.bodies[0], `"strict":true`) {
		t.Fatalf("%v %v", r.err, fk.bodies)
	}

	if out := decodeOut(t, r); out["status"] != "created" || out["strict"] != true || out["targetPdpId"] != "team" {
		t.Fatalf("out = %v", out)
	}
}

// Read-back after a write: a stored state that does not match is exit 6.
func TestPdpPolicyReadBackMismatches(t *testing.T) {
	text := writeFile(t, "p.gapl", harmless)

	for _, c := range []struct {
		name  string
		setup func(fk *fakeAuthz)
		args  []string
	}{
		{"set-strict reads strict false", nil, []string{"pdp", "set-strict", pdpID, "--strict=true"}},
		{"endpoint add is not listed", func(fk *fakeAuthz) { fk.routes["GET /pdps/"+pdpID+"/endpoints"] = ok(`[]`) },
			[]string{"pdp", "endpoint", "add", pdpID, "--path", "/y"}},
		{"policy create --deploy stays DRAFT", func(fk *fakeAuthz) {
			fk.routes["POST /policies/"+newID+"/deploy"] = ok(`{}`)
		}, []string{"policy", "create", "--name", "dr", "--text-file", text, "--deploy"}},
		{"policy deploy stays DRAFT", nil, []string{"policy", "deploy", polID}},
		{"pdp delete still present", nil, []string{"pdp", "delete", pdpID}},
		{"endpoint remove still listed", nil, []string{"pdp", "endpoint", "remove", pdpID, epID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := pdpPolicyFake(t)
			if c.setup != nil {
				c.setup(fk)
			}

			args := append([]string{"authz"}, c.args...)
			if strings.HasPrefix(c.name, "set-strict") || strings.HasPrefix(c.name, "endpoint add") {
				// W: no token needed.
				if r := run(t, fk, args...); r.code() != clierr.CodeConflict || len(r.mutating()) != 1 {
					t.Fatalf("exit %v, mutating %v", r.code(), r.mutating())
				}

				return
			}

			tok, _ := planToken(t, fk, args...)
			fk.hits = map[string]int{}

			if r := run(t, fk, append(args, "--confirm", tok)...); r.code() != clierr.CodeConflict || len(r.mutating()) == 0 {
				t.Fatalf("exit %v, mutating %v (%s)", r.code(), r.mutating(), r.errOut)
			}
		})
	}
}

// A rerun of a delete or deploy on an object that is gone is exit 5 with
// zero mutating calls (the idempotent rerun of a D leaf).
func TestPdpPolicyMissingObjectsExit5(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /pdps/" + goneID:                {{status: 404, body: `{"error":"PdpNotFound","message":"m"}`}},
		"GET /pdps/" + goneID + "/endpoints": {{status: 404, body: `{"error":"PdpNotFound","message":"m"}`}},
		"GET /policies/" + goneID:            {{status: 404, body: `{"error":"PolicyNotFound","message":"m"}`}},
		"GET /pdps/" + pdpID + "/endpoints":  ok(`[]`),
	})

	for _, args := range [][]string{
		{"pdp", "get", goneID},
		{"pdp", "set-strict", goneID, "--strict=true"},
		{"pdp", "endpoint", "list", goneID},
		{"pdp", "endpoint", "add", goneID, "--path", "/y"},
		{"pdp", "delete", goneID},
		{"pdp", "delete", goneID, "--dry-run"},
		{"pdp", "endpoint", "remove", goneID, epID},
		{"pdp", "endpoint", "remove", pdpID, epID, "--dry-run"},
		{"policy", "deploy", goneID},
		{"policy", "deploy", goneID, "--dry-run"},
		{"policy", "delete", goneID},
		{"policy", "delete", goneID, "--dry-run"},
	} {
		r := run(t, fk, append([]string{"authz"}, args...)...)
		if r.code() != clierr.CodeNotFound || len(r.mutating()) != 0 {
			t.Fatalf("%v: exit %v, mutating %v", args, r.code(), r.mutating())
		}
	}
}

// deploy of a stored text with lint errors says so in the plan.
func TestPolicyDeployNotesStoredLintErrors(t *testing.T) {
	fk := pdpPolicyFake(t)
	fk.routes["GET /policies/"+polID] = ok(policyJSON(polID, "n", "DRAFT", `permit(principal == User::"u", action, resource) unless { true };`))

	_, plan := planToken(t, fk, "authz", "policy", "deploy", polID)
	notes, _ := json.Marshal(plan["notes"])

	if !strings.Contains(string(notes), "lint errors") || !strings.Contains(string(notes), "12-30 s") {
		t.Fatalf("notes = %s", notes)
	}
}
