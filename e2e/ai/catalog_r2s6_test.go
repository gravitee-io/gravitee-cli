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
//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// K5b.17 (completion r2 session 6, spike WP5-R13), on run-owned objects:
//   - the model queryName rule follows the server's slug: one queryName on
//     two LLM provider sources (and on an MCP source) is three models; the
//     same queryName in another case on one source is exit 6 with 0
//     non-GET (the server: 409 model.slug_taken, or a 500 on a source
//     without a slug), dry run too;
//   - model update refuses a queryName the source holds in another case
//     (the PUT would store it, PG-WP5-9) with 0 non-GET; a move to another
//     source plans dangerous, needs a token, reads back raw and re-runs
//     unchanged; a contextWindow change plans write;
//   - add-models: an empty document exit 2 with 0 requests; created 2, then a
//     re-run lists 2 model.query_name_taken (exit 0, nothing created); on an
//     MCP source 400 source.not_custom exit 7 after 1 POST;
//   - import-models of a known and an unknown candidate: exit 5 after 1
//     POST (details unknown, imported 1), raw models of the source 1; the
//     known one again prints skipped 1.
func TestK5b17_ModelRulesAndProviderImports(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step (05 §6)
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	own := func(name, body string) string {
		t.Helper()

		src := wp5Run(t, "K5b.17", "catalog", "source", "create", "-f", wp5File(t, name+".yaml", body))
		id := str(src, "id")

		if str(src, "status") != "created" || id == "" || str(src, "name") != p+name {
			t.Fatalf("source create %s: status %q, own name %t; refusing to own it", name, str(src, "status"), str(src, "name") == p+name)
		}

		t.Cleanup(func() { cleanupIfPresent(t, cat+"sources/"+url.PathEscape(id)) })

		return id
	}

	custom := func(name string) string {
		return own(name, "sourceKind: llm.provider.custom\ndefinition:\n  type: llm-provider\n  name: "+p+name+"\n"+
			"  baseUrl: https://example.com/"+name+"\n  format: OPEN_AI_COMPATIBLE\n  authMethod:\n    type: NONE\n")
	}

	a, b := custom("r6a"), custom("r6b")
	m := own("r6m", "sourceKind: mcp.server\ndefinition:\n  type: mcp-gateway\n  name: "+p+"r6m\n")

	model := func(sid, name, q string) string {
		t.Helper()

		def := wp5File(t, name+".yaml", "name: "+p+name+"\nqueryName: "+q+"\nprovider: custom\ncontextWindow: 1000\n")

		out := wp5Run(t, "K5b.17", "catalog", "model", "create", "--source", sid, "--definition-file", def)
		id := str(out, "id")

		if str(out, "status") != "created" || id == "" || str(out, "name") != p+name {
			t.Fatalf("model create %s: status %q, own name %t", name, str(out, "status"), str(out, "name") == p+name)
		}

		t.Cleanup(func() { cleanupIfPresent(t, cat+"models/"+url.PathEscape(id)) })

		return id
	}

	q1 := p + "q1"
	model(a, "ma1", q1)
	mb1 := model(b, "mb1", q1) // before r2 s6 gctl refused this (exit 6); the server takes it
	model(m, "mm1", q1)

	if n := totalCount(t, cat+"models?perPage=1&q="+url.QueryEscape(q1)); n != 3 {
		t.Fatalf("raw models with queryName %s: %d, want 3", q1, n)
	}

	clientRefused := func(what string, exit int, args ...string) {
		t.Helper()

		for _, extra := range [][]string{{"--dry-run"}, nil} {
			before := len(requestsOf(t))
			if code := wp5Code(t, "K5b.17", append(args, extra...)...); code != exit || nonGET(t, before) != 0 {
				t.Fatalf("%s %v: exit %d (want %d), %d non-GET", what, extra, code, exit, nonGET(t, before))
			}
		}
	}

	upper := wp5File(t, "upper.yaml", "name: "+p+"mx\nqueryName: "+strings.ToUpper(q1)+"\nprovider: custom\n")
	clientRefused("create, other case, LLM source", 6, "catalog", "model", "create", "--source", a, "--definition-file", upper)
	clientRefused("create, other case, MCP source", 6, "catalog", "model", "create", "--source", m, "--definition-file", upper)

	mb2 := model(b, "mb2", p+"q2")
	clientRefused("update to a taken queryName in another case", 6, "catalog", "model", "update", mb2,
		"-f", wp5File(t, "u.yaml", "definition:\n  queryName: "+strings.ToUpper(q1)+"\n"))
	clientRefused("move onto a holder", 6, "catalog", "model", "update", mb1, "-f", wp5File(t, "onto.yaml", "sourceId: "+a+"\n"))

	if def, _ := rawJSON(t, cat+"models/"+url.PathEscape(mb2))["definition"].(map[string]any); def["queryName"] != p+"q2" {
		t.Fatalf("the refused update changed the model: %v", def["queryName"])
	}

	move := []string{"catalog", "model", "update", mb2, "-f", wp5File(t, "move.yaml", "sourceId: "+a+"\n")}
	if plan := wp5Run(t, "K5b.17", append(move, "--dry-run")...); plan["tier"] != "dangerous" {
		t.Fatalf("a move plans as %v", plan["tier"])
	}

	before := len(requestsOf(t))
	if code := wp5Code(t, "K5b.17", move...); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("a move without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if up := wp5Confirmed(t, "K5b.17", 0, move...); str(up, "status") != "updated" || str(rawJSON(t, cat+"models/"+url.PathEscape(mb2)), "sourceId") != a {
		t.Fatalf("move: status %q, raw source not read back", str(up, "status"))
	}

	wp5Unchanged(t, "K5b.17", move...)

	cw := []string{"catalog", "model", "update", mb2, "-f", wp5File(t, "cw.yaml", "definition:\n  contextWindow: 2000\n")}
	if plan := wp5Run(t, "K5b.17", append(cw, "--dry-run")...); plan["tier"] != "write" {
		t.Fatalf("a contextWindow change plans as %v", plan["tier"])
	}

	// add-models
	before = len(requestsOf(t))
	if code := wp5Code(t, "K5b.17", "catalog", "source", "add-models", a, "-f", wp5File(t, "none.yaml", "models: []\n")); code != 2 || len(requestsOf(t)) != before {
		t.Fatalf("add-models of nothing: exit %d, %d request(s)", code, len(requestsOf(t))-before)
	}

	add := []string{"catalog", "source", "add-models", a, "-f", wp5File(t, "add.yaml",
		"models:\n- {name: "+p+"k1, queryName: "+p+"k1, provider: custom}\n- {name: "+p+"k2, queryName: "+p+"k2, provider: custom}\n")}
	modelsOf := func(id string) int { return totalCount(t, cat+"models?perPage=1&sourceId="+url.QueryEscape(id)) }
	held := modelsOf(a)

	if created, _ := wp5Confirmed(t, "K5b.17", 0, add...)["created"].([]any); len(created) != 2 || modelsOf(a) != held+2 {
		t.Fatalf("add-models: %d created, %d model(s) read back (was %d)", len(created), modelsOf(a), held)
	}

	again := wp5Run(t, "K5b.17", add...)
	created, _ := again["created"].([]any)
	errs, _ := again["errors"].([]any)

	for _, e := range errs {
		if em, _ := e.(map[string]any); em["code"] != "model.query_name_taken" {
			t.Fatalf("add-models re-run error %v", em["code"])
		}
	}

	if len(created) != 0 || len(errs) != 2 || modelsOf(a) != held+2 {
		t.Fatalf("add-models re-run: %d created, %d error(s), %d model(s)", len(created), len(errs), modelsOf(a))
	}

	onMCP := []string{"catalog", "source", "add-models", m, "-f", wp5File(t, "one.yaml", "models:\n- {name: "+p+"k9, queryName: "+p+"k9}\n")}
	k5b12Refused(t, "source.not_custom", 7, 1, append(onMCP, "--confirm", wp5Token(t, onMCP...))...)

	k5b17Import(t, p, cat, own)
}

// k5b17Import: import-models of a known and an unknown candidate on a run
// template source is exit 5 after one POST with the counts, the known one
// is a model of the source, and importing it again prints skipped 1.
func k5b17Import(t *testing.T, p, cat string, own func(name, body string) string) {
	t.Helper()

	tmpl := own("r6t", "sourceKind: llm.provider.openai\ndefinition:\n  type: llm-provider\n  name: "+p+"r6t\n"+
		"  baseUrl: https://example.com/v1\n  format: OPEN_AI\n  authMethod:\n    type: BEARER\n")

	cands, _ := wp5Confirmed(t, "K5b.17", 0, "catalog", "source", "import-candidates", tmpl)["data"].([]any)
	if len(cands) == 0 {
		t.Fatal("import-candidates: none")
	}

	first, _ := cands[0].(map[string]any)
	known := str(first, "candidateId")

	args := []string{"catalog", "source", "import-models", tmpl, "--candidate", known + "," + p + "not-offered"}
	tok := wp5Token(t, args...)

	before := len(requestsOf(t))
	r := runCLI(t, "K5b.17", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "--confirm", tok, "-o", "json")...)
	assertNoSecretsOnStderr(t, r.Stderr)

	var env struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}

	_ = json.Unmarshal([]byte(r.Stderr), &env)

	unknown, _ := env.Error.Details["unknown"].([]any)
	if r.Code != 5 || nonGET(t, before) != 1 || env.Error.Details["imported"] != float64(1) || len(unknown) != 1 || unknown[0] != p+"not-offered" {
		t.Fatalf("import with an unknown candidate: exit %d, %d non-GET, details %v", r.Code, nonGET(t, before), env.Error.Details)
	}

	if n := totalCount(t, cat+"models?perPage=1&sourceId="+url.QueryEscape(tmpl)); n != 1 {
		t.Fatalf("models of the template source: %d, want 1", n)
	}

	again := wp5Confirmed(t, "K5b.17", 0, "catalog", "source", "import-models", tmpl, "--candidate", known)
	if again["imported"] != float64(0) || again["skipped"] != float64(1) {
		t.Fatalf("import again: imported %v skipped %v", again["imported"], again["skipped"])
	}
}
