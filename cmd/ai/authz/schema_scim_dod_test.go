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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// 07 §19 DoD for schema base set|delete, schema update|delete|impact|
// delete-impact and scim connection create|get|delete|limits|capabilities|
// discover.

const scimID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"

// otherSchema holds the target "other" under the name "other-schema".
const otherSchema = `{"id":"66666666-6666-4666-8666-666666666666","name":"other-schema","schema":"entity O;","targets":["other"],"parses":true,"warnings":[]}`

// schemaScimFake answers every read these leaves make before their plan:
// a base schema with text, two named schemas, one SCIM connection and its
// stored capabilities.
func schemaScimFake(t *testing.T) *fakeAuthz {
	t.Helper()

	return newFake(t, map[string][]reply{
		"POST /schema/validate":                              ok(`{"valid":true,"errors":[]}`),
		"GET /schema":                                        ok(`{"schema":"entity A;"}`),
		"PUT /schema":                                        ok(`{}`),
		"DELETE /schema":                                     ok(``),
		"GET /schemas":                                       ok(`[` + schemaDoc + `,` + otherSchema + `]`),
		"POST /schemas/impact":                               ok(impact),
		"PUT /schemas/" + schemaID:                           ok(`{}`),
		"DELETE /schemas/" + schemaID:                        ok(``),
		"GET /schemas/" + schemaID + "/delete-impact":        ok(impact),
		"GET /scim/connections":                              ok(`[]`),
		"POST /scim/connections":                             ok(`{"id":"` + scimID + `"}`),
		"GET /scim/connections/" + scimID:                    ok(scimConn),
		"DELETE /scim/connections/" + scimID:                 ok(``),
		"GET /scim/connections/" + scimID + "/_capabilities": ok(`{"outcome":"FAILED","discovered":false,"fallback":false,"detail":"d"}`),
		"POST /scim/connections/" + scimID + "/_discover":    ok(`{"failure":null,"read":{"outcome":"FAILED","discovered":false,"fallback":false,"detail":"d"}}`),
		"POST /scim/connections/_discover":                   ok(`{"outcome":"FAILED","discovered":false}`),
		"GET /scim/connections/_limits":                      ok(`{"maxSyncLimit":1000}`),
	})
}

var scimCreateArgs = []string{"scim", "connection", "create", "--name", "corp", "--slug", "corp", "--base-url", "https://directory.example.com/scim", "--token-stdin", "--enabled=false"}

// Escalation fixtures (07 §2): schema update/delete and the base schema
// set/delete are D (SEC-06 AuthzSchema; the base schema is an
// environment-wide singleton, P1b-8), and so is scim connection delete;
// scim connection create and discover stay W (negative fixtures). Every dry
// run sends no persisting write; every D plan is refused without a token
// and with --yes but no TTY, with zero persisting writes.
func TestSchemaScimEscalationFixtures(t *testing.T) {
	newText := writeFile(t, "n.txt", "entity B;")

	for _, c := range []struct {
		name string
		args []string
		tier string
	}{
		{"schema update of the text", []string{"schema", "update", schemaID, "--schema-file", newText}, "dangerous"},
		{"schema update of the name", []string{"schema", "update", schemaID, "--name", "renamed"}, "dangerous"},
		{"schema delete", []string{"schema", "delete", schemaID}, "dangerous"},
		{"schema base set", []string{"schema", "base", "set", "-f", newText}, "dangerous"},
		{"schema base delete", []string{"schema", "base", "delete"}, "dangerous"},
		{"scim connection delete", []string{"scim", "connection", "delete", scimID}, "dangerous"},
		{"scim connection create (negative)", scimCreateArgs, "write"},
		{"scim connection discover <id> (negative)", []string{"scim", "connection", "discover", scimID}, "write"},
		{"scim connection discover --base-url (negative)", []string{"scim", "connection", "discover", "--base-url", "https://directory.example.com/scim"}, "write"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := schemaScimFake(t)
			args := append([]string{"authz"}, c.args...)
			o := runOpts{stdin: scimToken}

			r := runWith(t, fk, o, append(args, "--dry-run", "-o", "json")...)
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
				if r = runWith(t, fk, o, append(args, extra...)...); r.code() != clierr.CodeUsage || !allPreviews(r.mutating()) {
					t.Fatalf("%v without a token: %v %v", extra, r.code(), r.mutating())
				}
			}
		})
	}
}

// The W leaves run without a token and send exactly their one write.
func TestSchemaScimWriteLeavesNeedNoToken(t *testing.T) {
	fk := schemaScimFake(t)
	if r := runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, scimCreateArgs...)...); r.err != nil ||
		strings.Join(r.mutating(), ",") != "POST /scim/connections" || decodeOut(t, r)["status"] != "created" {
		t.Fatalf("create: %v %v", r.err, r.mutating())
	}

	fk = schemaScimFake(t)
	if r := run(t, fk, "authz", "scim", "connection", "discover", scimID); r.err != nil ||
		strings.Join(r.mutating(), ",") != "POST /scim/connections/"+scimID+"/_discover" || len(r.calls()) != 3 {
		t.Fatalf("discover: %v %v", r.err, r.calls())
	}
}

// schema update: a new name or target that another schema holds exits 6
// before the plan (the server accepts a duplicate name and answers 409
// SchemaTargetTaken for a target, live on authz 3.25.3); a text-only
// update is not blocked by a name another schema shares.
func TestSchemaUpdateConflicts(t *testing.T) {
	newText := writeFile(t, "n.txt", "entity B;")

	for _, c := range []struct {
		name string
		args []string
	}{
		{"name held by another schema", []string{"--name", "other-schema"}},
		{"target held by another schema", []string{"--target", "other"}},
	} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			fk := schemaScimFake(t)

			r := run(t, fk, append(append([]string{"authz", "schema", "update", schemaID}, c.args...), extra...)...)
			if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
				t.Fatalf("%s %v: exit %v, mutating %v", c.name, extra, r.code(), r.mutating())
			}

			e := clierr.Classify(r.err)
			if d, _ := e.Details.(map[string]any); d["id"] != "66666666-6666-4666-8666-666666666666" || !strings.Contains(e.Hint, "schema update") {
				t.Fatalf("%s: details %v hint %q", c.name, e.Details, e.Hint)
			}
		}
	}

	// A stored duplicate name (made elsewhere) does not block a text update.
	dup := strings.Replace(otherSchema, "other-schema", "team-schema", 1)
	fk := schemaScimFake(t)
	fk.routes["GET /schemas"] = ok(`[` + schemaDoc + `,` + dup + `]`)

	if _, plan := planToken(t, fk, "authz", "schema", "update", schemaID, "--schema-file", newText); plan["tier"] != "dangerous" {
		t.Fatalf("text update with a shared name: %v", plan)
	}

	// Its own target and name are not a conflict.
	fk = schemaScimFake(t)
	if _, plan := planToken(t, fk, "authz", "schema", "update", schemaID, "--target", "team", "--name", "team-schema"); plan["tier"] != "dangerous" {
		t.Fatalf("own target and name: %v", plan)
	}
}

// A schema applies to one PDP gateway (server 400 InvalidArgument, live):
// targets on two gateways exit 2 with zero calls on create, update and
// impact, and so do two tag forms of one targetPdpId (the server counts
// each form as a gateway); one gateway named twice is allowed.
func TestSchemaTargetsOneGateway(t *testing.T) {
	text := writeFile(t, "s.txt", "entity A;")

	for _, args := range [][]string{
		{"schema", "create", "--name", "n", "--schema-file", text, "--target", "a", "--target", "b"},
		{"schema", "impact", "--name", "n", "--schema-file", text, "--target", "a", "--target", "b@t"},
		{"schema", "update", schemaID, "--target", "a", "--target", "b"},
		{"schema", "create", "-f", writeFile(t, "b.json", `{"name":"n","schema":"entity A;","targets":["a","b"]}`)},
		// Live (authz 3.25.3, spike WP2-R2 session 4): the server counts
		// each tag form as its own gateway (400 InvalidArgument).
		{"schema", "impact", "--name", "n", "--schema-file", text, "--target", "a@t1", "--target", "a@t2"},
		{"schema", "create", "--name", "n", "--schema-file", text, "--target", "a", "--target", "a@t1"},
		{"schema", "update", schemaID, "--target", "a@t1,a@t2"},
	} {
		r := run(t, schemaScimFake(t), append([]string{"authz"}, args...)...)
		if r.code() != clierr.CodeUsage || len(r.calls()) != 0 || !strings.Contains(r.err.Error(), "one PDP gateway") {
			t.Fatalf("%v: exit %v, calls %v (%v)", args, r.code(), r.calls(), r.err)
		}
	}

	// One gateway named twice is one gateway.
	fk := schemaScimFake(t)
	if r := run(t, fk, "authz", "schema", "impact", "--name", "n", "--schema-file", text, "--target", "a@t1", "--target", "a@t1"); r.err != nil {
		t.Fatalf("one gateway named twice: %v", r.err)
	}
}

// Read-back after a write: a stored state that does not match is exit 6.
func TestSchemaScimReadBackMismatches(t *testing.T) {
	newText := writeFile(t, "n.txt", "entity B;")
	list := func(items ...string) reply { return reply{body: `[` + strings.Join(items, ",") + `]`} }
	stale := []reply{list(schemaDoc, otherSchema), list(schemaDoc, otherSchema), list(schemaDoc, otherSchema)}

	for _, c := range []struct {
		name  string
		setup func(fk *fakeAuthz)
		args  []string
	}{
		{"schema update: the text is not stored", func(fk *fakeAuthz) { fk.routes["GET /schemas"] = stale },
			[]string{"schema", "update", schemaID, "--schema-file", newText}},
		{"schema update: the name is not stored", func(fk *fakeAuthz) { fk.routes["GET /schemas"] = stale },
			[]string{"schema", "update", schemaID, "--name", "renamed"}},
		{"schema update: the targets are not stored", func(fk *fakeAuthz) { fk.routes["GET /schemas"] = stale },
			[]string{"schema", "update", schemaID, "--target", "team2"}},
		{"schema update: absent after the PUT", func(fk *fakeAuthz) {
			// The dry run's list, the confirmed run's list, the service's
			// merge read before the PUT, then the read-back.
			fk.routes["GET /schemas"] = []reply{list(schemaDoc), list(schemaDoc), list(schemaDoc), list()}
		}, []string{"schema", "update", schemaID, "--schema-file", newText}},
		{"schema delete: still listed", nil, []string{"schema", "delete", schemaID}},
		{"schema base set: another text stored", nil, []string{"schema", "base", "set", "-f", newText}},
		{"schema base delete: still set", nil, []string{"schema", "base", "delete"}},
		{"scim connection delete: still present", nil, []string{"scim", "connection", "delete", scimID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := schemaScimFake(t)
			if c.setup != nil {
				c.setup(fk)
			}

			args := append([]string{"authz"}, c.args...)
			tok, _ := planToken(t, fk, args...)

			if r := run(t, fk, append(args, "--confirm", tok)...); r.code() != clierr.CodeConflict || allPreviews(r.mutating()) ||
				!strings.Contains(r.err.Error(), "read-back mismatch") {
				t.Fatalf("exit %v, mutating %v (%v)", r.code(), r.mutating(), r.err)
			}
		})
	}

	// W leaves (no token): create reads back the slug and the name; discover
	// <id> reads back the stored capabilities.
	for _, c := range []struct {
		name, route, body string
		args              []string
	}{
		{"scim create: another slug stored", "GET /scim/connections/" + scimID, strings.Replace(scimConn, `"slug":"corp"`, `"slug":"corp2"`, 1), scimCreateArgs},
		{"scim create: another name stored", "GET /scim/connections/" + scimID, strings.Replace(scimConn, `"name":"corp"`, `"name":"corp2"`, 1), scimCreateArgs},
		{"scim discover: other capabilities stored", "GET /scim/connections/" + scimID + "/_capabilities", `{"outcome":"SUCCESS","discovered":true}`,
			[]string{"scim", "connection", "discover", scimID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := schemaScimFake(t)
			fk.routes[c.route] = ok(c.body)

			r := runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, c.args...)...)
			if r.code() != clierr.CodeConflict || len(r.mutating()) != 1 || !strings.Contains(r.err.Error(), "read-back mismatch") {
				t.Fatalf("exit %v, mutating %v (%v)", r.code(), r.mutating(), r.err)
			}
		})
	}
}

// A schema or SCIM connection that is gone is exit 5 with zero mutating
// calls: the reads, and the W/D leaves (their idempotent rerun after a
// delete), with and without --dry-run.
func TestSchemaScimMissingObjectsExit5(t *testing.T) {
	newText := writeFile(t, "n.txt", "entity B;")
	gone404 := func(name string) []reply {
		return []reply{{status: 404, body: `{"error":"` + name + `","message":"m"}`}}
	}
	fk := newFake(t, map[string][]reply{
		"GET /schemas": ok(`[` + schemaDoc + `]`),
		"GET /schemas/" + goneID + "/delete-impact":          gone404("SchemaNotFound"),
		"GET /scim/connections/" + goneID:                    gone404("ScimConnectionNotFound"),
		"GET /scim/connections/" + goneID + "/_capabilities": gone404("ScimConnectionNotFound"),
	})

	for _, args := range [][]string{
		{"schema", "update", goneID, "--schema-file", newText},
		{"schema", "update", goneID, "--schema-file", newText, "--dry-run"},
		{"schema", "delete", goneID},
		{"schema", "delete", goneID, "--dry-run"},
		{"schema", "delete-impact", goneID},
		{"scim", "connection", "get", goneID},
		{"scim", "connection", "capabilities", goneID},
		{"scim", "connection", "delete", goneID},
		{"scim", "connection", "delete", goneID, "--dry-run"},
		{"scim", "connection", "discover", goneID},
		{"scim", "connection", "discover", goneID, "--dry-run"},
	} {
		r := run(t, fk, append([]string{"authz"}, args...)...)
		if r.code() != clierr.CodeNotFound || len(r.mutating()) != 0 {
			t.Fatalf("%v: exit %v, mutating %v", args, r.code(), r.mutating())
		}
	}

	// A non-UUID id is exit 2 with no call.
	for _, args := range [][]string{
		{"schema", "update", "not-a-uuid", "--schema-file", newText},
		{"schema", "delete-impact", "not-a-uuid"},
		{"scim", "connection", "get", "not-a-uuid"},
		{"scim", "connection", "capabilities", "not-a-uuid"},
		{"scim", "connection", "discover", "not-a-uuid"},
	} {
		if r := run(t, fk, append([]string{"authz"}, args...)...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
			t.Fatalf("%v: exit %v, calls %v", args, r.code(), r.calls())
		}
	}
}

// Idempotent reruns: the base schema set to its stored text and a scim
// connection create of a taken name or slug send no write.
func TestSchemaScimIdempotentReruns(t *testing.T) {
	same := writeFile(t, "s.txt", "entity A;")

	fk := schemaScimFake(t)
	if r := run(t, fk, "authz", "schema", "base", "set", "-f", same); r.err != nil || !allPreviews(r.mutating()) || decodeOut(t, r)["status"] != "unchanged" {
		t.Fatalf("base set of the stored text: %v %v", r.err, r.mutating())
	}

	for _, stored := range []string{scimConn, strings.Replace(scimConn, `"name":"corp"`, `"name":"x"`, 1), strings.Replace(scimConn, `"slug":"corp"`, `"slug":"x"`, 1)} {
		fk = schemaScimFake(t)
		fk.routes["GET /scim/connections"] = ok(`[` + stored + `]`)

		r := runWith(t, fk, runOpts{stdin: scimToken}, append([]string{"authz"}, scimCreateArgs...)...)
		if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
			t.Fatalf("create of a taken name/slug: %v %v", r.code(), r.mutating())
		}

		if d, _ := clierr.Classify(r.err).Details.(map[string]any); d["id"] != scimID {
			t.Fatalf("details = %v", clierr.Classify(r.err).Details)
		}
	}
}

// Read shapes: impact and delete-impact keep the server's keys; limits and
// capabilities are printed as stored; get never shows a token key; the D
// plans carry the impact note and the delete note.
func TestSchemaScimReadShapes(t *testing.T) {
	text := writeFile(t, "s.txt", "entity A;")
	fk := schemaScimFake(t)

	for _, c := range []struct {
		args []string
		keys []string
	}{
		{[]string{"schema", "impact", "--name", "n", "--schema-file", text, "--target", "t"}, []string{"broken", "brokenTotal", "conflicts", "fixed", "fixedTotal"}},
		{[]string{"schema", "delete-impact", schemaID}, []string{"broken", "brokenTotal", "conflicts", "fixed", "fixedTotal"}},
		{[]string{"scim", "connection", "limits"}, []string{"maxSyncLimit"}},
		{[]string{"scim", "connection", "capabilities", scimID}, []string{"outcome", "discovered", "fallback"}},
		{[]string{"scim", "connection", "get", scimID}, []string{"id", "name", "slug", "baseUrl", "enabled", "source"}},
	} {
		out := decodeOut(t, run(t, fk, append([]string{"authz"}, c.args...)...))
		for _, k := range c.keys {
			if _, ok := out[k]; !ok {
				t.Fatalf("%v: no %s in %v", c.args, k, out)
			}
		}

		if _, ok := out["token"]; ok {
			t.Fatalf("%v prints a token key", c.args)
		}
	}

	_, plan := planToken(t, fk, "authz", "schema", "delete", schemaID)
	if notes := strings.Join(toStrings(arr(plan["notes"])), " "); !strings.Contains(notes, "impact preview") {
		t.Fatalf("schema delete notes: %v", plan["notes"])
	}

	_, plan = planToken(t, fk, "authz", "scim", "connection", "delete", scimID)
	if notes := strings.Join(toStrings(arr(plan["notes"])), " "); !strings.Contains(notes, "scim.corp") {
		t.Fatalf("scim delete notes: %v", plan["notes"])
	}
}
