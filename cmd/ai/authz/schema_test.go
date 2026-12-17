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

const schemaDoc = `{"id":"55555555-5555-4555-8555-555555555555","name":"team-schema","schema":"entity A;","targets":["team"],"parses":true,"warnings":[]}`

const impact = `{"broken":[],"brokenTotal":0,"fixed":[],"fixedTotal":0,"conflicts":[]}`

func TestSchemaReads(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /schema":        ok(`{"schema":""}`),
		"GET /schema/parsed": ok(`{}`),
		"GET /schemas":       ok(`[` + schemaDoc + `]`),
		"GET /schemas/55555555-5555-4555-8555-555555555555/parsed":        ok(`{"":{"entityTypes":{"A":{}}}}`),
		"GET /schemas/55555555-5555-4555-8555-555555555555/delete-impact": ok(impact),
	})

	for _, c := range []struct {
		args []string
		call string
	}{
		{[]string{"schema", "base", "get"}, "GET /schema"},
		{[]string{"schema", "base", "get", "--parsed"}, "GET /schema/parsed"},
		{[]string{"schema", "list"}, "GET /schemas"},
		{[]string{"schema", "get", "55555555-5555-4555-8555-555555555555"}, "GET /schemas"},
		{[]string{"schema", "get", "55555555-5555-4555-8555-555555555555", "--parsed"}, "GET /schemas/55555555-5555-4555-8555-555555555555/parsed"},
		{[]string{"schema", "delete-impact", "55555555-5555-4555-8555-555555555555"}, "GET /schemas/55555555-5555-4555-8555-555555555555/delete-impact"},
	} {
		if r := run(t, fk, append([]string{"authz"}, c.args...)...); r.err != nil || strings.Join(r.calls(), ",") != c.call {
			t.Fatalf("%v: %v %v", c.args, r.err, r.calls())
		}
	}

	if r := run(t, fk, "authz", "schema", "get", "99999999-9999-4999-8999-999999999999"); r.code() != clierr.CodeNotFound {
		t.Fatalf("missing: %v", r.code())
	}
}

func TestSchemaValidateAndImpact(t *testing.T) {
	text := writeFile(t, "s.txt", "entity A;")
	asJSON := writeFile(t, "s.json", `{"schema":"entity B;"}`)
	fk := newFake(t, map[string][]reply{
		"POST /schema/validate": {{body: `{"valid":true,"errors":[]}`}, {body: `{"valid":true,"errors":[]}`}, {body: `{"valid":false,"errors":["line 1:7 x"]}`}, {body: `{"valid":true,"errors":[]}`}},
		"POST /schemas/impact":  ok(impact),
	})

	if r := run(t, fk, "authz", "schema", "validate", "-f", text); r.err != nil || !strings.Contains(fk.bodies[0], `"schema":"entity A;"`) {
		t.Fatalf("text: %v %v", r.err, fk.bodies)
	}

	if r := run(t, fk, "authz", "schema", "validate", "-f", asJSON); r.err != nil || !strings.Contains(fk.bodies[1], `"schema":"entity B;"`) {
		t.Fatalf("json: %v %v", r.err, fk.bodies)
	}

	if r := run(t, fk, "authz", "schema", "validate", "-f", text); r.code() != clierr.CodeFindings {
		t.Fatalf("invalid: %v", r.code())
	}

	r := run(t, fk, "authz", "schema", "impact", "--name", "n", "--schema-file", text, "--target", "team")
	if r.err != nil || strings.Join(r.calls(), ",") != "POST /schemas/impact" {
		t.Fatalf("impact: %v %v", r.err, r.calls())
	}

	if r = run(t, fk, "authz", "schema", "impact", "--name", "n", "--schema-file", text); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("impact without target: %v", r.code())
	}

	// N-6: both POSTs are on the read-only allow-list, so gctl-ro sends them.
	if r = runWith(t, fk, runOpts{ro: true}, "authz", "schema", "validate", "-f", text); r.err != nil || strings.Join(r.calls(), ",") != "POST /schema/validate" {
		t.Fatalf("gctl-ro validate: %v %v", r.err, r.calls())
	}

	if r = runWith(t, fk, runOpts{ro: true}, "authz", "schema", "impact", "--name", "n", "--schema-file", text, "--target", "team"); r.err != nil || strings.Join(r.calls(), ",") != "POST /schemas/impact" {
		t.Fatalf("gctl-ro impact: %v %v", r.err, r.calls())
	}
}

// schema create is D (SEC-06: AuthzSchema), with the impact in the plan.
func TestSchemaCreate(t *testing.T) {
	text := writeFile(t, "s.txt", "entity A;")
	fk := newFake(t, map[string][]reply{
		"GET /schemas":         {{body: `[]`}, {body: `[` + schemaDoc + `]`}},
		"POST /schemas/impact": ok(`{"broken":[],"brokenTotal":2,"fixed":[],"fixedTotal":0,"conflicts":[]}`),
		"POST /schemas":        ok(`{"id":"55555555-5555-4555-8555-555555555555"}`),
	})
	args := []string{"authz", "schema", "create", "--name", "team-schema", "--schema-file", text, "--target", "team"}

	if r := run(t, fk, args...); r.code() != clierr.CodeUsage || strings.Join(r.mutating(), ",") != "POST /schemas/impact" {
		t.Fatalf("no confirm: %v %v", r.code(), r.mutating())
	}

	fk.hits = map[string]int{}
	tok, plan := planToken(t, fk, args...)
	if notes, _ := json.Marshal(plan["notes"]); plan["tier"] != "dangerous" || !strings.Contains(string(notes), "2 object(s) broken") {
		t.Fatalf("plan = %v", plan)
	}

	fk.hits = map[string]int{}

	r := run(t, fk, append(args, "--confirm", tok)...)
	if r.err != nil || decodeOut(t, r)["status"] != "created" {
		t.Fatalf("%v %s", r.err, r.out)
	}

	dup := newFake(t, map[string][]reply{"GET /schemas": ok(`[` + schemaDoc + `]`)})
	if r = run(t, dup, args...); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("duplicate: %v", r.code())
	}
}

func TestSchemaUpdateAndDelete(t *testing.T) {
	text := writeFile(t, "s.txt", "entity A;")
	newText := writeFile(t, "n.txt", "entity B;")
	updated := strings.Replace(schemaDoc, "entity A;", "entity B;", 1)

	fk := newFake(t, map[string][]reply{"GET /schemas": ok(`[` + schemaDoc + `]`)})
	if r := run(t, fk, "authz", "schema", "update", "55555555-5555-4555-8555-555555555555", "--schema-file", text); r.err != nil || len(r.mutating()) != 0 || decodeOut(t, r)["status"] != "unchanged" {
		t.Fatalf("idempotent: %v %v", r.err, r.mutating())
	}

	fk = newFake(t, map[string][]reply{
		"GET /schemas":         {{body: `[` + schemaDoc + `]`}, {body: `[` + schemaDoc + `]`}, {body: `[` + updated + `]`}},
		"POST /schemas/impact": ok(impact),
		"PUT /schemas/55555555-5555-4555-8555-555555555555": ok(updated),
	})
	tok, _ := planToken(t, fk, "authz", "schema", "update", "55555555-5555-4555-8555-555555555555", "--schema-file", newText)
	fk.hits["GET /schemas"] = 1

	r := run(t, fk, "authz", "schema", "update", "55555555-5555-4555-8555-555555555555", "--schema-file", newText, "--confirm", tok)
	if r.err != nil || !strings.Contains(strings.Join(r.mutating(), ","), "PUT /schemas/55555555-5555-4555-8555-555555555555") {
		t.Fatalf("update: %v %v", r.err, r.mutating())
	}

	del := newFake(t, map[string][]reply{
		"GET /schemas": {{body: `[` + schemaDoc + `]`}, {body: `[` + schemaDoc + `]`}, {body: `[]`}},
		"GET /schemas/55555555-5555-4555-8555-555555555555/delete-impact": ok(impact),
		"DELETE /schemas/55555555-5555-4555-8555-555555555555":            ok(``),
	})
	tok, _ = planToken(t, del, "authz", "schema", "delete", "55555555-5555-4555-8555-555555555555")

	if r = run(t, del, "authz", "schema", "delete", "55555555-5555-4555-8555-555555555555", "--confirm", tok); r.err != nil || decodeOut(t, r)["status"] != "deleted" {
		t.Fatalf("delete: %v %s", r.err, r.out)
	}
}

// The base schema is a singleton: set validates first and is D.
func TestSchemaBaseSetAndDelete(t *testing.T) {
	text := writeFile(t, "s.txt", "entity A;")
	fk := newFake(t, map[string][]reply{
		"POST /schema/validate": ok(`{"valid":true,"errors":[]}`),
		"GET /schema":           {{body: `{"schema":""}`}, {body: `{"schema":""}`}, {body: `{"schema":"entity A;"}`}},
		"PUT /schema":           ok(`{"schema":"entity A;"}`),
	})

	if r := run(t, fk, "authz", "schema", "base", "set", "-f", text); r.code() != clierr.CodeUsage || len(r.mutating()) != 1 {
		t.Fatalf("no confirm (only the validate POST): %v %v", r.code(), r.mutating())
	}

	fk.hits = map[string]int{}
	tok, _ := planToken(t, fk, "authz", "schema", "base", "set", "-f", text)
	fk.hits = map[string]int{"GET /schema": 1}

	r := run(t, fk, "authz", "schema", "base", "set", "-f", text, "--confirm", tok)
	if r.err != nil || !strings.Contains(strings.Join(r.mutating(), ","), "PUT /schema") {
		t.Fatalf("set: %v %v", r.err, r.mutating())
	}

	invalid := newFake(t, map[string][]reply{"POST /schema/validate": ok(`{"valid":false,"errors":["x"]}`)})
	if r = run(t, invalid, "authz", "schema", "base", "set", "-f", text); r.code() != clierr.CodeFindings {
		t.Fatalf("invalid: %v", r.code())
	}

	empty := newFake(t, map[string][]reply{"GET /schema": ok(`{"schema":""}`)})
	if r = run(t, empty, "authz", "schema", "base", "delete"); r.err != nil || len(r.mutating()) != 0 {
		t.Fatalf("delete of an empty schema: %v %v", r.err, r.mutating())
	}

	full := newFake(t, map[string][]reply{"GET /schema": {{body: `{"schema":"entity A;"}`}, {body: `{"schema":"entity A;"}`}, {body: `{"schema":""}`}}, "DELETE /schema": ok(``)})
	if r = run(t, full, "authz", "schema", "base", "delete"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("delete without confirm: %v", r.code())
	}

	tok, _ = planToken(t, full, "authz", "schema", "base", "delete")
	if r = run(t, full, "authz", "schema", "base", "delete", "--confirm", tok); r.err != nil {
		t.Fatalf("delete: %v", r.err)
	}
}
