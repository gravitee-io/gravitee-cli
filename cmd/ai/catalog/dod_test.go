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

package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/clierr"
)

// Per-leaf DoD classes (05 §4.2) of catalog item get|list|delete, knowledge
// create|delete|fetch-remote|get|list|update and model create|get|list
// (completion r1 session 4). Answer shapes and rules: spikes SB-CAT-1 and
// WP5-R4.

// The document reads: one GET on the escaped id (':' and '.' stay one
// segment, '/' is refused with no call), json == yaml == the server
// document, -o id prints the id, -o table prints key lines, and the HTTP
// errors map to the 05 §7.3 exit codes with an error envelope.
func TestCatalogGetLeavesRouteOutputAndErrors(t *testing.T) {
	for _, c := range []struct{ leaf, coll, kind string }{
		{"item", "items", "model"}, {"model", "models", "model"}, {"knowledge", "knowledge", "knowledge"},
	} {
		const id = "i:1.a"

		body := envelope(id, c.kind, "n")
		route := cat + "/" + c.coll + "/" + id
		args := []string{"catalog", c.leaf, "get", id}
		setup := func() *kt.Fake { return kt.New().On("GET", route, kt.OK(body)) }

		j := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "json")...)
		y := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "yaml")...)

		var fromJSON, fromYAML, want any
		if j.Err != nil || y.Err != nil || json.Unmarshal([]byte(j.Out), &fromJSON) != nil || yaml.Unmarshal([]byte(y.Out), &fromYAML) != nil {
			t.Fatalf("%s get: json %v, yaml %v", c.leaf, j.Err, y.Err)
		}

		_ = json.Unmarshal([]byte(body), &want)
		jb, _ := json.Marshal(fromJSON)
		yb, _ := json.Marshal(fromYAML)
		wb, _ := json.Marshal(want)

		if string(jb) != string(yb) || string(jb) != string(wb) {
			t.Fatalf("%s get: json, yaml and the server document differ\n%s\n%s\n%s", c.leaf, jb, yb, wb)
		}

		if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "id")...); res.Err != nil || strings.TrimSpace(res.Out) != id {
			t.Fatalf("%s get -o id: %v %q", c.leaf, res.Err, res.Out)
		}

		if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "table")...); res.Err != nil || !strings.Contains(res.Out, ": ") {
			t.Fatalf("%s get -o table: %v %q", c.leaf, res.Err, res.Out)
		}

		fk := setup()
		if res := kt.Run(t, fk, kt.Opts{}, args...); res.Err != nil || len(fk.Calls()) != 1 {
			t.Fatalf("%s get: %v, calls %v; want one GET", c.leaf, res.Err, fk.Calls())
		}

		fk = kt.New()
		if res := kt.Run(t, fk, kt.Opts{}, "catalog", c.leaf, "get", "a/b"); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("%s get a/b: exit %d, calls %v; want 2 and none", c.leaf, res.Code, fk.Calls())
		}

		for status, code := range map[int]int{400: 7, 401: 3, 403: 4, 404: 5, 409: 6, 500: 9, 503: 9} {
			fk := kt.New().On("GET", route, kt.Status(status, `{"http_status":0,"message":"m"}`))
			if res := kt.Run(t, fk, kt.Opts{}, args...); res.Code != code || !strings.Contains(res.Stderr, `"error"`) {
				t.Fatalf("%s get on HTTP %d: exit %d, want %d", c.leaf, status, res.Code, code)
			}
		}
	}
}

// The lists: the filters reach the route (page base 1), bad paging exits 2
// with no call, and json/yaml/id/table all print the page.
func TestCatalogListLeavesRoutesFiltersAndFormats(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"catalog", "item", "list", "--kind", "knowledge", "--q", "run", "--source", "s-1", "--source-kind", "mcp.server", "--page", "2", "--per-page", "5"},
			"GET " + cat + "/items?kind=knowledge&page=2&perPage=5&q=run&sourceId=s-1&sourceKind=mcp.server"},
		{[]string{"catalog", "knowledge", "list", "--q", "run", "--type", "text"}, "GET " + cat + "/knowledge?page=1&perPage=10&q=run&type=text"},
		{[]string{"catalog", "model", "list", "--q", "gpt"}, "GET " + cat + "/models?page=1&perPage=10&q=gpt"},
	} {
		fk := kt.New().On("GET", `.*`, kt.OK(page(envelope("i1", "knowledge", "a"), envelope("i2", "knowledge", "b"))))
		if res := kt.Run(t, fk, kt.Opts{}, c.args...); res.Err != nil {
			t.Fatal(res.Err)
		}

		kt.WantCalls(t, fk, c.want)

		for _, bad := range [][]string{{"--page", "0"}, {"--per-page", "0"}} {
			fk := kt.New()
			if res := kt.Run(t, fk, kt.Opts{}, append(c.args[:3:3], bad...)...); res.Code != 2 || len(fk.Calls()) != 0 {
				t.Fatalf("%v %v: exit %d, calls %v", c.args[:3], bad, res.Code, fk.Calls())
			}
		}

		setup := func() *kt.Fake {
			return kt.New().On("GET", `.*`, kt.OK(page(envelope("i1", "knowledge", "a"), envelope("i2", "knowledge", "b"))))
		}

		y := kt.Run(t, setup(), kt.Opts{}, append(c.args[:3:3], "-o", "yaml")...)

		var doc map[string]any
		if y.Err != nil || yaml.Unmarshal([]byte(y.Out), &doc) != nil {
			t.Fatalf("%v -o yaml: %v", c.args[:3], y.Err)
		}

		if data, _ := doc["data"].([]any); len(data) != 2 {
			t.Fatalf("%v -o yaml: %d items", c.args[:3], len(data))
		}

		if res := kt.Run(t, setup(), kt.Opts{}, append(c.args[:3:3], "-o", "id")...); res.Err != nil || res.Out != "i1\ni2\n" {
			t.Fatalf("%v -o id: %v %q", c.args[:3], res.Err, res.Out)
		}

		if res := kt.Run(t, setup(), kt.Opts{}, append(c.args[:3:3], "-o", "table")...); res.Err != nil || !strings.Contains(res.Out, "i2") {
			t.Fatalf("%v -o table: %v %q", c.args[:3], res.Err, res.Out)
		}
	}
}

// create looks the server's unique key up first (WP5-R4): a model's
// queryName (a taken one is a 500) and a knowledge entry's name (409),
// environment-wide and in any case. The holder that matches the request is
// "exists" with nothing sent; any other holder exits 6 with nothing sent;
// a substring hit is no holder; a failing lookup sends nothing.
func TestCreateLooksTheUniqueKeyUpFirst(t *testing.T) {
	modelDef := writeFile(t, "def.yaml", "name: m\nqueryName: q\nprovider: example\n")
	knowledge := writeFile(t, "k.yaml", "sourceId: s-1\ndefinition:\n  name: k\n  type: text\n  content: c\n")

	model := func(id, q string, cw int) string {
		name := "m"
		if cw == 9 {
			name = "another"
		}

		return kt.Sprintf(`{"id":%q,"kind":"model","sourceId":"s-1","definition":{"name":%q,"queryName":%q,"provider":"example","contextWindow":%d,"origin":"MANUAL"}}`, id, name, q, cw)
	}
	entry := func(id, name, content string) string {
		return kt.Sprintf(`{"id":%q,"kind":"knowledge","sourceId":"s-1","definition":{"name":%q,"type":"text","content":%q}}`, id, name, content)
	}

	modelArgs := []string{"catalog", "model", "create", "--source", "s-1", "--definition-file", modelDef}
	knowledgeArgs := []string{"catalog", "knowledge", "create", "-f", knowledge}

	for _, c := range []struct {
		name, coll, holder, stored string
		args                       []string
		code                       int
		status                     string
		posted                     bool
	}{
		{"model holder equal", "models", model("h1", "q", 0), model("h1", "q", 0), modelArgs, 0, "exists", false},
		{"model holder differs", "models", model("h1", "q", 9), model("h1", "q", 9), modelArgs, 6, "", false},
		{"model holder in other case", "models", model("h1", "Q", 0), model("h1", "Q", 0), modelArgs, 6, "", false},
		{"model substring only", "models", model("h1", "qq", 0), "", modelArgs, 0, "created", true},
		{"knowledge holder equal", "knowledge", entry("h1", "k", "c"), entry("h1", "k", "c"), knowledgeArgs, 0, "exists", false},
		{"knowledge holder differs", "knowledge", entry("h1", "k", "other"), entry("h1", "k", "other"), knowledgeArgs, 6, "", false},
		{"knowledge holder in other case", "knowledge", entry("h1", "K", "c"), entry("h1", "K", "c"), knowledgeArgs, 6, "", false},
	} {
		fk := kt.New().On("GET", cat+"/"+c.coll+`\?.*`, kt.OK(page(c.holder))).
			On("GET", cat+"/"+c.coll+"/h1", kt.OK(c.stored)).
			On("POST", cat+"/"+c.coll, kt.OK(`{"id":"n1"}`)).
			On("GET", cat+"/"+c.coll+"/n1", kt.OK(entry("n1", "k", "c")))

		var res kt.Result
		if c.posted {
			res = kt.Run(t, fk, kt.Opts{}, append(c.args, "--confirm", kt.Token(t, fk, kt.Opts{}, c.args...))...)
		} else {
			res = kt.Run(t, fk, kt.Opts{}, c.args...)
		}

		if res.Code != c.code || (len(fk.Mutating()) > 0) != c.posted {
			t.Fatalf("%s: exit %d, mutating %v; want exit %d, posted %t", c.name, res.Code, fk.Mutating(), c.code, c.posted)
		}

		if !strings.Contains(fk.Calls()[0], "q=") {
			t.Fatalf("%s: the first call is not the key lookup: %v", c.name, fk.Calls())
		}

		if c.status != "" && kt.Doc(t, res.Out)["status"] != c.status {
			t.Fatalf("%s: status %v, want %s", c.name, kt.Doc(t, res.Out)["status"], c.status)
		}

		if c.code == 6 {
			ce := clierr.Classify(res.Err)
			if d, _ := ce.Details.(map[string]any); d["id"] != "h1" || !strings.Contains(ce.Hint, "update h1") {
				t.Fatalf("%s: details %v, hint %q", c.name, ce.Details, ce.Hint)
			}
		}

		// The dry run of an existing object plans nothing either.
		fk = kt.New().On("GET", cat+"/"+c.coll+`\?.*`, kt.OK(page(c.holder))).On("GET", cat+"/"+c.coll+"/h1", kt.OK(c.stored))
		if res := kt.Run(t, fk, kt.Opts{}, append(c.args, "--dry-run")...); !c.posted && (res.Code != c.code || len(fk.Mutating()) != 0) {
			t.Fatalf("%s --dry-run: exit %d, mutating %v", c.name, res.Code, fk.Mutating())
		}
	}

	// A lookup that fails sends nothing; a model without queryName has no key.
	fk := kt.New().On("GET", cat+`/models\?.*`, kt.Status(500, `{"http_status":500,"message":"boom"}`))
	if res := kt.Run(t, fk, kt.Opts{}, modelArgs...); res.Code != 9 || len(fk.Mutating()) != 0 {
		t.Fatalf("failing lookup: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	noKey := writeFile(t, "nokey.yaml", "name: m\nprovider: example\n")
	fk = kt.New().On("POST", cat+"/models", kt.OK(`{"id":"n1"}`)).On("GET", cat+"/models/n1", kt.OK(model("n1", "", 0)))

	args := []string{"catalog", "model", "create", "--source", "s-1", "--definition-file", noKey}
	if res := kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...); res.Err != nil || strings.Contains(strings.Join(fk.Calls(), " "), "q=") {
		t.Fatalf("model without queryName: %v, calls %v", res.Err, fk.Calls())
	}
}

// item delete of an agent with an identity is refused before any write
// (the agent's own delete is refused by the server; PG-WP5-1); an unbound
// agent and the other kinds are deleted, and only agents read an identity.
func TestItemDeleteRefusesAnAgentWithAnIdentity(t *testing.T) {
	agent := `{"id":"a1","kind":"agent","sourceId":"s-1","definition":{"name":"bot"}}`

	for _, args := range [][]string{
		{"catalog", "item", "delete", "a1"}, {"catalog", "item", "delete", "a1", "--dry-run"},
		{"catalog", "item", "delete", "a1", "--confirm", "forged"},
	} {
		fk := kt.New().On("GET", cat+"/items/a1", kt.OK(agent)).On("GET", cat+"/agents/a1/identity", kt.OK(`{"source":"ACCESS_MANAGEMENT","clientId":"c"}`))

		res := kt.Run(t, fk, kt.Opts{}, args...)
		if res.Code != 6 || len(fk.Mutating()) != 0 || !strings.Contains(clierr.Classify(res.Err).Hint, "identity unlink a1") {
			t.Fatalf("%v: exit %d, mutating %v", args, res.Code, fk.Mutating())
		}
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "item delete of an unbound agent", Dangerous: true, Args: []string{"catalog", "item", "delete", "a1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+"/items/a1", kt.OK(agent), kt.Status(404, `{}`)).
				On("GET", cat+"/agents/a1/identity", kt.NoContent()).On("DELETE", cat+"/items/a1", kt.NoContent())
		},
		WantMutating: []string{"DELETE " + cat + "/items/a1"}, WantStatus: "deleted",
	})

	fk := kt.New().On("GET", cat+"/items/i1", kt.OK(envelope("i1", "model", "m")))
	kt.Run(t, fk, kt.Opts{}, "catalog", "item", "delete", "i1", "--dry-run")

	if strings.Contains(strings.Join(fk.Calls(), " "), "identity") {
		t.Fatalf("a model item read an identity: %v", fk.Calls())
	}
}

func TestKnowledgeUpdateFlow(t *testing.T) {
	patch := writeFile(t, "p.yaml", "definition:\n  content: new\n")
	kt.CheckFlow(t, kt.Flow{
		Name: "knowledge update", Args: []string{"catalog", "knowledge", "update", "k-1", "-f", patch},
		Setup: func() *kt.Fake {
			updated := strings.Replace(envelope("k-1", "knowledge", "k"), `"content":"c"`, `"content":"new"`, 1)

			return kt.New().On("GET", cat+"/knowledge/k-1", kt.OK(envelope("k-1", "knowledge", "k")), kt.OK(updated)).On("PUT", cat+"/knowledge/k-1", kt.OK(`{}`))
		},
		WantMutating: []string{"PUT " + cat + "/knowledge/k-1"}, WantStatus: "updated",
	})
}

// A delete of an absent object is exit 5 from its plan read, with nothing
// sent; the server's refusal of a planned write maps to 05 §7.3 after
// exactly one write.
func TestCatalogDeleteAbsentAndServerRefusals(t *testing.T) {
	for _, leaf := range []struct{ group, coll string }{{"item", "items"}, {"model", "models"}, {"knowledge", "knowledge"}} {
		fk := kt.New().On("GET", cat+"/"+leaf.coll+"/x1", kt.Status(404, `{"http_status":404,"message":"not found"}`))
		if res := kt.Run(t, fk, kt.Opts{}, "catalog", leaf.group, "delete", "x1", "--dry-run"); res.Code != 5 || len(fk.Mutating()) != 0 {
			t.Fatalf("%s delete of an absent id: exit %d, mutating %v", leaf.group, res.Code, fk.Mutating())
		}
	}

	patch := writeFile(t, "p.yaml", "definition:\n  content: new\n")
	modelDef := writeFile(t, "def.yaml", "name: m\nqueryName: q\nprovider: example\n")
	knowledge := writeFile(t, "k.yaml", "sourceId: s-1\ndefinition:\n  name: k\n  type: text\n  content: c\n")

	for _, c := range []struct {
		name, method, route string
		status, code        int
		args                []string
	}{
		{"model create 500 (taken queryName raced)", "POST", "/models", 500, 9, []string{"catalog", "model", "create", "--source", "s-1", "--definition-file", modelDef}},
		{"knowledge create 409", "POST", "/knowledge", 409, 6, []string{"catalog", "knowledge", "create", "-f", knowledge}},
		{"knowledge create 400", "POST", "/knowledge", 400, 7, []string{"catalog", "knowledge", "create", "-f", knowledge}},
		{"knowledge update 404", "PUT", "/knowledge/k-1", 404, 5, []string{"catalog", "knowledge", "update", "k-1", "-f", patch}},
		{"model delete 409 in use", "DELETE", "/models/m-1", 409, 6, []string{"catalog", "model", "delete", "m-1"}},
		{"item delete 409 in use", "DELETE", "/items/m-1", 409, 6, []string{"catalog", "item", "delete", "m-1"}},
		{"knowledge delete 503", "DELETE", "/knowledge/k-1", 503, 9, []string{"catalog", "knowledge", "delete", "k-1"}},
	} {
		fk := kt.New().On("GET", cat+`/(models|knowledge)\?.*`, kt.OK(page())).
			On("GET", cat+`/(models|knowledge|items)/[^/?]+`, kt.OK(envelope("k-1", "knowledge", "k"))).
			On(c.method, cat+c.route, kt.Status(c.status, `{"code":"x.y","message":"m"}`))

		res := kt.Run(t, fk, kt.Opts{}, append(c.args, "--confirm", kt.Token(t, fk, kt.Opts{}, c.args...))...)
		if res.Code != c.code || len(fk.Mutating()) != 1 || !strings.Contains(res.Stderr, `"error"`) {
			t.Fatalf("%s: exit %d (want %d), mutating %v", c.name, res.Code, c.code, fk.Mutating())
		}
	}
}
