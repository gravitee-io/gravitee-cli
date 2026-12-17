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

// Stored entities of entityBulkFake: "a" active with team=a, "b" inactive.
const (
	bulkA = `{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"a"},"parents":[],"targets":[],"active":true}`
	bulkB = `{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE","attributes":{},"parents":[],"targets":[],"active":false}`
)

// bulkFileA2 changes a's team and adds c: a REPLACE and a NEW row.
const bulkFileA2 = `{"entities":[` +
	`{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"a2"}},` +
	`{"entityId":"c","entityType":"MCPTool","kind":"RESOURCE"}]}`

const (
	bulkA2 = `{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"a2"},"parents":[],"targets":[],"active":true}`
	bulkC  = `{"entityId":"c","entityType":"MCPTool","kind":"RESOURCE","attributes":{},"parents":[],"targets":[],"active":true}`
)

const bulkPreview = `{"outcome":"PREVIEW","planHash":"h1","blockingErrors":[],"rows":[` +
	`{"index":0,"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","status":"REPLACE"},` +
	`{"index":1,"entityId":"c","entityType":"MCPTool","kind":"RESOURCE","status":"NEW"}]}`

// entityBulkFake answers every read the five entity D leaves make before
// their plan, and their writes.
func entityBulkFake(t *testing.T) *fakeAuthz {
	t.Helper()

	return newFake(t, map[string][]reply{
		"GET /entities":                  ok(listOf(bulkA, bulkB)),
		"GET /entities/_children-counts": ok(`{"data":[]}`),
		"GET /entities/_import/_limits":  ok(`{"maxEntities":1000}`),
		"POST /entities/_import":         {{body: bulkPreview}},
		"POST /entities/_bulk":           ok(`{"status":"ok","created":1,"replaced":1,"failed":0}`),
		"POST /entities/_bulk-active":    ok(`{"updatedEntityIds":["a"],"notFoundEntityIds":[]}`),
		"POST /entities/_bulk-delete":    ok(`{"deletedEntityIds":["a"],"failures":[]}`),
	})
}

// entityBulkCases are the five D leaves (07 §6.1: entity import and bulk
// upsert|delete|set-active are D; set-active is D both ways, T2).
func entityBulkCases(t *testing.T) map[string][]string {
	t.Helper()

	file := writeFile(t, "a2.json", bulkFileA2)
	ids := writeFile(t, "ids.json", `["a","b"]`)

	return map[string][]string{
		"bulk upsert":            {"entity", "bulk", "upsert", "-f", file},
		"import":                 {"entity", "import", "-f", file},
		"bulk set-active false":  {"entity", "bulk", "set-active", "--active=false", "--entity-id", "a"},
		"bulk set-active true":   {"entity", "bulk", "set-active", "--active=true", "-f", ids},
		"bulk delete":            {"entity", "bulk", "delete", "--entity-id", "a", "--entity-id", "b"},
		"bulk delete (ids file)": {"entity", "bulk", "delete", "-f", ids},
	}
}

// Escalation fixtures (07 §2/§19): every entity D leaf plans as dangerous;
// a dry run sends nothing but the import preview; without a token, and
// with --yes but no TTY, it is refused with no persisting write.
func TestEntityBulkEscalationFixtures(t *testing.T) {
	for name, args := range entityBulkCases(t) {
		t.Run(name, func(t *testing.T) {
			fk := entityBulkFake(t)
			full := append([]string{"authz"}, args...)

			r := run(t, fk, append(full, "--dry-run", "-o", "json")...)
			if r.err != nil || !allPreviews(r.mutating()) {
				t.Fatalf("dry run: %v %v %s", r.err, r.mutating(), r.errOut)
			}

			plan := decodeOut(t, r)
			if plan["tier"] != "dangerous" || len(arr(plan["items"])) != 1 {
				t.Fatalf("plan: tier %v items %v", plan["tier"], plan["items"])
			}

			for _, extra := range [][]string{nil, {"--yes"}} {
				fk.hits = map[string]int{}
				if r = run(t, fk, append(full, extra...)...); r.code() != clierr.CodeUsage || !allPreviews(r.mutating()) {
					t.Fatalf("%v without a token: %v %v", extra, r.code(), r.mutating())
				}
			}
		})
	}
}

// A token is bound to the plan and to the stored entities it replaces,
// flips or deletes: when one changes between the dry run and the confirmed
// run, the token no longer matches (exit 6) and nothing is sent.
func TestEntityBulkStaleTokenIsRefused(t *testing.T) {
	cases := entityBulkCases(t)

	for _, name := range []string{"bulk upsert", "bulk set-active true", "bulk delete"} {
		t.Run(name, func(t *testing.T) {
			fk := entityBulkFake(t)
			full := append([]string{"authz"}, cases[name]...)
			tok, _ := planToken(t, fk, full...)

			// a and b now hold another team; the bodies to send are the same,
			// but the stored entities the plan read are not (BeforeDigest).
			fk.routes["GET /entities"] = ok(listOf(
				`{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"x"},"parents":[],"targets":[],"active":true}`,
				`{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"y"},"parents":[],"targets":[],"active":false}`))
			fk.hits = map[string]int{}

			if r := run(t, fk, append(full, "--confirm", tok)...); r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
				t.Fatalf("stale token: %v %v %v", r.code(), r.mutating(), r.err)
			}
		})
	}

	// import: a store that changed after the preview makes the server answer
	// PLAN_CHANGED on the run; gctl says so (exit 6), nothing is imported.
	fk := entityBulkFake(t)
	full := append([]string{"authz"}, cases["import"]...)
	tok, _ := planToken(t, fk, full...)
	fk.routes["POST /entities/_import"] = []reply{{body: bulkPreview}, {body: `{"outcome":"PLAN_CHANGED"}`}}
	fk.hits = map[string]int{}

	r := run(t, fk, append(full, "--confirm", tok)...)
	if r.code() != clierr.CodeConflict || !strings.Contains(r.err.Error(), "PLAN_CHANGED") {
		t.Fatalf("plan changed: %v %v", r.code(), r.err)
	}
}

// Read-back after each write (exit 6 on a mismatch): upsert and import read
// the content they sent, set-active the flag, delete the absence.
func TestEntityBulkReadBackMismatches(t *testing.T) {
	cases := entityBulkCases(t)

	for _, c := range []struct {
		name, leaf, after, want string
	}{
		{"upsert: an entity is missing", "bulk upsert", listOf(bulkA2), "entities present"},
		{"upsert: stored content differs", "bulk upsert", listOf(bulkA, bulkC), "entities stored as sent"},
		{"import: an entity is missing", "import", listOf(bulkC), "entities present"},
		{"import: stored content differs", "import", listOf(bulkA, bulkC), "entities stored as sent"},
		{"set-active: flag unchanged", "bulk set-active true", listOf(bulkA, bulkB), "entities active"},
		{"delete: an entity is left", "bulk delete", listOf(bulkB), "entities left"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fk := entityBulkFake(t)
			full := append([]string{"authz"}, cases[c.leaf]...)
			tok, _ := planToken(t, fk, full...)

			// The confirmed run reads the store as the plan saw it, then the
			// read-back sees c.after.
			fk.routes["GET /entities"] = []reply{{body: listOf(bulkA, bulkB)}, {body: c.after}}
			fk.routes["POST /entities/_import"] = []reply{{body: bulkPreview}, {body: `{"outcome":"IMPORTED","result":{"created":1,"replaced":1,"failed":0}}`}}
			fk.hits = map[string]int{}

			r := run(t, fk, append(full, "--confirm", tok)...)
			if r.code() != clierr.CodeConflict || !strings.Contains(r.err.Error(), c.want) {
				t.Fatalf("exit %v, err %v", r.code(), r.err)
			}
		})
	}

	// The matching read-back passes, and import reports the server counts.
	fk := entityBulkFake(t)
	full := append([]string{"authz"}, cases["import"]...)
	tok, _ := planToken(t, fk, full...)
	fk.routes["GET /entities"] = []reply{{body: listOf(bulkA, bulkB)}, {body: listOf(bulkA2, bulkC)}}
	fk.routes["POST /entities/_import"] = []reply{{body: bulkPreview}, {body: `{"outcome":"IMPORTED","result":{"created":1,"replaced":1,"failed":0}}`}}
	fk.hits = map[string]int{}

	r := run(t, fk, append(full, "--confirm", tok)...)
	if out := decodeOut(t, r); r.err != nil || out["status"] != "imported" || out["created"] != float64(1) || out["replaced"] != float64(1) {
		t.Fatalf("import: %v %v", r.err, out)
	}

	if calls := r.calls(); !strings.HasPrefix(calls[len(calls)-1], "GET /entities?entityId=a&entityId=c") {
		t.Fatalf("read-back = %v", calls)
	}
}

// A row the preview resolves from another format (no entityId in the file
// entity) is read back for its presence only.
func TestEntityImportReadsBackOtherFormatsByPresence(t *testing.T) {
	raw := writeFile(t, "raw.json", `[{"uid":{"type":"MCPTool","id":"c"},"attrs":{"team":"r"},"parents":[]}]`)
	preview := `{"outcome":"PREVIEW","planHash":"h1","blockingErrors":[],"rows":[{"index":0,"entityId":"c","entityType":"MCPTool","kind":"RESOURCE","status":"NEW"}]}`
	fk := newFake(t, map[string][]reply{
		"GET /entities/_import/_limits": ok(`{"maxEntities":1000}`),
		"POST /entities/_import":        {{body: preview}, {body: preview}, {body: `{"outcome":"IMPORTED","result":{"created":1,"replaced":0,"failed":0}}`}},
		"GET /entities":                 ok(listOf(bulkC)),
	})

	tok, _ := planToken(t, fk, "authz", "entity", "import", "-f", raw, "--default-kind", "RESOURCE")
	if r := run(t, fk, "authz", "entity", "import", "-f", raw, "--default-kind", "RESOURCE", "--confirm", tok); r.err != nil {
		t.Fatalf("raw import: %v", r.err)
	}

	if !strings.Contains(fk.bodies[0], `"defaultKind":"RESOURCE"`) {
		t.Fatalf("body = %s", fk.bodies[0])
	}

	fk.routes["GET /entities"] = ok(listOf())
	fk.routes["POST /entities/_import"] = []reply{{body: preview}, {body: `{"outcome":"IMPORTED","result":{"created":0,"replaced":0,"failed":1}}`}}
	fk.hits = map[string]int{}

	tok, _ = planToken(t, fk, "authz", "entity", "import", "-f", raw, "--default-kind", "RESOURCE")
	fk.hits = map[string]int{}

	if r := run(t, fk, "authz", "entity", "import", "-f", raw, "--default-kind", "RESOURCE", "--confirm", tok); r.code() != clierr.CodeConflict {
		t.Fatalf("a failed row must not pass the read-back: %v %v", r.code(), r.err)
	}
}

// Bad input exits 2 before any call.
func TestEntityBulkUsageErrors(t *testing.T) {
	empty := writeFile(t, "empty.json", `[]`)
	noKind := writeFile(t, "nokind.json", `[{"entityId":"a","entityType":"MCPTool"}]`)
	badID := writeFile(t, "badid.json", `[{"entityId":"a/b","entityType":"MCPTool","kind":"RESOURCE"}]`)
	notObj := writeFile(t, "notobj.json", `["a"]`)
	idsObj := writeFile(t, "idsobj.json", `{"ids":["a"]}`)
	good := writeFile(t, "good.json", `[{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE"}]`)

	for name, args := range map[string][]string{
		"upsert without -f":         {"entity", "bulk", "upsert"},
		"upsert of an empty list":   {"entity", "bulk", "upsert", "-f", empty},
		"upsert without a kind":     {"entity", "bulk", "upsert", "-f", noKind},
		"upsert of a bad entityId":  {"entity", "bulk", "upsert", "-f", badID},
		"upsert of a non-object":    {"entity", "bulk", "upsert", "-f", notObj},
		"import without -f":         {"entity", "import"},
		"import with a bad format":  {"entity", "import", "-f", good, "--format", "XML"},
		"import with a bad kind":    {"entity", "import", "-f", good, "--default-kind", "THING"},
		"set-active without flag":   {"entity", "bulk", "set-active", "--entity-id", "a"},
		"set-active not a bool":     {"entity", "bulk", "set-active", "--active=maybe", "--entity-id", "a"},
		"set-active without ids":    {"entity", "bulk", "set-active", "--active=true"},
		"delete without ids":        {"entity", "bulk", "delete"},
		"delete of a bad entityId":  {"entity", "bulk", "delete", "--entity-id", "../x"},
		"delete with a wrong shape": {"entity", "bulk", "delete", "-f", idsObj},
		"facets with an argument":   {"entity", "facets", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			fk := entityBulkFake(t)
			if r := run(t, fk, append([]string{"authz"}, args...)...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
				t.Fatalf("exit %v, calls %v, err %v", r.code(), r.calls(), r.err)
			}
		})
	}
}

// bulk delete names the cascade in its plan: a child with no other parent
// is deleted with its parent (live, spike WP2-R2 session 3).
func TestEntityBulkDeleteNotesTheCascade(t *testing.T) {
	fk := entityBulkFake(t)
	fk.routes["GET /entities/_children-counts"] = ok(`{"data":[{"entityId":"a","children":[{"entityType":"MCPTool","count":2}]}]}`)

	_, plan := planToken(t, fk, "authz", "entity", "bulk", "delete", "--entity-id", "a")
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "a has children (MCPTool x2)") ||
		!strings.Contains(string(notes), "cascade") {
		t.Fatalf("notes = %s", notes)
	}

	if items := arr(plan["items"]); len(items) != 1 || obj(items[0])["path"] != "{AUTHZ}/entities/_bulk-delete" {
		t.Fatalf("items = %v", plan["items"])
	}
}

// facets is R: it reads, prints the server document, and runs in gctl-ro.
func TestEntityFacetsReadShapes(t *testing.T) {
	fk := entityBulkFake(t)
	fk.routes["GET /entities/_facets"] = ok(`{"entityTypes":["Group","MCPTool"],"sources":["local","gravitee_am"]}`)

	r := runWith(t, fk, runOpts{ro: true}, "authz", "entity", "facets")
	if out := decodeOut(t, r); r.err != nil || len(arr(out["entityTypes"])) != 2 || len(arr(out["sources"])) != 2 {
		t.Fatalf("facets: %v %v", r.err, out)
	}

	fk.routes["GET /entities/_children-counts"] = ok(`{"data":[{"entityId":"a","children":[{"entityType":"MCPTool","count":2}]}]}`)

	r = run(t, fk, "authz", "entity", "facets", "--children", "a")
	if out := decodeOut(t, r); r.err != nil || len(arr(out["data"])) != 1 {
		t.Fatalf("children: %v %v", r.err, out)
	}

	fk.routes["GET /entities/_facets"] = []reply{{status: 500, body: `{"message":"boom"}`}}
	if r = run(t, fk, "authz", "entity", "facets"); r.code() == clierr.CodeOK {
		t.Fatalf("a server error must not exit 0")
	}
}
