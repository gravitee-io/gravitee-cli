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
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/authz"
	"gravitee.io/gctl/internal/clierr"
)

func entityJSON(id string, parents string, active bool) string {
	if parents == "" {
		parents = "[]"
	}

	a := "true"
	if !active {
		a = "false"
	}

	return `{"id":"i-` + id + `","entityId":"` + id + `","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"a","apiKey":"stored-secret-value-12345"},` +
		`"parents":` + parents + `,"targets":[],"active":` + a + `}`
}

const parentP = `[{"entityType":"MCPServer","entityId":"p"}]`

func TestEntityListRoutesFiltersAndIDs(t *testing.T) {
	fk := newFake(t, map[string][]reply{"GET /entities": ok(fixture(t, "authz.entities.type-filter"))})

	r := run(t, fk, "authz", "entity", "list", "--type", "AgentIdentity", "--kind", "principal", "--prefix", "x", "--parent", `MCPServer::"mcp.a"`, "--active", "true")
	if r.err != nil {
		t.Fatal(r.err)
	}

	want := "GET /entities?active=true&entityIdPrefix=x&entityType=AgentIdentity&kind=PRINCIPAL&page=1&parentEntityId=mcp.a&parentEntityType=MCPServer&perPage=10"
	if got := strings.Join(r.calls(), ","); got != want {
		t.Fatalf("calls = %s", got)
	}

	for _, it := range arr(decodeOut(t, r)["data"]) {
		if m, _ := it.(map[string]any); m["entityType"] != "AgentIdentity" {
			t.Fatalf("item of another type: %v", m)
		}
	}

	// -o id prints entityIds (what every entity command takes), one per line.
	ids := run(t, fk, "authz", "entity", "list", "-o", "id")
	if lines := strings.Split(strings.TrimSpace(ids.out), "\n"); len(lines) != 2 || strings.Contains(ids.out, "1b94ff1b") {
		t.Fatalf("-o id = %q", ids.out)
	}

	for _, bad := range [][]string{{"--kind", "X"}, {"--parent", "nope"}, {"--active", "maybe"}} {
		if r := run(t, fk, append([]string{"authz", "entity", "list"}, bad...)...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
			t.Fatalf("%v: %v %v", bad, r.code(), r.calls())
		}
	}
}

// --all fetches every page with the server page size and stops at the total.
func TestEntityListAll(t *testing.T) {
	page := func(ids ...string) string {
		var items []string
		for _, id := range ids {
			items = append(items, entityJSON(id, "", true))
		}

		return `{"data":[` + strings.Join(items, ",") + `],"page":1,"perPage":2,"total":3}`
	}

	fk := newFake(t, map[string][]reply{"GET /entities": {{body: page("a", "b")}, {body: page("c")}}})

	r := run(t, fk, "authz", "entity", "list", "--all")
	if got := strings.Join(r.calls(), ","); got != "GET /entities?page=1&perPage=100,GET /entities?page=2&perPage=100" {
		t.Fatalf("calls = %s", got)
	}

	env := decodeOut(t, r)
	if d, _ := env["data"].([]any); len(d) != 3 || env["truncated"] != false {
		t.Fatalf("env = %v", env)
	}
}

func TestEntityGetRedactsAttributes(t *testing.T) {
	fk := newFake(t, map[string][]reply{"GET /entities/mcp.a:b": ok(entityJSON("mcp.a:b", parentP, true))})

	r := run(t, fk, "authz", "entity", "get", "mcp.a:b")
	if r.err != nil || strings.Contains(r.out, "stored-secret-value") || !strings.Contains(r.out, `"team": "a"`) {
		t.Fatalf("%v %s", r.err, r.out)
	}
}

// SB-AZ-1: the server overwrites on re-POST, so add refuses an existing
// entity (exit 6, zero POSTs).
func TestEntityAddRefusesToOverwrite(t *testing.T) {
	fk := newFake(t, map[string][]reply{"GET /entities/e1": ok(entityJSON("e1", "", true))})

	r := run(t, fk, "authz", "entity", "add", "--entity-id", "e1", "--type", "MCPTool", "--kind", "RESOURCE")
	if r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("%v %v", r.code(), r.mutating())
	}

	if !strings.Contains(clierr.Classify(r.err).Hint, "entity update e1") {
		t.Fatalf("hint = %q", clierr.Classify(r.err).Hint)
	}
}

func addFake(t *testing.T, readBack string) *fakeAuthz {
	return newFake(t, map[string][]reply{
		"GET /entities/e1": {{status: 404, body: `{"error":"EntityNotFound"}`}, {body: readBack}},
		"POST /entities":   ok(readBack),
	})
}

// add is W without a parent and D with one (07 T7).
func TestEntityAddTiers(t *testing.T) {
	fk := addFake(t, entityJSON("e1", "", true))

	r := run(t, fk, "authz", "entity", "add", "--entity-id", "e1", "--type", "MCPTool", "--kind", "resource", "--attr", "team=a")
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /entities" {
		t.Fatalf("W add: %v %v %s", r.err, r.mutating(), r.errOut)
	}

	var sent map[string]any
	_ = json.Unmarshal([]byte(strings.SplitN(fk.bodies[0], " ", 3)[2]), &sent)

	if sent["kind"] != "RESOURCE" || sent["entityId"] != "e1" {
		t.Fatalf("body = %v", sent)
	}

	fk = addFake(t, entityJSON("e1", parentP, true))
	args := []string{"authz", "entity", "add", "--entity-id", "e1", "--type", "MCPTool", "--kind", "RESOURCE", "--parent", `MCPServer::"p"`}

	if r = run(t, fk, args...); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("--parent without confirm: %v %v", r.code(), r.mutating())
	}

	fk.hits = map[string]int{}
	tok, plan := planToken(t, fk, args...)

	if plan["tier"] != "dangerous" {
		t.Fatalf("tier = %v", plan["tier"])
	}

	fk.hits = map[string]int{}
	if r = run(t, fk, append(args, "--confirm", tok)...); r.err != nil || decodeOut(t, r)["status"] != "created" {
		t.Fatalf("confirmed: %v %s", r.err, r.out)
	}
}

// A secret-keyed attribute never travels as a flag; from -f it is
// registered and scrubbed from any echo.
func TestEntityAddSecrets(t *testing.T) {
	fk := addFake(t, entityJSON("e1", "", true))

	if r := run(t, fk, "authz", "entity", "add", "--entity-id", "e1", "--type", "MCPTool", "--kind", "RESOURCE", "--attr", "apiKey=x"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("--attr apiKey: %v %v", r.code(), r.calls())
	}

	secret := "file-secret-value-0123456789"
	file := writeFile(t, "e.json", `{"entityId":"e1","entityType":"MCPTool","kind":"RESOURCE","attributes":{"apiKey":"`+secret+`"}}`)
	fk = newFake(t, map[string][]reply{
		"GET /entities/e1": {{status: 404, body: `{}`}},
		"POST /entities":   {{status: 400, body: `{"error":"Bad","message":"rejected ` + secret + `"}`}},
	})

	r := run(t, fk, "authz", "entity", "add", "-f", file)
	if r.err == nil {
		t.Fatal("the 400 must fail the command")
	}

	// What reaches the user is the rendered envelope (json and text): the
	// server echo of the -f secret is scrubbed (SEC-03).
	for _, format := range []string{"json", "table"} {
		var buf bytes.Buffer

		_ = clierr.Render(&buf, clierr.Classify(r.err), format)

		if strings.Contains(buf.String()+r.out+r.errOut, secret) {
			t.Fatalf("the secret leaked (%s):\n%s", format, buf.String())
		}
	}
}

func TestEntityAddReadBackMismatch(t *testing.T) {
	fk := addFake(t, entityJSON("e1", "", false))

	if r := run(t, fk, "authz", "entity", "add", "--entity-id", "e1", "--type", "MCPTool", "--kind", "RESOURCE"); r.code() != clierr.CodeConflict {
		t.Fatalf("active false after create: %v", r.code())
	}
}

func TestEntityUpdate(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /entities/e1": {{body: entityJSON("e1", parentP, true)}},
		"PUT /entities/e1": ok(entityJSON("e1", parentP, true)),
	})

	// An attribute change is W: no token needed.
	r := run(t, fk, "authz", "entity", "update", "e1", "--attr", "team=b")
	if r.err != nil || strings.Join(r.mutating(), ",") != "PUT /entities/e1" {
		t.Fatalf("attr: %v %v", r.err, r.mutating())
	}

	// The stored masked secret is not written back: the service merges on
	// the raw read, so the PUT carries the stored value.
	if !strings.Contains(fk.bodies[0], "stored-secret-value-12345") || !strings.Contains(fk.bodies[0], `"team":"b"`) {
		t.Fatalf("PUT body = %s", fk.bodies[0])
	}

	// Same values: zero PUTs.
	if r = run(t, fk, "authz", "entity", "update", "e1", "--attr", "team=a", "--parent", `MCPServer::"p"`); r.err != nil || len(r.mutating()) != 0 {
		t.Fatalf("idempotent: %v %v", r.err, r.mutating())
	}

	// Parents or active: D, refused without a token.
	for _, extra := range [][]string{{"--clear-parents"}, {"--active", "false"}, {"--parent", `MCPServer::"q"`}} {
		if r = run(t, fk, append([]string{"authz", "entity", "update", "e1"}, extra...)...); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
			t.Fatalf("%v: %v %v", extra, r.code(), r.mutating())
		}
	}

	if r = run(t, fk, "authz", "entity", "update", "e1", "-f", writeFile(t, "u.json", `{"entityType":"X"}`)); r.code() != clierr.CodeUsage {
		t.Fatalf("frozen field: %v", r.code())
	}
}

func TestEntityUpdateConfirmedReadsBackParents(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /entities/e1": {{body: entityJSON("e1", parentP, true)}, {body: entityJSON("e1", "[]", true)}},
		"PUT /entities/e1": ok(`{}`),
	})

	tok, _ := planToken(t, fk, "authz", "entity", "update", "e1", "--clear-parents")
	fk.hits = map[string]int{}

	r := run(t, fk, "authz", "entity", "update", "e1", "--clear-parents", "--confirm", tok)
	if r.err != nil || len(arr(decodeOut(t, r)["parents"])) != 0 {
		t.Fatalf("%v %s", r.err, r.out)
	}

	// The server kept the parent: exit 6.
	fk = newFake(t, map[string][]reply{"GET /entities/e1": ok(entityJSON("e1", parentP, true)), "PUT /entities/e1": ok(`{}`)})
	tok, _ = planToken(t, fk, "authz", "entity", "update", "e1", "--clear-parents")

	if r = run(t, fk, "authz", "entity", "update", "e1", "--clear-parents", "--confirm", tok); r.code() != clierr.CodeConflict {
		t.Fatalf("read-back: %v", r.code())
	}
}

// delete is D and shows the cascade from _children-counts.
func TestEntityDelete(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /entities/p":                {{body: entityJSON("p", "", true)}, {body: entityJSON("p", "", true)}, {status: 404, body: `{}`}},
		"GET /entities/_children-counts": ok(`{"data":[{"entityId":"p","children":[{"entityType":"MCPTool","count":2}]}]}`),
		"DELETE /entities/p":             ok(`{}`),
	})

	if r := run(t, fk, "authz", "entity", "delete", "p"); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("no confirm: %v %v", r.code(), r.mutating())
	}

	fk.hits = map[string]int{}
	tok, plan := planToken(t, fk, "authz", "entity", "delete", "p")

	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "cascade") || !strings.Contains(string(notes), "MCPTool x2") {
		t.Fatalf("notes = %s", notes)
	}

	fk.hits = map[string]int{"GET /entities/p": 1}

	r := run(t, fk, "authz", "entity", "delete", "p", "--confirm", tok)
	if r.err != nil || strings.Join(r.mutating(), ",") != "DELETE /entities/p" || decodeOut(t, r)["status"] != "deleted" {
		t.Fatalf("%v %v", r.err, r.mutating())
	}

	if r = run(t, newFake(t, map[string][]reply{"GET /entities/x": {{status: 404, body: `{}`}}}), "authz", "entity", "delete", "x"); r.code() != clierr.CodeNotFound {
		t.Fatalf("missing: %v", r.code())
	}
}

func TestEntityFacets(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /entities/_facets":          ok(`{"entityTypes":["Group"],"sources":["local"]}`),
		"GET /entities/_children-counts": ok(`{"data":[]}`),
	})

	if r := run(t, fk, "authz", "entity", "facets"); r.err != nil || strings.Join(r.calls(), ",") != "GET /entities/_facets" {
		t.Fatalf("%v %v", r.err, r.calls())
	}

	r := run(t, fk, "authz", "entity", "facets", "--children", "a", "--children", "b")
	if r.err != nil || strings.Join(r.calls(), ",") != "GET /entities/_children-counts?entityId=a&entityId=b" {
		t.Fatalf("%v %v", r.err, r.calls())
	}

	if r = run(t, fk, "authz", "entity", "facets", "-o", "id"); r.code() != clierr.CodeUsage {
		t.Fatalf("-o id: %v", r.code())
	}
}

func bulkList(entities ...string) string { return listOf(entities...) }

func TestEntityBulkUpsert(t *testing.T) {
	file := writeFile(t, "b.json", `{"entities":[`+
		`{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"a"}},`+
		`{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE"}]}`)

	stored := `{"id":"i-a","entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{"team":"a"},"parents":[],"targets":[],"active":true}`
	fk := newFake(t, map[string][]reply{
		"GET /entities":        {{body: bulkList(stored)}, {body: bulkList(stored, `{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE","active":true}`)}},
		"POST /entities/_bulk": ok(`{"status":"ok","created":1,"replaced":0,"failed":0}`),
	})

	if r := run(t, fk, "authz", "entity", "bulk", "upsert", "-f", file); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("no confirm: %v %v", r.code(), r.mutating())
	}

	fk.hits = map[string]int{}
	tok, plan := planToken(t, fk, "authz", "entity", "bulk", "upsert", "-f", file)

	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "1 entities are unchanged") {
		t.Fatalf("notes = %s", notes)
	}

	fk.hits = map[string]int{}

	r := run(t, fk, "authz", "entity", "bulk", "upsert", "-f", file, "--confirm", tok)
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /entities/_bulk" {
		t.Fatalf("%v %v", r.err, r.mutating())
	}

	if !strings.Contains(fk.bodies[0], `"entityId":"b"`) || strings.Contains(fk.bodies[0], `"entityId":"a"`) {
		t.Fatalf("only the new entity is sent: %s", fk.bodies[0])
	}

	if !strings.Contains(r.calls()[0], "entityId=a&entityId=b") {
		t.Fatalf("existing read = %v", r.calls())
	}

	// Everything stored already: zero POSTs.
	fk = newFake(t, map[string][]reply{"GET /entities": ok(bulkList(stored, `{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE","active":true}`))})
	if r = run(t, fk, "authz", "entity", "bulk", "upsert", "-f", file); r.err != nil || len(r.mutating()) != 0 || decodeOut(t, r)["status"] != "unchanged" {
		t.Fatalf("idempotent: %v %v", r.err, r.mutating())
	}
}

func TestEntityBulkDeleteAndSetActive(t *testing.T) {
	stored := bulkList(entityJSON("a", "", true), entityJSON("b", "", false))
	fk := newFake(t, map[string][]reply{
		"GET /entities":                  {{body: stored}},
		"GET /entities/_children-counts": ok(`{"data":[]}`),
	})

	// Only the stored ids whose flag differs are sent.
	_, plan := planToken(t, fk, "authz", "entity", "bulk", "set-active", "--active=false", "--entity-id", "a", "--entity-id", "b", "--entity-id", "c")
	items, _ := plan["items"].([]any)

	if len(items) != 1 || !strings.Contains(fmt.Sprint(obj(items[0])["description"]), "a") ||
		strings.Contains(fmt.Sprint(obj(items[0])["description"]), "b") {
		t.Fatalf("plan = %v", plan)
	}

	if r := run(t, fk, "authz", "entity", "bulk", "set-active", "--entity-id", "a"); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("missing --active: %v", r.code())
	}

	// Already in the wanted state: zero POSTs.
	if r := run(t, fk, "authz", "entity", "bulk", "set-active", "--active=false", "--entity-id", "b"); r.err != nil || len(r.mutating()) != 0 {
		t.Fatalf("idempotent set-active: %v %v", r.err, r.mutating())
	}

	_, plan = planToken(t, fk, "authz", "entity", "bulk", "delete", "--entity-id", "a", "--entity-id", "c")
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), "1 entityIds do not exist") {
		t.Fatalf("notes = %s", notes)
	}

	none := newFake(t, map[string][]reply{"GET /entities": ok(bulkList())})
	if r := run(t, none, "authz", "entity", "bulk", "delete", "--entity-id", "gone"); r.err != nil || len(r.mutating()) != 0 {
		t.Fatalf("idempotent delete: %v %v", r.err, r.mutating())
	}

	many := make([]string, 0, 202)
	for i := 0; i < 101; i++ {
		many = append(many, "--entity-id", "e"+strings.Repeat("x", i%3)+string(rune('a'+i%26))+strings.Repeat("y", i/26))
	}

	if r := run(t, fk, append([]string{"authz", "entity", "bulk", "delete"}, many...)...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
		t.Fatalf("more than 100 ids: %v %v", r.code(), len(r.calls()))
	}
}

func TestEntityBulkDeleteConfirmedReadsBack(t *testing.T) {
	fk := newFake(t, map[string][]reply{
		"GET /entities":                  {{body: bulkList(entityJSON("a", "", true))}, {body: bulkList()}},
		"GET /entities/_children-counts": ok(`{"data":[]}`),
		"POST /entities/_bulk-delete":    ok(`{"deletedEntityIds":["a"],"failures":[]}`),
	})

	tok, _ := planToken(t, fk, "authz", "entity", "bulk", "delete", "--entity-id", "a")
	fk.hits = map[string]int{}

	r := run(t, fk, "authz", "entity", "bulk", "delete", "--entity-id", "a", "--confirm", tok)
	if r.err != nil || strings.Join(r.mutating(), ",") != "POST /entities/_bulk-delete" || decodeOut(t, r)["deleted"] != float64(1) {
		t.Fatalf("%v %v %s", r.err, r.mutating(), r.out)
	}
}

// import: the preview POST (dryRun=true) is the only call before the
// token; the run is bound to the preview hash.
func TestEntityImport(t *testing.T) {
	file := writeFile(t, "i.json", `[{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE"}]`)
	preview := `{"outcome":"PREVIEW","planHash":"h1","blockingErrors":[],"rows":[{"entityId":"a","status":"NEW"}]}`
	fk := newFake(t, map[string][]reply{
		"GET /entities/_import/_limits": ok(`{"maxEntities":1000}`),
		"POST /entities/_import":        {{body: preview}, {body: preview}, {body: preview}, {body: `{"outcome":"IMPORTED","result":{"created":1,"replaced":0,"failed":0}}`}},
		"GET /entities":                 ok(listOf(`{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","active":true}`)),
	})

	r := run(t, fk, "authz", "entity", "import", "-f", file)
	if r.code() != clierr.CodeUsage || !allPreviews(r.mutating()) || len(r.mutating()) != 1 {
		t.Fatalf("no confirm: %v %v", r.code(), r.mutating())
	}

	tok, plan := planToken(t, fk, "authz", "entity", "import", "-f", file)
	if items, _ := plan["items"].([]any); len(items) != 1 {
		t.Fatalf("plan = %v", plan)
	}

	r = run(t, fk, "authz", "entity", "import", "-f", file, "--confirm", tok)
	if r.err != nil || decodeOut(t, r)["status"] != "imported" {
		t.Fatalf("%v %s", r.err, r.out)
	}

	// The run (dryRun=false) is the last write; the read-back GET follows it.
	calls := r.calls()
	if last := fk.bodies[len(fk.bodies)-1]; !strings.Contains(last, `"planHash":"h1"`) || len(calls) < 2 ||
		!strings.Contains(calls[len(calls)-2], "dryRun=false") || !strings.HasPrefix(calls[len(calls)-1], "GET /entities?entityId=a") {
		t.Fatalf("run body/calls = %s %v", last, r.calls())
	}

	blocked := newFake(t, map[string][]reply{
		"GET /entities/_import/_limits": ok(`{"maxEntities":1}`),
		"POST /entities/_import":        ok(`{"outcome":"BLOCKED","blockingErrors":["x"]}`),
	})
	if r = run(t, blocked, "authz", "entity", "import", "-f", file); r.code() != clierr.CodeFindings {
		t.Fatalf("blocking errors: %v", r.code())
	}

	two := writeFile(t, "two.json", `[{"entityId":"a","entityType":"T","kind":"RESOURCE"},{"entityId":"b","entityType":"T","kind":"RESOURCE"}]`)
	if r = run(t, blocked, "authz", "entity", "import", "-f", two); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("over the limit: %v %v", r.code(), r.mutating())
	}
}

// The preview marks every existing entity REPLACE, also an identical one
// (live on authz 3.25.3): a rerun of the same file is unchanged with only
// the preview sent; a stored entity that differs keeps the D plan.
func TestEntityImportRerunIsUnchanged(t *testing.T) {
	file := writeFile(t, "i.json", `[{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE"},{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE"}]`)
	preview := `{"outcome":"PREVIEW","planHash":"h1","blockingErrors":[],"rows":[` +
		`{"index":0,"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","status":"REPLACE"},` +
		`{"index":1,"entityId":"b","entityType":"MCPTool","kind":"RESOURCE","status":"REPLACE"}]}`
	stored := func(team string) string {
		return listOf(`{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{},"parents":[],"targets":[],"active":true}`,
			`{"entityId":"b","entityType":"MCPTool","kind":"RESOURCE","attributes":{`+team+`},"parents":[],"targets":[],"active":true}`)
	}
	routes := func(list string) map[string][]reply {
		return map[string][]reply{
			"GET /entities/_import/_limits": ok(`{"maxEntities":1000}`),
			"POST /entities/_import":        ok(preview),
			"GET /entities":                 ok(list),
		}
	}

	r := run(t, newFake(t, routes(stored(""))), "authz", "entity", "import", "-f", file)
	if r.err != nil || decodeOut(t, r)["status"] != "unchanged" || !allPreviews(r.mutating()) || len(r.mutating()) != 1 {
		t.Fatalf("rerun: %v %v %s", r.err, r.mutating(), r.out)
	}

	r = run(t, newFake(t, routes(stored(`"team":"x"`))), "authz", "entity", "import", "-f", file)
	if r.code() != clierr.CodeUsage || len(r.mutating()) != 1 {
		t.Fatalf("a changed entity must keep the confirm step: %v %v", r.code(), r.mutating())
	}

	_, plan := planToken(t, newFake(t, routes(stored(`"team":"x"`))), "authz", "entity", "import", "-f", file)
	if items := arr(plan["items"]); len(items) != 1 || !strings.Contains(fmt.Sprint(obj(items[0])["description"]), "REPLACE 1, UNCHANGED 1") {
		t.Fatalf("plan: %v", plan["items"])
	}
}

// Review F3/F6: a key the file sets beyond the six compared fields (source)
// must match the stored value, or the row is not unchanged; displayName is
// not an input field of the server, so it never makes a row changed.
func TestSameEntityComparesEveryWrittenKey(t *testing.T) {
	cur := map[string]any{"entityId": "a", "entityType": "MCPTool", "kind": "RESOURCE", "attributes": map[string]any{},
		"parents": []any{}, "targets": []any{}, "active": true, "source": "gravitee_am", "displayName": "A",
		"id": "x", "createdAt": "t0", "updatedAt": "t1", "environmentId": "DEFAULT"}
	base := func(extra map[string]any) map[string]any {
		w := map[string]any{"entityId": "a", "entityType": "MCPTool", "kind": "RESOURCE"}
		for k, v := range extra {
			w[k] = v
		}

		return w
	}

	for name, c := range map[string]struct {
		want map[string]any
		same bool
	}{
		"only the compared fields":  {base(nil), true},
		"same source":               {base(map[string]any{"source": "gravitee_am"}), true},
		"other source":              {base(map[string]any{"source": "local"}), false},
		"other displayName ignored": {base(map[string]any{"displayName": "B"}), true},
		"server-managed keys":       {base(map[string]any{"id": "y", "createdAt": "t9", "updatedAt": "t9", "environmentId": "E"}), true},
		"unknown extra key":         {base(map[string]any{"note": "n"}), false},
	} {
		if got := authz.SameEntity(c.want, cur); got != c.same {
			t.Errorf("%s: SameEntity = %v, want %v", name, got, c.same)
		}
	}

	file := writeFile(t, "i.json", `[{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","source":"local"}]`)
	fk := newFake(t, map[string][]reply{
		"GET /entities/_import/_limits": ok(`{"maxEntities":1000}`),
		"POST /entities/_import": ok(`{"outcome":"PREVIEW","planHash":"h1","blockingErrors":[],"rows":[` +
			`{"index":0,"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","status":"REPLACE"}]}`),
		"GET /entities": ok(listOf(`{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE","attributes":{},"parents":[],"targets":[],"active":true,"source":"gravitee_am"}`)),
	})

	if r := run(t, fk, "authz", "entity", "import", "-f", file); r.code() != clierr.CodeUsage || len(r.mutating()) != 1 {
		t.Fatalf("a source change must keep the confirm step: %v %v %s", r.code(), r.mutating(), r.out)
	}
}
