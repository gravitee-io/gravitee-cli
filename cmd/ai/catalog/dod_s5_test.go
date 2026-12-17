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
	"time"

	"gopkg.in/yaml.v3"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/cmd/ai/catalog"
	"gravitee.io/gctl/internal/clierr"
)

// Per-leaf DoD classes (05 §4.2) of catalog model delete|update, price-list
// list, skill delete|get|list and source create|delete|discover|get|list|sync
// (completion r1 session 5). Live shapes: spikes WP5-R5.

// source get and skill get: one GET on the escaped id, json == yaml == the
// server document, -o id / table, '/' refused with no call, HTTP errors to
// 05 §7.3 with an envelope.
func TestS5GetLeavesRouteOutputAndErrors(t *testing.T) {
	for _, c := range []struct{ leaf, coll, body string }{
		{"source", "sources", `{"id":"i:1.a","sourceKind":"mcp.server","definition":{"type":"mcp-gateway","name":"n"}}`},
		{"skill", "skills", `{"id":"i:1.a","kind":"skill","sourceId":"s-1","definition":{"name":"n","content":"c","packageRef":"p"}}`},
	} {
		const id = "i:1.a"

		route := cat + "/" + c.coll + "/" + id
		args := []string{"catalog", c.leaf, "get", id}
		setup := func() *kt.Fake { return kt.New().On("GET", route, kt.OK(c.body)) }

		j := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "json")...)
		y := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "yaml")...)

		var fromJSON, fromYAML, want any
		if j.Err != nil || y.Err != nil || json.Unmarshal([]byte(j.Out), &fromJSON) != nil || yaml.Unmarshal([]byte(y.Out), &fromYAML) != nil {
			t.Fatalf("%s get: json %v, yaml %v", c.leaf, j.Err, y.Err)
		}

		_ = json.Unmarshal([]byte(c.body), &want)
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

// source list (--kind, --q) and skill list (--q): the filters reach the
// route, bad paging exits 2 with no call, yaml/id/table print the page.
// price-list list is a bare array: one GET, every format prints it.
func TestS5ListLeavesRoutesFiltersAndFormats(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"catalog", "source", "list", "--kind", "agent.provider.", "--q", "Run", "--page", "2", "--per-page", "5"},
			"GET " + sources + "?page=2&perPage=5&q=Run&sourceKind=agent.provider."},
		{[]string{"catalog", "skill", "list", "--q", "review"}, "GET " + cat + "/skills?page=1&perPage=10&q=review"},
		{[]string{"catalog", "skill", "list"}, "GET " + cat + "/skills?page=1&perPage=10"},
	} {
		setup := func() *kt.Fake {
			return kt.New().On("GET", `.*`, kt.OK(page(envelope("i1", "skill", "a"), envelope("i2", "skill", "b"))))
		}

		fk := setup()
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

		checkListFormats(t, setup, c.args[:3])
	}

	priceLists := `[{"id":"pl-1","name":"One","models":[{"id":"m"}]},{"id":"pl-2","name":"Two","models":[]}]`
	setup := func() *kt.Fake { return kt.New().On("GET", cat+"/model-price-lists", kt.OK(priceLists)) }

	fk := setup()
	if res := kt.Run(t, fk, kt.Opts{}, "catalog", "price-list", "list"); res.Err != nil {
		t.Fatal(res.Err)
	}

	kt.WantCalls(t, fk, "GET "+cat+"/model-price-lists")
	checkListFormats(t, setup, []string{"catalog", "price-list", "list"})
}

func checkListFormats(t *testing.T, setup func() *kt.Fake, args []string) {
	t.Helper()

	y := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "yaml")...)

	var doc map[string]any
	if y.Err != nil || yaml.Unmarshal([]byte(y.Out), &doc) != nil {
		t.Fatalf("%v -o yaml: %v", args, y.Err)
	}

	data, _ := doc["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("%v -o yaml: %d items", args, len(data))
	}

	first, _ := data[0].(map[string]any)
	id1, _ := first["id"].(string)

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "id")...); res.Err != nil || !strings.HasPrefix(res.Out, id1+"\n") || strings.Count(res.Out, "\n") != 2 {
		t.Fatalf("%v -o id: %v %q", args, res.Err, res.Out)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "table")...); res.Err != nil || !strings.Contains(res.Out, id1) {
		t.Fatalf("%v -o table: %v %q", args, res.Err, res.Out)
	}
}

// source create looks the name up first: the source of the asked kind and
// name that holds every requested definition field (a stored mask matches
// any value; an agent-provider configuration compares decoded) is "exists"
// with nothing sent, also on --dry-run; any other definition exits 6 with
// nothing sent and the differing fields in details; the manual singleton
// always matches.
func TestSourceCreateExistsOnlyWhenTheDefinitionMatches(t *testing.T) {
	stored := `{"id":"s-9","sourceKind":"agent.provider.google-agent","definition":{"type":"agent-provider","name":"gp",
		"providerId":"google-agent","configuration":"{\"authentication\":{\"type\":\"SERVICE_ACCOUNT_KEY\",\"serviceAccountKey\":\"********\"},\"projectId\":\"p1\"}"}}`
	setup := func() *kt.Fake { return kt.New().On("GET", sources+`\?.*`, kt.OK(page(stored))) }

	def := func(project string) string {
		return writeFile(t, "def.yaml", "type: agent-provider\nname: gp\nproviderId: google-agent\n"+
			`configuration: '{"projectId":"`+project+`","authentication":{"type":"SERVICE_ACCOUNT_KEY","serviceAccountKey":"{\"type\":\"service_account\"}"}}'`+"\n")
	}

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := setup()

		res := run(t, fk, append([]string{"catalog", "source", "create", "--kind", "agent.provider.google-agent", "--definition-file", def("p1")}, extra...)...)
		doc := kt.Doc(t, res.Out)
		items, _ := doc["items"].([]any)
		ok := doc["status"] == "exists" && doc["id"] == "s-9"

		if extra != nil {
			ok = doc["kind"] == "Plan" && len(items) == 0
		}

		if res.Err != nil || !ok || len(fk.Mutating()) != 0 {
			t.Fatalf("same definition %v: %v %s, mutating %v", extra, res.Err, res.Out, fk.Mutating())
		}
	}

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := setup()

		res := run(t, fk, append([]string{"catalog", "source", "create", "--kind", "agent.provider.google-agent", "--definition-file", def("p2")}, extra...)...)
		e := clierr.Classify(res.Err)

		details, _ := e.Details.(map[string]any)
		differs, _ := details["differs"].([]string)
		if res.Code != 6 || len(fk.Mutating()) != 0 || len(differs) != 1 || differs[0] != "configuration" || !strings.Contains(e.Hint, "source update s-9") {
			t.Fatalf("other definition %v: exit %d, details %v, mutating %v", extra, res.Code, e.Details, fk.Mutating())
		}
	}

	manual := writeFile(t, "m.yaml", "type: manual\nname: anything\n")
	fk := kt.New().On("GET", sources+`\?.*`, kt.OK(page(sourceJSON("manual", "Manual", "2026-01-01T00:00:00Z"))))

	if res := run(t, fk, "catalog", "source", "create", "--kind", "manual", "--definition-file", manual); kt.Doc(t, res.Out)["status"] != "exists" || len(fk.Mutating()) != 0 {
		t.Fatalf("manual singleton: %s, mutating %v", res.Out, fk.Mutating())
	}
}

// sync reads the source and refuses a source that is not an agent-provider
// source with nothing sent; --wait reads the run's outcome (aim 6.0.0 has no
// "status" key): a FAILED run is status "failed" with runStatus and the
// failure message, exit 0; a run still RUNNING at --timeout exits 9.
func TestSourceSyncOutcomeAndKind(t *testing.T) {
	defer catalog.SetPollInterval(time.Millisecond)()

	for _, kind := range []string{"mcp.server", "llm.provider.openai", "manual"} {
		fk := kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON(kind, "x", "2026-01-01T00:00:00Z")))
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			if res := run(t, fk, append([]string{"catalog", "source", "sync", "s-1"}, extra...)...); res.Code != 2 || len(fk.Mutating()) != 0 {
				t.Fatalf("sync of a %s source %v: exit %d, mutating %v", kind, extra, res.Code, fk.Mutating())
			}
		}
	}

	failed := `{"id":"r-1","outcome":"FAILED","trigger":"Manual","failureMessage":"Agent provider could not be initialised"}`
	setup := func(runs ...kt.Resp) *kt.Fake {
		return kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("agent.provider.google-agent", "g", "2026-01-01T00:00:00Z"))).
			On("POST", sources+"/s-1/_sync", kt.Resp{Status: 202, Body: `{"runId":"r-1"}`}).
			On("GET", sources+"/s-1/sync-runs/r-1", runs...)
	}

	fk := setup(kt.OK(`{"id":"r-1","outcome":"RUNNING"}`), kt.OK(failed))
	args := []string{"catalog", "source", "sync", "s-1", "--wait", "--timeout", "2s"}

	res := run(t, fk, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...)
	if res.Err != nil || kt.Doc(t, res.Out)["status"] != "failed" || kt.Doc(t, res.Out)["runStatus"] != "FAILED" ||
		!strings.Contains(res.Out, "could not be initialised") {
		t.Fatalf("sync --wait of a failing run: %v %s", res.Err, res.Out)
	}

	fk = setup(kt.OK(`{"id":"r-1","outcome":"RUNNING"}`))
	if res := run(t, fk, "catalog", "source", "sync", "s-1", "--wait", "--timeout", "20ms"); res.Code != 9 || len(fk.Mutating()) != 1 {
		t.Fatalf("sync --wait past the timeout: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	fk = setup()
	if res := run(t, fk, "catalog", "source", "sync", "s-1"); res.Err != nil || kt.Doc(t, res.Out)["status"] != "sync-started" || kt.Doc(t, res.Out)["runId"] != "r-1" {
		t.Fatalf("sync without --wait: %v %s", res.Err, res.Out)
	}
}

// A delete of an absent source or skill is exit 5 from its plan read with
// nothing sent; the server's refusal of a planned write maps to 05 §7.3
// after exactly one write.
func TestS5AbsentAndServerRefusals(t *testing.T) {
	for _, leaf := range []struct{ group, coll string }{{"source", "sources"}, {"skill", "skills"}} {
		fk := kt.New().On("GET", cat+"/"+leaf.coll+"/x1", kt.Status(404, `{"http_status":404,"message":"not found"}`))
		if res := kt.Run(t, fk, kt.Opts{}, "catalog", leaf.group, "delete", "x1", "--dry-run"); res.Code != 5 || len(fk.Mutating()) != 0 {
			t.Fatalf("%s delete of an absent id: exit %d, mutating %v", leaf.group, res.Code, fk.Mutating())
		}
	}

	patch := writeFile(t, "p.yaml", "definition:\n  contextWindow: 2000\n")
	def := writeFile(t, "d.yaml", "type: mcp-gateway\nname: new\n")
	disc := writeFile(t, "disc.yaml", "endpoint: http://localhost:1/mcp\ntransport: http\n")
	agentSource := sourceJSON("agent.provider.google-agent", "g", "2026-01-01T00:00:00Z")

	for _, c := range []struct {
		name, method, route string
		status, code        int
		args                []string
	}{
		{"model update 404 (deleted meanwhile)", "PUT", "/models/m-1", 404, 5, []string{"catalog", "model", "update", "m-1", "-f", patch}},
		{"model update 400", "PUT", "/models/m-1", 400, 7, []string{"catalog", "model", "update", "m-1", "-f", patch}},
		{"skill delete 404 (deleted meanwhile)", "DELETE", "/skills/k-1", 404, 5, []string{"catalog", "skill", "delete", "k-1"}},
		{"source delete 409 (a job runs)", "DELETE", "/sources/s-1", 409, 6, []string{"catalog", "source", "delete", "s-1"}},
		{"source create 400", "POST", "/sources", 400, 7, []string{"catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def}},
		{"source sync 409 source.job-running", "POST", "/sources/s-1/_sync", 409, 6, []string{"catalog", "source", "sync", "s-1"}},
		{"source sync 503 (node stopping)", "POST", "/sources/s-1/_sync", 503, 9, []string{"catalog", "source", "sync", "s-1"}},
		{"source discover 400 discover.failed", "POST", "/sources/_discover", 400, 7, []string{"catalog", "source", "discover", "-f", disc}},
	} {
		fk := kt.New().On("GET", sources+`\?.*`, kt.OK(page())).On("GET", kt.AIM+`/catalog/agents\?.*`, kt.OK(page())).
			On("GET", sources+"/s-1", kt.OK(agentSource)).
			On("GET", cat+`/(models|skills)/[^/?]+`, kt.OK(envelope("m-1", "model", "m"))).
			On(c.method, cat+c.route, kt.Status(c.status, `{"code":"x.y","message":"m"}`))

		res := kt.Run(t, fk, kt.Opts{}, append(c.args, "--confirm", kt.Token(t, fk, kt.Opts{}, c.args...))...)
		if res.Code != c.code || len(fk.Mutating()) != 1 || !strings.Contains(res.Stderr, `"error"`) {
			t.Fatalf("%s: exit %d (want %d), mutating %v", c.name, res.Code, c.code, fk.Mutating())
		}
	}
}
