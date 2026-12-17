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

func pdpJSON(strict bool) string {
	s := "false"
	if strict {
		s = "true"
	}

	return `{"id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd","name":"team","status":"PUBLISHED","strict":` + s + `,"targetPdpId":"team"}`
}

func TestPdpReads(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /pdps": ok(fixture(t, "authz.pdps")),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd":                       ok(fixture(t, "authz.pdp")),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/schema-problems":       ok(fixture(t, "authz.pdp.schema-problems")),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/draft-policy-problems": ok(`[]`),
		"GET /pdps/sharding-tags":                                              ok(`["eu","us"]`),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints":             ok(`[{"id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee","path":"/x/","name":"x","targetPdpId":"team","wellKnownPath":"/.well-known/authzen-configuration/x/"}]`),
	})

	for _, c := range []struct {
		args []string
		call string
	}{
		{[]string{"pdp", "list"}, "GET /pdps"},
		{[]string{"pdp", "get", "dddddddd-dddd-4ddd-8ddd-dddddddddddd"}, "GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd"},
		{[]string{"pdp", "get", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--problems"}, "GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/schema-problems?page=1&perPage=10"},
		{[]string{"pdp", "get", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--problems", "--draft"}, "GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/draft-policy-problems"},
		{[]string{"pdp", "sharding-tags"}, "GET /pdps/sharding-tags"},
		{[]string{"pdp", "endpoint", "list", "dddddddd-dddd-4ddd-8ddd-dddddddddddd"}, "GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints"},
	} {
		r := run(t, fk, append([]string{"authz"}, c.args...)...)
		if r.err != nil || strings.Join(r.calls(), ",") != c.call {
			t.Fatalf("%v: %v %v", c.args, r.err, r.calls())
		}
	}

	// The PDP list is a bare array: the envelope counts it.
	env := decodeOut(t, run(t, fk, "authz", "pdp", "list"))
	if pg, _ := env["pagination"].(map[string]any); pg["totalCount"] != float64(1) {
		t.Fatalf("env = %v", env)
	}

	tags := decodeOut(t, run(t, fk, "authz", "pdp", "sharding-tags"))
	if d, _ := tags["data"].([]any); len(d) != 2 || obj(d[0])["tag"] != "eu" {
		t.Fatalf("tags = %v", tags)
	}

	if r := run(t, fk, "authz", "pdp", "sharding-tags", "-o", "id"); r.out != "eu\nus\n" {
		t.Fatalf("-o id = %q", r.out)
	}

	if r := run(t, fk, "authz", "pdp", "get", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--draft"); r.code() != clierr.CodeUsage {
		t.Fatalf("--draft without --problems: %v", r.code())
	}
}

func TestPdpCreate(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /pdps":  ok(`[]`),
		"POST /pdps": ok(`{"id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}`),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd": ok(pdpJSON(false)),
	})

	r := run(t, fk, "authz", "pdp", "create", "--name", "team", "--target-pdp-id", "team")
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /pdps" || decodeOut(t, r)["status"] != "created" {
		t.Fatalf("%v %v %s", r.err, r.mutating(), r.errOut)
	}

	if !strings.Contains(fk.bodies[0], `"targetPdpId":"team"`) || strings.Contains(fk.bodies[0], "strict") {
		t.Fatalf("body = %s", fk.bodies[0])
	}

	dup := newFake(t, map[string][]reply{"GET /pdps": ok(`[` + pdpJSON(false) + `]`)})
	if r = run(t, dup, "authz", "pdp", "create", "--name", "team"); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("duplicate: %v %v", r.code(), r.mutating())
	}

	if r = run(t, fk, "authz", "pdp", "create"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("no name: %v", r.code())
	}
}

// set-strict: true is W, false is D (T2); the same value sends nothing.
func TestPdpSetStrict(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd":        {{body: pdpJSON(false)}, {body: pdpJSON(true)}},
		"PUT /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/strict": ok(pdpJSON(true)),
	})

	r := run(t, fk, "authz", "pdp", "set-strict", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--strict=true")
	if r.err != nil || strings.Join(r.mutating(), ",") != "PUT /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/strict" || decodeOut(t, r)["strict"] != true {
		t.Fatalf("true: %v %v", r.err, r.mutating())
	}

	strictOn := newFake(t, map[string][]reply{"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd": ok(pdpJSON(true))})
	if r = run(t, strictOn, "authz", "pdp", "set-strict", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--strict=true"); r.err != nil || len(r.mutating()) != 0 || decodeOut(t, r)["status"] != "unchanged" {
		t.Fatalf("same value: %v %v", r.err, r.mutating())
	}

	if r = run(t, strictOn, "authz", "pdp", "set-strict", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--strict=false"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("false without confirm: %v %v", r.code(), r.mutating())
	}

	_, plan := planToken(t, strictOn, "authz", "pdp", "set-strict", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--strict=false")
	if plan["tier"] != "dangerous" {
		t.Fatalf("tier = %v", plan["tier"])
	}

	if r = run(t, strictOn, "authz", "pdp", "set-strict", "dddddddd-dddd-4ddd-8ddd-dddddddddddd"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("missing --strict: %v", r.code())
	}
}

func TestPdpDeleteNotesDependents(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd":           {{body: pdpJSON(false)}, {body: pdpJSON(false)}, {status: 404, body: `{}`}},
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints": ok(`[{"id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"}]`),
		"GET /policies": ok(listOf(policyJSON("11111111-1111-4111-8111-111111111111", "only-team", "DRAFT", harmless))),
		"DELETE /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd": ok(``),
	})
	fk.routes["GET /policies"] = ok(listOf(strings.Replace(policyJSON("11111111-1111-4111-8111-111111111111", "only-team", "DRAFT", harmless), `"t1"`, `"team"`, 1)))

	if r := run(t, fk, "authz", "pdp", "delete", "dddddddd-dddd-4ddd-8ddd-dddddddddddd"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("no confirm: %v %v", r.code(), r.mutating())
	}

	fk.hits = map[string]int{}
	tok, plan := planToken(t, fk, "authz", "pdp", "delete", "dddddddd-dddd-4ddd-8ddd-dddddddddddd")
	notes, _ := json.Marshal(plan["notes"])

	if !strings.Contains(string(notes), "1 decision endpoint") || !strings.Contains(string(notes), "only-team") {
		t.Fatalf("notes = %s", notes)
	}

	fk.hits = map[string]int{"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd": 1}
	if r := run(t, fk, "authz", "pdp", "delete", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--confirm", tok); r.err != nil || decodeOut(t, r)["status"] != "deleted" {
		t.Fatalf("%v %s", r.err, r.out)
	}

	// The server's 409 PdpSoleTarget is exit 6.
	refused := newFake(t, map[string][]reply{
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd":           ok(pdpJSON(false)),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints": ok(`[]`),
		"GET /policies": ok(listOf()),
		"DELETE /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd": {{status: 409, body: `{"error":"PdpSoleTarget","message":"m"}`}},
	})
	tok, _ = planToken(t, refused, "authz", "pdp", "delete", "dddddddd-dddd-4ddd-8ddd-dddddddddddd")

	if r := run(t, refused, "authz", "pdp", "delete", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--confirm", tok); r.code() != clierr.CodeConflict {
		t.Fatalf("409: %v", r.code())
	}
}

func TestPdpEndpoints(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd":                                                   ok(pdpJSON(false)),
		"POST /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints":                                        ok(`{"id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"}`),
		"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints":                                         {{body: `[{"id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee","path":"/x/","wellKnownPath":"/w/"}]`}, {body: `[{"id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee","path":"/x/","wellKnownPath":"/w/"}]`}, {body: `[]`}},
		"DELETE /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints/eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee": ok(``),
	})

	// add checks the PDP's endpoints first (none yet), then reads back.
	fk.routes["GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints"] = append([]reply{{body: `[]`}}, fk.routes["GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints"]...)

	r := run(t, fk, "authz", "pdp", "endpoint", "add", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "--path", "/x")
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints" || decodeOut(t, r)["path"] != "/x/" {
		t.Fatalf("add: %v %v %s", r.err, r.mutating(), r.out)
	}

	if r = run(t, fk, "authz", "pdp", "endpoint", "remove", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("remove without confirm: %v", r.code())
	}

	fk.hits["GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints"] = 1
	tok, _ := planToken(t, fk, "authz", "pdp", "endpoint", "remove", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee")
	fk.hits["GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints"] = 2

	if r = run(t, fk, "authz", "pdp", "endpoint", "remove", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", "--confirm", tok); r.err != nil || decodeOut(t, r)["status"] != "deleted" {
		t.Fatalf("remove: %v %s", r.err, r.out)
	}

	if r = run(t, newFake(t, map[string][]reply{"GET /pdps/dddddddd-dddd-4ddd-8ddd-dddddddddddd/endpoints": ok(`[]`)}), "authz", "pdp", "endpoint", "remove", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "99999999-9999-4999-8999-999999999999"); r.code() != clierr.CodeNotFound {
		t.Fatalf("missing endpoint: %v", r.code())
	}
}
