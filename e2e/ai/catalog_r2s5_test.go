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
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
)

// K5b.16 (completion r2 session 5, spike WP5-R12), on run-owned objects:
//   - the knowledge PUT stores a taken name and a type-less definition (the
//     create refuses both, PG-WP5-8): gctl refuses both before the PUT
//     (exit 6 / exit 2, 0 non-GET, dry run too) and the entry is unchanged;
//     a rename to a free name reads back (05 §4.2) and reruns unchanged;
//   - knowledge list --q -o id and the table agree with the raw list;
//   - fetch-remote of a loopback host or a missing path is exit 7 with a
//     hint and stores nothing;
//   - a model an LLM proxy uses: model delete, item delete and source
//     delete are exit 6 (model.in_use / source.in_use) after exactly one
//     DELETE each, the model stays; after the proxy delete the model and the
//     source delete (the source update rename reads back on the way).
func TestK5b16_KnowledgeRulesAndModelInUse(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step (05 §6)
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	def := wp5File(t, "src.yaml", "type: llm-provider\nname: "+p+"s16\nbaseUrl: https://example.com/v1\nformat: OPEN_AI_COMPATIBLE\nauthMethod:\n  type: NONE\n")
	src := wp5Run(t, "K5b.16", "catalog", "source", "create", "--kind", "llm.provider.custom", "--definition-file", def)
	sid := str(src, "id")

	if str(src, "status") != "created" || sid == "" || str(src, "name") != p+"s16" {
		t.Fatalf("source create: status %q, own name %t; refusing to own it", str(src, "status"), str(src, "name") == p+"s16")
	}

	t.Cleanup(func() { cleanupIfPresent(t, cat+"sources/"+url.PathEscape(sid)) })

	// source update: the rename reads back (the leaf now checks it) and
	// reruns unchanged.
	rename := wp5File(t, "rename.yaml", "definition:\n  name: "+p+"s16b\n")
	if up := wp5Run(t, "K5b.16", "catalog", "source", "update", sid, "-f", rename); str(up, "status") != "updated" || str(up, "name") != p+"s16b" {
		t.Fatalf("source update: %v %v", up["status"], up["name"] == p+"s16b")
	}

	wp5Unchanged(t, "K5b.16", "catalog", "source", "update", sid, "-f", rename)

	if nested(rawJSON(t, cat+"sources/"+url.PathEscape(sid)), "definition", "name") != p+"s16b" {
		t.Fatal("the raw source differs from the update read-back")
	}

	k1 := k5b16Knowledge(t, cat, sid, p+"k16a")
	k2 := k5b16Knowledge(t, cat, sid, p+"k16b")

	k5b16KnowledgeRules(t, p, cat, k1, k2)
	k5b16FetchRemote(t, p, cat)
	k5b16ModelInUse(t, p, cat, sid)

	for _, id := range []string{k1, k2} {
		if del := wp5Confirmed(t, "K5b.16", 0, "catalog", "knowledge", "delete", id); str(del, "status") != "deleted" {
			t.Fatalf("knowledge delete: %v", del["status"])
		}

		wp5Gone(t, cat+"knowledge/"+url.PathEscape(id))
	}

	if del := wp5Confirmed(t, "K5b.16", 0, "catalog", "source", "delete", sid); str(del, "status") != "deleted" {
		t.Fatalf("source delete: %v", del["status"])
	}

	wp5Gone(t, cat+"sources/"+url.PathEscape(sid))
}

// k5b16Knowledge creates a run-owned text entry through gctl.
func k5b16Knowledge(t *testing.T, cat, sourceID, name string) string {
	t.Helper()

	k := wp5Run(t, "K5b.16", "catalog", "knowledge", "create",
		"-f", wp5File(t, name+".yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: "+name+"\n  type: text\n  content: synthetic\n"))
	id := str(k, "id")

	if str(k, "status") != "created" || id == "" || str(k, "name") != name {
		t.Fatalf("knowledge create: status %q, own name %t", str(k, "status"), str(k, "name") == name)
	}

	t.Cleanup(func() { cleanupIfPresent(t, cat+"knowledge/"+url.PathEscape(id)) })

	return id
}

func k5b16KnowledgeRules(t *testing.T, p, cat, k1, k2 string) {
	t.Helper()

	raw := func() map[string]any { return rawJSON(t, cat+"knowledge/"+url.PathEscape(k1)) }
	before := raw()

	for _, c := range []struct {
		patch string
		exit  int
	}{
		{"definition:\n  name: " + strings.ToUpper(p) + "K16B\n", 6}, // k2's name in upper case
		{"definition:\n  type: null\n", 2},
	} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			from := len(requestsOf(t))

			r := runCLI(t, "K5b.16", CLIOpts{}, "gctl", append([]string{"ai", "catalog", "knowledge", "update", k1, "-f", wp5File(t, "p.yaml", c.patch), "-o", "json"}, extra...)...)
			assertNoSecretsOnStderr(t, r.Stderr)

			if r.Code != c.exit || nonGET(t, from) != 0 {
				t.Fatalf("knowledge update %q %v: exit %d, %d non-GET; want %d and 0", c.patch, extra, r.Code, nonGET(t, from), c.exit)
			}

			if c.exit == 6 && !strings.Contains(r.Stderr, k2) {
				t.Fatal("the name refusal does not name the holder's id")
			}
		}
	}

	if after := raw(); nested(after, "definition", "name") != nested(before, "definition", "name") ||
		nested(after, "definition", "type") != "text" || str(after, "updateDate") != str(before, "updateDate") {
		t.Fatal("a refused knowledge update changed the entry")
	}

	free := wp5File(t, "free.yaml", "definition:\n  name: "+p+"k16c\n  content: synthetic v2\n")
	if up := wp5Run(t, "K5b.16", "catalog", "knowledge", "update", k1, "-f", free); str(up, "status") != "updated" || str(up, "name") != p+"k16c" {
		t.Fatalf("knowledge rename to a free name: %v, name ok %t", up["status"], str(up, "name") == p+"k16c")
	}

	wp5Unchanged(t, "K5b.16", "catalog", "knowledge", "update", k1, "-f", free)

	if d := raw(); nested(d, "definition", "name") != p+"k16c" || nested(d, "definition", "content") != "synthetic v2" {
		t.Fatal("the raw entry differs from the rename read-back")
	}

	// list --q -o id and the table vs the raw list (sandwich on the ids).
	rawIDs := func() string {
		var ids []string

		data, _ := rawJSON(t, cat+"knowledge?perPage=100&q="+url.QueryEscape(p+"k16"))["data"].([]any)
		for _, d := range data {
			m, _ := d.(map[string]any)
			ids = append(ids, str(m, "id"))
		}

		sort.Strings(ids)

		return strings.Join(ids, ",")
	}
	cliIDs := func() string {
		r := runCLI(t, "K5b.16", CLIOpts{}, "gctl", "ai", "catalog", "knowledge", "list", "--q", p+"k16", "--type", "text", "--all", "-o", "id")
		wp5NoSecretText(t, r.Stdout, r.Stderr)

		ids := strings.Fields(r.Stdout)
		sort.Strings(ids)

		return strings.Join(ids, ",")
	}

	sandwich(t, rawIDs, cliIDs)

	if want := strings.Join(sortedPair(k1, k2), ","); cliIDs() != want {
		t.Fatal("knowledge list --q -o id does not list exactly the run's two entries")
	}

	r := runCLI(t, "K5b.16", CLIOpts{}, "gctl", "ai", "catalog", "knowledge", "list", "--q", p+"k16c", "-o", "table")
	wp5NoSecretText(t, r.Stdout, r.Stderr)

	if d := raw(); r.Code != 0 || !k5b1TableRow(r.Stdout, p+"k16c", "text", str(d, "entityId"), k1) {
		t.Fatal("the knowledge table row differs from the raw entry")
	}
}

func sortedPair(a, b string) []string {
	s := []string{a, b}
	sort.Strings(s)

	return s
}

// k5b16FetchRemote: the server's refusals are exit 7 with the technical
// code and a hint, after one POST; the dry run sends nothing; nothing is
// stored (knowledge of this run unchanged).
func k5b16FetchRemote(t *testing.T, p, cat string) {
	t.Helper()

	count := func() int { return totalCount(t, cat+"knowledge?perPage=1&q="+url.QueryEscape(p)) }
	stored := count()

	for uri, code := range map[string]string{
		"http://localhost:8083/management/":    "remote.uri.disallowed-host",
		"http://127.0.0.1/":                    "remote.uri.disallowed-host",
		"https://example.com/dr-e2e-not-found": "remote.content.not-found",
	} {
		from := len(requestsOf(t))
		if c := wp5Code(t, "K5b.16", "catalog", "knowledge", "fetch-remote", "--uri", uri, "--dry-run"); c != 0 || nonGET(t, from) != 0 {
			t.Fatalf("fetch-remote --dry-run: exit %d, %d non-GET", c, nonGET(t, from))
		}

		from = len(requestsOf(t))
		r := runCLI(t, "K5b.16", CLIOpts{}, "gctl", "ai", "catalog", "knowledge", "fetch-remote", "--uri", uri, "-o", "json")
		assertNoSecretsOnStderr(t, r.Stderr)

		var env struct {
			Error struct {
				TechnicalCode string `json:"technicalCode"`
				Hint          string `json:"hint"`
				Retryable     bool   `json:"retryable"`
			} `json:"error"`
		}

		if json.Unmarshal([]byte(r.Stderr), &env) != nil || r.Code != 7 || env.Error.TechnicalCode != code ||
			env.Error.Hint == "" || env.Error.Retryable || nonGET(t, from) != 1 {
			t.Fatalf("fetch-remote of a refused URI: exit %d, code %q, hint %t, %d non-GET; want 7 %s with a hint after 1 POST",
				r.Code, env.Error.TechnicalCode, env.Error.Hint != "", nonGET(t, from), code)
		}
	}

	if after := count(); after != stored {
		t.Fatalf("fetch-remote stored something: run knowledge %d -> %d", stored, after)
	}
}

// k5b16ModelInUse: a catalog-backed LLM proxy (raw create, the L4b.7 shape)
// uses a run model; the three deletes that would remove the model are
// exit 6 after one DELETE each and the model stays; then the proxy goes
// and the model delete works.
func k5b16ModelInUse(t *testing.T, p, cat, sid string) {
	t.Helper()

	modelDef := wp5File(t, "m16.yaml", "name: "+p+"m16\nqueryName: "+p+"m16\nprovider: custom\n")
	m := wp5Run(t, "K5b.16", "catalog", "model", "create", "--source", sid, "--definition-file", modelDef)
	mid := str(m, "id")

	if str(m, "status") != "created" || mid == "" || str(m, "name") != p+"m16" {
		t.Fatalf("model create: status %q, own name %t", str(m, "status"), str(m, "name") == p+"m16")
	}

	t.Cleanup(func() { cleanupIfPresent(t, cat+"models/"+url.PathEscape(mid)) })

	name := p + "px16"
	status, body := rawDoJSON(t, http.MethodPost, llmBase(), map[string]any{
		"name": name, "version": "1.0", "type": "universal", "deploy": false,
		"providers": []any{map[string]any{
			"kind": "catalog", "catalogSourceId": sid, "models": []any{map[string]any{"catalogId": mid}},
		}},
		"entrypointConfig": map[string]any{"contextPath": "/" + name, "enforceUsage": true, "injectTokenHeaders": false},
		"plans": []any{map[string]any{
			"name": name + "-key", "validation": "AUTO", "commentRequired": false,
			"security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}},
		}},
	})

	var px map[string]any
	if status != http.StatusCreated || json.Unmarshal(body, &px) != nil || str(px, "id") == "" {
		t.Fatalf("catalog-backed LLM proxy: %d %s", status, techCodeOf(body))
	}

	pxID := str(px, "id")

	// LIFO: the proxy goes before the model and the source.
	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(pxID)+"?kind=LLM") })

	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"catalog", "model", "delete", mid}, "model.in_use"},
		{[]string{"catalog", "item", "delete", mid}, "model.in_use"},
		{[]string{"catalog", "source", "delete", sid}, "source.in_use"},
	} {
		tok := wp5Token(t, c.args...)

		from := len(requestsOf(t))
		r := runCLI(t, "K5b.16", CLIOpts{}, "gctl", append(append([]string{"ai"}, c.args...), "--confirm", tok, "-o", "json")...)
		assertNoSecretsOnStderr(t, r.Stderr)

		var env struct {
			Error struct {
				TechnicalCode string `json:"technicalCode"`
				Hint          string `json:"hint"`
				Retryable     bool   `json:"retryable"`
			} `json:"error"`
		}

		if json.Unmarshal([]byte(r.Stderr), &env) != nil || r.Code != 6 || env.Error.TechnicalCode != c.code ||
			!strings.Contains(env.Error.Hint, "nothing was deleted") || env.Error.Retryable || nonGET(t, from) != 1 {
			t.Fatalf("%v while a proxy uses the model: exit %d, code %q, hint %t, %d non-GET; want 6 %s after 1 DELETE",
				c.args[:3], r.Code, env.Error.TechnicalCode, env.Error.Hint != "", nonGET(t, from), c.code)
		}

		if s, _ := rawGet(t, cat+"models/"+url.PathEscape(mid)); s != http.StatusOK {
			t.Fatalf("the model is gone after a refused %v: %d", c.args[:3], s)
		}
	}

	if del := wp5Confirmed(t, "K5b.16", 0, "llm-proxy", "delete", pxID); str(del, "status") != "deleted" {
		t.Fatalf("llm-proxy delete: %v", del["status"])
	}

	if del := wp5Confirmed(t, "K5b.16", 0, "catalog", "model", "delete", mid); str(del, "status") != "deleted" {
		t.Fatalf("model delete after the proxy: %v", del["status"])
	}

	wp5Gone(t, cat+"models/"+url.PathEscape(mid))
}
