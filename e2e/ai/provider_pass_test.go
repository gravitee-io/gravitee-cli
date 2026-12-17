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
	"os"
	"sort"
	"strings"
	"testing"
)

// modelsTargetEnv names an OpenAI-compatible base URL whose model listing
// the stack's management API can reach and that accepts any bearer value
// (a local model server). No real provider key is ever used: the run's auth
// profile holds a synthetic secret.
const modelsTargetEnv = "E2E_MODELS_TARGET_URI"

// L4b.6: the success path of the connection tests. provider test on the
// stored provider passes and lists the service's models (sandwich against
// the raw _test); the same target with the auth profile and no provider is
// dangerous (refused, then confirmed) and passes; auth-profile test passes.
func TestL4b6_ProviderTestPasses(t *testing.T) {
	requireWrite(t)

	target := os.Getenv(modelsTargetEnv)
	if target == "" {
		t.Skip("pending S-WP4-PT1: set " + modelsTargetEnv + " to a model listing the stack can reach (a local model server)")
	}

	secret := secretValue(t)
	ap := doc(t, gctlIn(t, "L4b.6", secret, 0, "auth-profile", "create", "--name", runPrefix()+"6", "--strategy", "BEARER", "--secret-stdin"))
	apID := strOf(ap, "id")

	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID)) })

	p := doc(t, gctl(t, "L4b.6", 0, "provider", "create", "--name", runPrefix()+"6p", "--target-uri", target,
		"--model", runPrefix()+"m6", "--auth-profile", apID))
	pid := strOf(p, "id")

	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)) })

	// The stored provider as it is: a write (its own target), no token.
	r := doc(t, gctl(t, "L4b.6", 0, "provider", "test", "--provider", pid))
	if strOf(r, "status") != "passed" {
		t.Fatalf("provider test: status %q", strOf(r, "status"))
	}

	cliModels := namesOf(objOf(r["fields"])["models"], r["models"])
	if len(cliModels) == 0 {
		t.Fatal("provider test passed but listed no model")
	}

	status, body := rawDoJSON(t, "POST", gammaBase+"/modules/aim/providers/_test", map[string]any{
		"connection": map[string]any{"type": "openai-compatible", "targetUri": target}, "authProfileId": apID, "providerId": pid,
	})

	var raw map[string]any
	if status != 200 || json.Unmarshal(body, &raw) != nil {
		t.Fatalf("raw _test: %d", status)
	}

	if want := namesOf(raw["models"]); strings.Join(want, ",") != strings.Join(cliModels, ",") {
		t.Fatalf("provider test models differ from the raw _test: cli %d, raw %d", len(cliModels), len(want))
	}

	// The stored credential sent to a target with no stored provider is
	// dangerous: refused without a token (no call), then confirmed.
	assertNoMutation(t, func() {
		gctl(t, "L4b.6", 2, "provider", "test", "--target-uri", target, "--auth-profile", apID)
	})

	if c := doc(t, confirmed(t, "L4b.6", "", "provider", "test", "--target-uri", target, "--auth-profile", apID)); strOf(c, "status") != "passed" {
		t.Fatalf("confirmed provider test: status %q", strOf(c, "status"))
	}

	if a := doc(t, gctlIn(t, "L4b.6", secretValue(t), 0, "auth-profile", "test", apID, "--provider", pid, "--secret-stdin")); strOf(a, "status") != "passed" {
		t.Fatalf("auth-profile test: status %q", strOf(a, "status"))
	}

	if d := doc(t, confirmed(t, "L4b.6", "", "provider", "delete", pid)); strOf(d, "status") != "deleted" {
		t.Fatal("provider delete")
	}

	if d := doc(t, confirmed(t, "L4b.6", "", "auth-profile", "delete", apID)); strOf(d, "status") != "deleted" {
		t.Fatal("auth-profile delete")
	}
}

// L4b.7 (control for the "no {AIM}/providers reference" report): an LLM
// proxy's catalog-backed provider names a catalog source. Positive control:
// a run catalog LLM-provider source with one model backs a proxy (201).
// Negative: the same body naming a run {AIM}/providers object is refused
// with 400 catalog_reference_not_found. So the two registries are separate
// on this version; the CLI's llm-proxy create takes inline or catalog
// providers (-f), never an {AIM}/providers id.
func TestL4b7_LLMProxyProviderReference(t *testing.T) {
	requireWrite(t)

	p := doc(t, gctl(t, "L4b.7", 0, "provider", "create", "--name", runPrefix()+"7p", "--target-uri", "https://example.com/v1",
		"--model", runPrefix()+"m7"))
	pid := strOf(p, "id")

	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)) })

	registerModels(t, pid)

	sname := runPrefix() + "7s"

	status, body := rawDoJSON(t, "POST", gammaBase+"/modules/aim/catalog/sources", map[string]any{
		"sourceKind": "llm.provider.custom",
		"definition": map[string]any{
			"type": "llm-provider", "name": sname, "baseUrl": "https://example.com/v1",
			"format": "OPEN_AI_COMPATIBLE", "authMethod": map[string]any{"type": "NONE"},
		},
	})

	var src map[string]any
	if status != 201 || json.Unmarshal(body, &src) != nil || strOf(src, "id") == "" {
		t.Fatalf("catalog source create: %d", status)
	}

	sid := strOf(src, "id")

	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(sid)) })

	status, body = rawDoJSON(t, "POST", gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(sid)+"/models", map[string]any{
		"models": []any{map[string]any{"name": sname + "m", "queryName": sname + "m", "provider": "custom"}},
	})

	var added map[string]any
	if status != 200 || json.Unmarshal(body, &added) != nil || len(listOf(added["created"])) != 1 {
		t.Fatalf("catalog source models: %d", status)
	}

	catalogID := strOf(objOf(listOf(added["created"])[0]), "id")
	proxy.Register(catalogID) // a model of this run's source

	create := func(name, sourceID string) (int, []byte) {
		return rawDoJSON(t, "POST", llmBase(), map[string]any{
			"name": name, "version": "1.0", "type": "universal", "deploy": false,
			"providers": []any{map[string]any{
				"kind": "catalog", "catalogSourceId": sourceID, "models": []any{map[string]any{"catalogId": catalogID}},
			}},
			"entrypointConfig": map[string]any{"contextPath": "/" + name, "enforceUsage": true, "injectTokenHeaders": false},
			"plans": []any{map[string]any{
				"name": name + "-key", "validation": "AUTO", "commentRequired": false,
				"security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}},
			}},
		})
	}

	// Negative first: nothing is created.
	status, body = create(runPrefix()+"7n", pid)
	if status != 400 || techCodeOf(body) != "catalog_reference_not_found" {
		t.Fatalf("an {AIM}/providers id as catalogSourceId: %d %s, want 400 catalog_reference_not_found", status, techCodeOf(body))
	}

	status, body = create(runPrefix()+"7c", sid)

	var created map[string]any
	if status != 201 || json.Unmarshal(body, &created) != nil {
		t.Fatalf("catalog-backed proxy (control): %d %s", status, techCodeOf(body))
	}

	id := strOf(created, "id")

	t.Cleanup(func() {
		cleanupIfPresent(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(id)+"?kind=LLM")
	})

	if got := doc(t, gctl(t, "L4b.7", 0, "llm-proxy", "get", id)); !strings.Contains(mustMarshal(got["providers"]), sid) {
		t.Fatal("llm-proxy get does not show the catalog source the proxy names")
	}

	if r := confirmed(t, "L4b.7", "", "llm-proxy", "delete", id); strOf(doc(t, r), "status") != "deleted" {
		t.Fatal("llm-proxy delete")
	}
}

// namesOf returns the sorted names of the first non-empty model list.
func namesOf(lists ...any) []string {
	for _, l := range lists {
		var out []string

		for _, m := range listOf(l) {
			switch v := m.(type) {
			case string:
				out = append(out, v)
			case map[string]any:
				out = append(out, strOf(v, "name"))
			}
		}

		if len(out) > 0 {
			sort.Strings(out)

			return out
		}
	}

	return nil
}

func techCodeOf(body []byte) string {
	var m map[string]any
	_ = json.Unmarshal(body, &m)

	return strOf(m, "technicalCode")
}

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// cleanupIfPresent deletes an object of this run after a failure, when it
// is still there (fenced).
func cleanupIfPresent(t *testing.T, path string) {
	base := path
	if i := strings.IndexByte(base, '?'); i >= 0 {
		base = base[:i]
	}

	if strings.Contains(base, "/deployable/") {
		base = llmBase() + base[strings.LastIndex(base, "/"):]
	}

	if status, _ := rawGet(t, base); status == 200 {
		cleanupDelete(t, path)
	}
}
