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
)

const polA = "11111111-1111-4111-8111-111111111111"

func notesOf(plan map[string]any) string {
	var b strings.Builder

	notes, _ := plan["notes"].([]any)
	for _, n := range notes {
		fmt.Fprintln(&b, n)
	}

	return b.String()
}

func deployFake(t *testing.T, pdps string) *fakeAuthz {
	return newFake(t, map[string][]reply{
		"GET /policies/" + polA:              {{body: policyJSON(polA, "n", "DRAFT", harmless)}, {body: policyJSON(polA, "n", "DRAFT", harmless)}, {body: policyJSON(polA, "n", "DEPLOYED", harmless)}},
		"POST /policies/" + polA + "/deploy": ok(`{}`),
		"GET /pdps":                          ok(pdps),
	})
}

// a deploy whose target no PDP serves says so in the plan and,
// after the deploy, warns "deployed but not enforced" and reports it.
func TestPolicyDeployWarnsWhenNoPDPServesTheTarget(t *testing.T) {
	fk := deployFake(t, `[{"id":"p1","name":"other","targetPdpId":"other"}]`)

	tok, plan := planToken(t, fk, "authz", "policy", "deploy", polA)

	notes := notesOf(plan)
	if !strings.Contains(notes, "no PDP serves target 't1'") || !strings.Contains(notes, "gctl ai authz pdp create --name t1 --target-pdp-id t1") {
		t.Fatalf("notes = %s", notes)
	}

	if !strings.Contains(notes, "gravitee_gamma_enabled=true") {
		t.Fatalf("commit note missing: %s", notes)
	}

	r := run(t, fk, "authz", "policy", "deploy", polA, "--confirm", tok)
	if r.err != nil {
		t.Fatalf("confirmed: %v %s", r.err, r.errOut)
	}

	if !strings.Contains(r.errOut, "deployed but not enforced") {
		t.Fatalf("stderr = %q", r.errOut)
	}

	out := decodeOut(t, r)
	if out["enforced"] != false || fmt.Sprint(out["unservedTargets"]) != "[t1]" {
		t.Fatalf("out = %v", out)
	}
}

// A served target gives no note, no warning and no extra field; an
// unreadable PDP list never blocks the deploy.
func TestPolicyDeployServedOrUnknown(t *testing.T) {
	for name, pdps := range map[string][]reply{
		"served":     ok(`[{"id":"p1","name":"t1","targetPdpId":"t1"}]`),
		"unreadable": {{status: 403, body: `{}`}},
	} {
		t.Run(name, func(t *testing.T) {
			fk := deployFake(t, "[]")
			fk.routes["GET /pdps"] = pdps

			tok, plan := planToken(t, fk, "authz", "policy", "deploy", polA)
			if strings.Contains(notesOf(plan), "no PDP serves") {
				t.Fatalf("notes = %s", notesOf(plan))
			}

			r := run(t, fk, "authz", "policy", "deploy", polA, "--confirm", tok)
			if r.err != nil || strings.Contains(r.errOut, "not enforced") {
				t.Fatalf("confirmed: %v %q", r.err, r.errOut)
			}

			if _, ok := decodeOut(t, r)["enforced"]; ok {
				t.Fatalf("enforced field on a served target")
			}
		})
	}
}

// policy create --deploy checks the targets it sends.
func TestPolicyCreateDeployChecksTargets(t *testing.T) {
	file := writeFile(t, "p.gapl", harmless)
	fk := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
	fk.routes["GET /pdps"] = ok(`[]`)
	fk.routes["GET /policies/22222222-2222-4222-8222-222222222222"] = ok(policyJSON("22222222-2222-4222-8222-222222222222", "dr", "DEPLOYED", harmless))

	args := []string{"authz", "policy", "create", "--name", "dr", "--text-file", file, "--target", "bad'name", "--deploy"}

	tok, plan := planToken(t, fk, args...)
	if !strings.Contains(notesOf(plan), "--name <target> --target-pdp-id <target>") {
		t.Fatalf("unsafe target printed as is: %s", notesOf(plan))
	}

	r := run(t, fk, append(args, "--confirm", tok)...)
	if r.err != nil || !strings.Contains(r.errOut, "deployed but not enforced") || decodeOut(t, r)["enforced"] != false {
		t.Fatalf("confirmed: %v %q", r.err, r.errOut)
	}

	// '*' is served by any PDP
	fk3 := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
	fk3.routes["GET /pdps"] = ok(`[{"id":"p1","targetPdpId":"x"}]`)

	if _, plan = planToken(t, fk3, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--target", "*", "--deploy"); strings.Contains(notesOf(plan), "no PDP serves") {
		t.Fatalf("'*': %s", notesOf(plan))
	}

	// '<targetPdpId>@<tag>' is served by the PDP with that targetPdpId; an
	// unserved one names the PDP id, not the tag, in the create hint
	fk4 := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
	fk4.routes["GET /pdps"] = ok(`[{"id":"p1","targetPdpId":"default"}]`)

	if _, plan = planToken(t, fk4, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--target", "default@edge-eu", "--deploy"); strings.Contains(notesOf(plan), "no PDP serves") {
		t.Fatalf("'default@edge-eu': %s", notesOf(plan))
	}

	_, plan = planToken(t, fk4, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--target", "billing@edge-eu", "--deploy")
	if notes := notesOf(plan); !strings.Contains(notes, "no PDP serves target 'billing@edge-eu'") || !strings.Contains(notes, "--name billing --target-pdp-id billing") {
		t.Fatalf("'billing@edge-eu': %s", notes)
	}

	// without targets nothing is checked
	fk2 := createFake(t, policyJSON("old", "other", "DRAFT", "x"))
	fk2.routes["GET /pdps"] = ok(`[]`)

	if _, plan = planToken(t, fk2, "authz", "policy", "create", "--name", "dr", "--text-file", file, "--deploy"); strings.Contains(notesOf(plan), "no PDP serves") {
		t.Fatalf("no targets: %s", notesOf(plan))
	}
}
