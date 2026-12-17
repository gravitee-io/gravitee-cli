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
	"fmt"
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/clierr"
)

// Completion round 2, session 6 (spike WP5-R13): the model queryName rule
// follows the server's slug, model update keeps it and escalates a move to
// another source, add-models refuses what the server refuses whole, and
// import-models reads back the requested candidates.

func r2s6Model(id, source, q, slug string) string {
	return kt.Sprintf(`{"id":%q,"kind":"model","sourceId":%q,"slug":%q,"definition":{"name":"m","queryName":%q,"provider":"custom"}}`,
		id, source, slug, q)
}

// r2s6Source is source s-1 with the given slug ("" = none).
func r2s6Source(slug string) string {
	return kt.Sprintf(`{"id":"s-1","sourceKind":"llm.provider.custom","definition":{"type":"llm-provider","name":"p","slug":%q}}`, slug)
}

// A model create looks the queryName up and is blocked by a holder only
// where the server would refuse it: the same source (any case), or another
// source when neither has a slug (WP5-R13).
func TestModelCreateKeyFollowsTheSlug(t *testing.T) {
	modelDef := writeFile(t, "model.yaml", "name: m\nqueryName: q\nprovider: custom\n")
	args := []string{"catalog", "model", "create", "--source", "s-1", "--definition-file", modelDef}

	for _, c := range []struct {
		name, holder, target string
		posted, readSource   bool
	}{
		{"same source, other case", r2s6Model("h1", "s-1", "Q", "p.q"), r2s6Source("p"), false, false},
		{"other source with a slug", r2s6Model("h1", "s-2", "q", "other.q"), r2s6Source("p"), true, false},
		{"both sources without a slug", r2s6Model("h1", "s-2", "q", "q"), r2s6Source(""), false, true},
		{"holder without a slug, target with one", r2s6Model("h1", "s-2", "q", "q"), r2s6Source("p"), true, true},
	} {
		fk := kt.New().On("GET", cat+`/models\?.*`, kt.OK(page(c.holder))).
			On("GET", cat+"/models/h1", kt.OK(c.holder)).On("GET", sources+"/s-1", kt.OK(c.target)).
			On("POST", cat+"/models", kt.OK(`{"id":"n1"}`)).On("GET", cat+"/models/n1", kt.OK(r2s6Model("n1", "s-1", "q", "p.q")))

		var res kt.Result
		if c.posted {
			res = kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...)
		} else {
			res = kt.Run(t, fk, kt.Opts{}, args...)
		}

		readSource := strings.Contains(strings.Join(fk.Calls(), " "), sources+"/s-1")
		if (len(fk.Mutating()) > 0) != c.posted || readSource != c.readSource || (!c.posted && res.Code != 6) {
			t.Fatalf("%s: exit %d, mutating %v, read the source %t", c.name, res.Code, fk.Mutating(), readSource)
		}
	}

	// A failing read of the target source sends nothing.
	fk := kt.New().On("GET", cat+`/models\?.*`, kt.OK(page(r2s6Model("h1", "s-2", "q", "q")))).
		On("GET", sources+"/s-1", kt.Status(503, `{"message":"down"}`))
	if res := run(t, fk, args...); res.Code != 9 || len(fk.Mutating()) != 0 {
		t.Fatalf("failing source read: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

// model update refuses a queryName the target source holds (any case),
// before the PUT and on --dry-run; a rename that no other model of the
// target holds, and an update that changes neither the queryName nor the
// source, list nothing.
func TestModelUpdateKeepsTheQueryNameRule(t *testing.T) {
	current := r2s6Model("mm", "s-1", "q", "p.q")

	for _, c := range []struct {
		name, patch, holder string
		code                int
	}{
		{"other case on the same source", "definition:\n  queryName: TAKEN\n", r2s6Model("h1", "s-1", "taken", "p.taken"), 6},
		{"exact on the same source", "definition:\n  queryName: taken\n", r2s6Model("h1", "s-1", "taken", "p.taken"), 6},
		{"moved onto a holder", "sourceId: s-2\n", r2s6Model("h1", "s-2", "q", "o.q"), 6},
	} {
		patch := writeFile(t, "p.yaml", c.patch)

		for _, extra := range [][]string{nil, {"--dry-run"}, {"--confirm", "forged"}} {
			fk := kt.New().On("GET", cat+"/models/mm", kt.OK(current)).On("GET", cat+`/models\?.*`, kt.OK(page(current, c.holder)))

			res := run(t, fk, append([]string{"catalog", "model", "update", "mm", "-f", patch}, extra...)...)
			if res.Code != c.code || len(fk.Mutating()) != 0 {
				t.Fatalf("%s %v: exit %d, mutating %v", c.name, extra, res.Code, fk.Mutating())
			}

			if d, _ := clierr.Classify(res.Err).Details.(map[string]any); d["id"] != "h1" {
				t.Fatalf("%s: details %v", c.name, clierr.Classify(res.Err).Details)
			}
		}
	}

	// The model itself, a substring and another source's holder with a slug
	// do not block a rename.
	renamed := strings.Replace(current, `"queryName":"q"`, `"queryName":"q2"`, 1)
	kt.CheckFlow(t, kt.Flow{
		Name: "model update rename", Args: []string{"catalog", "model", "update", "mm", "-f", writeFile(t, "r.yaml", "definition:\n  queryName: q2\n")},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+"/models/mm", kt.OK(current), kt.OK(renamed)).
				On("GET", cat+`/models\?.*`, kt.OK(page(current, r2s6Model("h1", "s-1", "q22", "p.q22"), r2s6Model("h2", "s-9", "q2", "o.q2")))).
				On("PUT", cat+"/models/mm", kt.OK(renamed))
		},
		WantMutating: []string{"PUT " + cat + "/models/mm"}, WantStatus: "updated",
	})

	// A case change of its own queryName: the model itself does not block.
	recased := strings.Replace(current, `"queryName":"q"`, `"queryName":"Q"`, 1)
	kt.CheckFlow(t, kt.Flow{
		Name: "model update own queryName in another case", Args: []string{"catalog", "model", "update", "mm", "-f", writeFile(t, "rc.yaml", "definition:\n  queryName: Q\n")},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+"/models/mm", kt.OK(current), kt.OK(recased)).
				On("GET", cat+`/models\?.*`, kt.OK(page(current))).On("PUT", cat+"/models/mm", kt.OK(recased))
		},
		WantMutating: []string{"PUT " + cat + "/models/mm"}, WantStatus: "updated",
	})

	// No queryName or source change: no lookup at all.
	fk := kt.New().On("GET", cat+"/models/mm", kt.OK(current), kt.OK(strings.Replace(current, `"provider":"custom"`, `"provider":"other"`, 1))).
		On("PUT", cat+"/models/mm", kt.OK(`{}`))

	args := []string{"catalog", "model", "update", "mm", "-f", writeFile(t, "pr.yaml", "definition:\n  provider: other\n")}
	if res := kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...); res.Err != nil ||
		strings.Contains(strings.Join(fk.Calls(), " "), "q=") {
		t.Fatalf("provider change: %v, calls %v", res.Err, fk.Calls())
	}
}

// W → D escalation fixture of model update (07 T7, WP5-R13): moving the model
// to another source plans dangerous (token required, notes name both
// sources); any other change plans write.
func TestModelUpdateEscalatesAMoveToAnotherSource(t *testing.T) {
	current := r2s6Model("mm", "s-1", "q", "p.q")
	moved := strings.Replace(current, `"sourceId":"s-1"`, `"sourceId":"s-2"`, 1)
	setup := func() *kt.Fake {
		return kt.New().On("GET", cat+"/models/mm", kt.OK(current), kt.OK(moved)).
			On("GET", cat+`/models\?.*`, kt.OK(page(current))).On("PUT", cat+"/models/mm", kt.OK(moved))
	}
	args := []string{"catalog", "model", "update", "mm", "-f", writeFile(t, "move.yaml", "sourceId: s-2\n")}

	tier, notes := planTier(t, setup(), args...)
	if tier != "dangerous" || !strings.Contains(notes, "from source s-1 to s-2") || !strings.Contains(notes, "credential") {
		t.Fatalf("move: tier %s, notes %s", tier, notes)
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "model update move", Dangerous: true, Args: args, Setup: setup,
		WantMutating: []string{"PUT " + cat + "/models/mm"}, WantStatus: "updated",
	})

	for name, patch := range map[string]string{
		"contextWindow": "definition:\n  contextWindow: 9\n",
		"same source":   "sourceId: s-1\ndefinition:\n  contextWindow: 9\n",
	} {
		fk := kt.New().On("GET", cat+"/models/mm", kt.OK(current))
		if tier, notes := planTier(t, fk, "catalog", "model", "update", "mm", "-f", writeFile(t, "w.yaml", patch)); tier != "write" {
			t.Fatalf("%s plans as %s: %s", name, tier, notes)
		}
	}
}

// add-models refuses, before any call, a document the server refuses
// whole (WP5-R13); the plan counts the models.
func TestAddModelsChecksTheDocument(t *testing.T) {
	var many strings.Builder

	many.WriteString("models:\n")

	for i := range 101 {
		fmt.Fprintf(&many, "- {name: m%d, queryName: m%d}\n", i, i)
	}

	for name, doc := range map[string]string{
		"no models key": "other: 1\n",
		"empty":         "models: []\n",
		"101 models":    many.String(),
		"not an object": "models:\n- just-a-name\n",
	} {
		fk := kt.New()

		res := run(t, fk, "catalog", "source", "add-models", "s-1", "-f", writeFile(t, "m.yaml", doc), "--dry-run")
		if res.Code != 2 || len(fk.Calls()) != 0 || !strings.Contains(res.Stderr, "nothing was sent") {
			t.Fatalf("%s: exit %d, calls %v: %s", name, res.Code, fk.Calls(), res.Stderr)
		}
	}

	res := run(t, kt.New(), "catalog", "source", "add-models", "s-1", "-f",
		writeFile(t, "two.yaml", "models:\n- {name: a, queryName: a}\n- {name: b, queryName: b}\n"), "--dry-run", "-o", "json")
	if res.Err != nil || !strings.Contains(res.Out, "2 model(s)") {
		t.Fatalf("plan: %v %s", res.Err, res.Out)
	}

	// The server's whole-document refusals still map to exit 7.
	fk := kt.New().On("POST", sources+"/s-1/models", kt.Status(400, `{"code":"source.not_custom","message":"Models can only be added by hand to an LLM provider"}`))

	args := []string{"catalog", "source", "add-models", "s-1", "-f", writeFile(t, "one.yaml", "models:\n- {name: a, queryName: a}\n")}
	if res := kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...); res.Code != 7 ||
		clierr.Classify(res.Err).TechnicalCode != "source.not_custom" || len(fk.Mutating()) != 1 {
		t.Fatalf("not_custom: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

// import-models reads the requested candidates back: one the server only
// counted as skipped (unknown) exits 5 after the import, with the counts;
// held ones print the server's answer.
func TestImportModelsReadsTheCandidatesBack(t *testing.T) {
	oai := sourceJSON("llm.provider.openai", "p", "2026-01-01T00:00:00Z")
	held := page(r2s6Model("m1", "s-1", "gpt-a", "p.gpt-a"))

	setup := func(answer, models string) *kt.Fake {
		return kt.New().On("GET", sources+"/s-1", kt.OK(oai)).
			On("POST", sources+"/s-1/imports/models", kt.OK(answer)).On("GET", cat+`/models\?.*`, kt.OK(models))
	}

	args := []string{"catalog", "source", "import-models", "s-1", "--candidate", "gpt-a,nope"}

	fk := setup(`{"imported":1,"skipped":1,"items":[{"id":"m1"}]}`, held)

	res := kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...)

	ce := clierr.Classify(res.Err)
	d, _ := ce.Details.(map[string]any)

	if res.Code != 5 || len(fk.Mutating()) != 1 || fmt.Sprint(d["unknown"]) != "[nope]" || fmt.Sprint(d["imported"]) != "1" ||
		!strings.Contains(ce.Hint, "import-candidates s-1") || res.Out != "" {
		t.Fatalf("unknown candidate: exit %d, mutating %v, details %v, hint %q, out %q", res.Code, fk.Mutating(), ce.Details, ce.Hint, res.Out)
	}

	if !strings.Contains(strings.Join(fk.Calls(), " "), "sourceId=s-1") {
		t.Fatalf("the read-back does not list the source's models: %v", fk.Calls())
	}

	// Every candidate held: the server's answer is printed (a rerun imports 0).
	args = []string{"catalog", "source", "import-models", "s-1", "--candidate", "gpt-a"}
	fk = setup(`{"imported":0,"skipped":1,"items":[]}`, held)

	res = kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...)
	if res.Err != nil || kt.Doc(t, res.Out)["skipped"] != float64(1) {
		t.Fatalf("held candidate: %v %s", res.Err, res.Out)
	}

	// A failing read-back is the read's error (after the one POST).
	fk = kt.New().On("GET", sources+"/s-1", kt.OK(oai)).On("POST", sources+"/s-1/imports/models", kt.OK(`{}`)).
		On("GET", cat+`/models\?.*`, kt.Status(503, `{}`))
	if res := kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...))...); res.Code != 9 || len(fk.Mutating()) != 1 {
		t.Fatalf("failing read-back: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}
