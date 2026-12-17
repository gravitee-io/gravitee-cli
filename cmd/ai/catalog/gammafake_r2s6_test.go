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
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// TestCatalogR2S6AgainstGammafake drives this session's rules over a real
// HTTP client against gammafake, which follows the live 4.14.3 answers
// (WP5-R13): one queryName on two LLM provider sources is two models; the
// same queryName in another case on one source is refused before any
// write, on create and on update; a move to another source needs a token
// and reads back; add-models refuses an empty document on the client and a
// re-run lists one model.query_name_taken per model; import-models of an
// unknown candidate is exit 5 after the import, of a held one prints the
// server's answer.
func TestCatalogR2S6AgainstGammafake(t *testing.T) { //nolint:cyclop,funlen // one scenario, step by step
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})
	writes := func() int { return len(srv.MutatingRequests()) }

	src := func(kind, name string) string {
		return confirmed(t, c, "created", "catalog", "source", "create", "--kind", kind,
			"--definition-file", writeFile(t, name+".yaml", "type: llm-provider\nname: "+name+"\n"))
	}

	a, b := src("llm.provider.custom", "fake-r2s6-a"), src("llm.provider.custom", "fake-r2s6-b")

	model := func(sid, q string) string {
		return confirmed(t, c, "created", "catalog", "model", "create", "--source", sid,
			"--definition-file", writeFile(t, "m.yaml", "name: "+q+"\nqueryName: "+q+"\nprovider: custom\n"))
	}

	model(a, "q1")
	q1b := model(b, "q1") // another source with a slug: not a clash
	q2b := model(b, "q2")

	refused := func(what string, code int, args ...string) {
		t.Helper()

		before := writes()
		if res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", "forged")...); res.Code != code || writes() != before {
			t.Fatalf("%s: exit %d, %d write(s)", what, res.Code, writes()-before)
		}
	}

	refused("create in another case", 6, "catalog", "model", "create", "--source", b,
		"--definition-file", writeFile(t, "c.yaml", "name: x\nqueryName: Q2\nprovider: custom\n"))
	refused("update to a taken queryName in another case", 6, "catalog", "model", "update", q2b,
		"-f", writeFile(t, "u.yaml", "definition:\n  queryName: Q1\n"))
	refused("move onto a holder", 6, "catalog", "model", "update", q1b, "-f", writeFile(t, "mv.yaml", "sourceId: "+a+"\n"))

	move := []string{"catalog", "model", "update", q2b, "-f", writeFile(t, "move.yaml", "sourceId: "+a+"\n")}
	if res := kt.RunClient(t, c, kt.Opts{}, move...); res.Code != 2 || !strings.Contains(res.Stderr, "confirmation") {
		t.Fatalf("a move without a token: exit %d", res.Code)
	}

	confirmed(t, c, "updated", move...)

	if got := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, "catalog", "model", "get", q2b, "-o", "json").Out); got["sourceId"] != a {
		t.Fatalf("moved model reads back source %v", got["sourceId"])
	}

	// add-models
	refused("add-models of nothing", 2, "catalog", "source", "add-models", a, "-f", writeFile(t, "e.yaml", "models: []\n"))

	addArgs := []string{"catalog", "source", "add-models", a, "-f", writeFile(t, "add.yaml", "models:\n- {name: k1, queryName: k1}\n- {name: k2, queryName: k2}\n")}
	for i, want := range []string{"2 0", "0 2"} {
		doc := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, append(addArgs, "--confirm", kt.TokenClient(t, c, kt.Opts{}, addArgs...), "-o", "json")...).Out)
		created, _ := doc["created"].([]any)
		errs, _ := doc["errors"].([]any)

		if got := kt.Sprintf("%d %d", len(created), len(errs)); got != want {
			t.Fatalf("add-models run %d: created/errors %s, want %s", i+1, got, want)
		}
	}

	// import-models
	tmpl := src("llm.provider.openai", "fake-r2s6-oai")
	known := gammafake.WP5TemplateCandidates[0]

	imp := []string{"catalog", "source", "import-models", tmpl, "--candidate", known + ",not-offered"}

	before := writes()

	res := kt.RunClient(t, c, kt.Opts{}, append(imp, "--confirm", kt.TokenClient(t, c, kt.Opts{}, imp...))...)
	if d, _ := clierr.Classify(res.Err).Details.(map[string]any); res.Code != 5 || writes() != before+1 || kt.Sprintf("%v", d["imported"]) != "1" {
		t.Fatalf("import with an unknown candidate: exit %d, %d write(s), details %v", res.Code, writes()-before, d)
	}

	again := []string{"catalog", "source", "import-models", tmpl, "--candidate", known}
	if doc := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, append(again, "--confirm", kt.TokenClient(t, c, kt.Opts{}, again...), "-o", "json")...).Out); doc["imported"] != float64(0) || doc["skipped"] != float64(1) {
		t.Fatalf("import again: %v", doc)
	}

	confirmed(t, c, "deleted", "catalog", "source", "delete", tmpl)

	for _, r := range srv.Requests() {
		if !r.HasAuth {
			t.Fatalf("%s was sent without the bearer", r)
		}
	}
}
