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
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// K5b.3 (G0-write +): a run source, then a catalog model (create → get →
// update, twice → delete) and a knowledge entry (create → update → delete
// through the generic catalog item delete), then the source.
func TestK5b3_CatalogModelAndKnowledge(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	def := agentFile(t, "source.yaml", "type: mcp-gateway\nname: "+p+"src3\n")
	src := agentRun(t, "K5b.3", "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def)
	sourceID := str(src, "id")

	// Register no teardown for a source this run did not create: an "exists"
	// answer, or another name, is a pre-existing object.
	if str(src, "status") != "created" || sourceID == "" || str(src, "name") != p+"src3" {
		t.Fatalf("source create: status %q, own name %t; refusing to own it", str(src, "status"), str(src, "name") == p+"src3")
	}

	// the same document again is answered with that source: "exists",
	// the same id, and nothing sent.
	if again := agentUnchanged(t, "K5b.3", "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def); str(again, "status") != "exists" || str(again, "id") != sourceID {
		t.Fatalf("second source create: status %q, same id %t", str(again, "status"), str(again, "id") == sourceID)
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.3", "catalog", "source", "delete", sourceID, "--confirm", agentToken(t, "catalog", "source", "delete", sourceID)) == 0 {
			agentGone(t, cat+"sources/"+url.PathEscape(sourceID))
		}
	})

	// The source update is idempotent too.
	rename := agentFile(t, "rename.yaml", "definition:\n  name: "+p+"src3b\n")
	if up := agentRun(t, "K5b.3", "catalog", "source", "update", sourceID, "-f", rename); str(up, "name") != p+"src3b" {
		t.Fatalf("source update read-back: %v", up["name"])
	}

	agentUnchanged(t, "K5b.3", "catalog", "source", "update", sourceID, "-f", rename)

	modelDef := agentFile(t, "model.yaml", "name: "+p+"m1\nqueryName: "+p+"m1\nprovider: example\ncontextWindow: 1000\n")
	model := agentRun(t, "K5b.3", "catalog", "model", "create", "--source", sourceID, "--definition-file", modelDef)
	modelID := str(model, "id")

	if str(model, "status") != "created" || model["contextWindow"] != float64(1000) {
		t.Fatalf("model create read-back: %v %v", model["status"], model["contextWindow"])
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.3", "catalog", "model", "get", modelID) == 0 {
			_ = agentCode(t, "K5b.3", "catalog", "model", "delete", modelID, "--confirm", agentToken(t, "catalog", "model", "delete", modelID))
		}
	})

	if got := agentRun(t, "K5b.3", "catalog", "model", "get", modelID); str(got, "id") != modelID {
		t.Fatal("model get")
	}

	k5b3ModelKey(t, p, cat, sourceID, modelID, modelDef)

	patch := agentFile(t, "patch.yaml", "definition:\n  contextWindow: 2000\n")
	if up := agentRun(t, "K5b.3", "catalog", "model", "update", modelID, "-f", patch); up["contextWindow"] != float64(2000) {
		t.Fatalf("model update read-back: %v", up["contextWindow"])
	}

	agentUnchanged(t, "K5b.3", "catalog", "model", "update", modelID, "-f", patch)

	if def, _ := rawJSON(t, cat+"models/"+url.PathEscape(modelID))["definition"].(map[string]any); def["contextWindow"] != float64(2000) {
		t.Fatal("the raw model differs from the update read-back")
	}

	if del := agentConfirmed(t, "K5b.3", 0, "catalog", "model", "delete", modelID); str(del, "status") != "deleted" {
		t.Fatalf("model delete: %v", del["status"])
	}

	agentGone(t, cat+"models/"+url.PathEscape(modelID))

	// A delete of the deleted model is exit 5 from its plan read (no write).
	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "model", "delete", modelID, "--dry-run"); code != 5 || nonGET(t, before) != 0 {
		t.Fatalf("model delete again: exit %d, %d non-GET", code, nonGET(t, before))
	}

	k5b3Knowledge(t, p, cat, sourceID)

	if del := agentConfirmed(t, "K5b.3", 0, "catalog", "source", "delete", sourceID); str(del, "status") != "deleted" {
		t.Fatalf("source delete: %v", del["status"])
	}

	agentGone(t, cat+"sources/"+url.PathEscape(sourceID))
}

// k5b3Knowledge is K5b.3's knowledge part: create → update (twice) → get →
// item delete, then a second entry through knowledge delete (D) and the
// remote fetch (W, T8, stores nothing).
func k5b3Knowledge(t *testing.T, p, cat, sourceID string) { //nolint:cyclop // one live scenario, checked step by step
	t.Helper()

	doc := agentFile(t, "knowledge.yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: "+p+"k1\n  type: text\n  content: synthetic knowledge\n")
	k := agentRun(t, "K5b.3", "catalog", "knowledge", "create", "-f", doc)
	kID := str(k, "id")

	t.Cleanup(func() {
		if agentCode(t, "K5b.3", "catalog", "knowledge", "get", kID) == 0 {
			_ = agentCode(t, "K5b.3", "catalog", "knowledge", "delete", kID, "--confirm", agentToken(t, "catalog", "knowledge", "delete", kID))
		}
	})

	if str(k, "status") != "created" || str(k, "name") != p+"k1" || str(k, "type") != "text" {
		t.Fatalf("knowledge create read-back: status %v, own name %t, type %v", k["status"], str(k, "name") == p+"k1", k["type"])
	}

	k5b3KnowledgeKey(t, p, cat, kID, doc)

	kPatch := agentFile(t, "kpatch.yaml", "definition:\n  content: synthetic knowledge v2\n")
	if up := agentRun(t, "K5b.3", "catalog", "knowledge", "update", kID, "-f", kPatch); str(up, "status") != "updated" {
		t.Fatalf("knowledge update: %v", up["status"])
	}

	agentUnchanged(t, "K5b.3", "catalog", "knowledge", "update", kID, "-f", kPatch)

	if got := agentRun(t, "K5b.3", "catalog", "knowledge", "get", kID); str(got, "id") != kID {
		t.Fatal("knowledge get answered another entry")
	}

	if def, _ := rawJSON(t, cat+"knowledge/"+url.PathEscape(kID))["definition"].(map[string]any); str(def, "content") != "synthetic knowledge v2" {
		t.Fatal("the raw knowledge entry differs from the update")
	}

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "item", "delete", kID); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("item delete without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if del := agentConfirmed(t, "K5b.3", 0, "catalog", "item", "delete", kID); str(del, "status") != "deleted" {
		t.Fatalf("item delete of the knowledge entry: %v", del["status"])
	}

	agentGone(t, cat+"knowledge/"+url.PathEscape(kID))
	agentGone(t, cat+"items/"+url.PathEscape(kID))

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "item", "delete", kID, "--dry-run"); code != 5 || nonGET(t, before) != 0 {
		t.Fatalf("item delete again: exit %d, %d non-GET", code, nonGET(t, before))
	}

	// A second entry goes through knowledge delete (D: refused without a
	// token, then confirmed), and the remote fetch (W) stores nothing.
	k2 := agentRun(t, "K5b.3", "catalog", "knowledge", "create",
		"-f", agentFile(t, "k2.yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: "+p+"k2\n  type: text\n  content: synthetic\n"))
	k2ID := str(k2, "id")

	t.Cleanup(func() {
		if agentCode(t, "K5b.3", "catalog", "knowledge", "get", k2ID) == 0 {
			_ = agentCode(t, "K5b.3", "catalog", "knowledge", "delete", k2ID, "--confirm", agentToken(t, "catalog", "knowledge", "delete", k2ID))
		}
	})

	knowledgeCount := totalCount(t, cat+"knowledge?perPage=1")

	fetched := agentConfirmed(t, "K5b.3", 0, "catalog", "knowledge", "fetch-remote", "--uri", "https://example.com/")
	if str(fetched, "uri") == "" || fetched["sizeBytes"] == nil {
		t.Fatalf("fetch-remote answered no document (uri %t, size %t)", str(fetched, "uri") != "", fetched["sizeBytes"] != nil)
	}

	if after := totalCount(t, cat+"knowledge?perPage=1"); after != knowledgeCount {
		// Not a failure: other runs write knowledge concurrently.
		t.Logf("external-drift: the knowledge count moved %d -> %d around fetch-remote", knowledgeCount, after)
	}

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "knowledge", "delete", k2ID); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("knowledge delete without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if del := agentConfirmed(t, "K5b.3", 0, "catalog", "knowledge", "delete", k2ID); str(del, "status") != "deleted" {
		t.Fatalf("knowledge delete: %v", del["status"])
	}

	agentGone(t, cat+"knowledge/"+url.PathEscape(k2ID))

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "knowledge", "delete", k2ID, "--dry-run"); code != 5 || nonGET(t, before) != 0 {
		t.Fatalf("knowledge delete again: exit %d, %d non-GET", code, nonGET(t, before))
	}
}

// k5b3ModelKey: the same model create again is "exists" with the same id
// and no write; another model on the taken queryName (other case) exits 6
// with no write (the server would answer 500); model list --q, item get and
// item list --source agree with raw GETs.
func k5b3ModelKey(t *testing.T, p, cat, sourceID, modelID, modelDef string) {
	t.Helper()

	again := agentUnchanged(t, "K5b.3", "catalog", "model", "create", "--source", sourceID, "--definition-file", modelDef)
	if str(again, "status") != "exists" || str(again, "id") != modelID {
		t.Fatalf("model create again: status %v, same id %t", again["status"], str(again, "id") == modelID)
	}

	clash := agentFile(t, "clash.yaml", "name: "+p+"m1-other\nqueryName: "+strings.ToUpper(p)+"M1\nprovider: example\n")

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "model", "create", "--source", sourceID, "--definition-file", clash); code != 6 || nonGET(t, before) != 0 {
		t.Fatalf("model create on a taken queryName: exit %d, %d non-GET", code, nonGET(t, before))
	}

	q := url.QueryEscape(p + "m1")
	sandwich(t, func() string { return strconv.Itoa(totalCount(t, cat+"models?q="+q+"&page=1&perPage=1")) }, func() string {
		data, _ := agentRun(t, "K5b.3", "catalog", "model", "list", "--q", p+"m1", "--all")["data"].([]any)

		return strconv.Itoa(len(data))
	})

	item := agentRun(t, "K5b.3", "catalog", "item", "get", modelID)
	if raw := rawJSON(t, cat+"items/"+url.PathEscape(modelID)); str(item, "id") != modelID || str(item, "kind") != "model" || str(raw, "kind") != "model" {
		t.Fatalf("item get of the model: kind %v (raw %v)", item["kind"], raw["kind"])
	}

	src := url.QueryEscape(sourceID)
	sandwich(t, func() string { return strconv.Itoa(totalCount(t, cat+"items?sourceId="+src+"&page=1&perPage=1")) }, func() string {
		data, _ := agentRun(t, "K5b.3", "catalog", "item", "list", "--source", sourceID, "--all")["data"].([]any)

		return strconv.Itoa(len(data))
	})
}

// k5b3KnowledgeKey: the same knowledge create again is "exists" with no
// write; another entry with the name in other case exits 6 with no write
// (the server would answer 409 knowledge.already-exists); knowledge list
// --q --type and knowledge get agree with raw GETs.
func k5b3KnowledgeKey(t *testing.T, p, cat, kID, doc string) {
	t.Helper()

	if again := agentUnchanged(t, "K5b.3", "catalog", "knowledge", "create", "-f", doc); str(again, "status") != "exists" || str(again, "id") != kID {
		t.Fatalf("knowledge create again: status %v, same id %t", again["status"], str(again, "id") == kID)
	}

	src := str(rawJSON(t, cat+"knowledge/"+url.PathEscape(kID)), "sourceId")
	clash := agentFile(t, "kclash.yaml", "sourceId: "+src+"\ndefinition:\n  name: "+strings.ToUpper(p)+"K1\n  type: text\n  content: other\n")

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.3", "catalog", "knowledge", "create", "-f", clash); code != 6 || nonGET(t, before) != 0 {
		t.Fatalf("knowledge create on a taken name: exit %d, %d non-GET", code, nonGET(t, before))
	}

	q := url.QueryEscape(p + "k1")
	sandwich(t, func() string { return strconv.Itoa(totalCount(t, cat+"knowledge?q="+q+"&type=text&page=1&perPage=1")) }, func() string {
		data, _ := agentRun(t, "K5b.3", "catalog", "knowledge", "list", "--q", p+"k1", "--type", "text", "--all")["data"].([]any)

		return strconv.Itoa(len(data))
	})

	got := agentRun(t, "K5b.3", "catalog", "knowledge", "get", kID)
	if def, _ := got["definition"].(map[string]any); str(got, "id") != kID || str(def, "name") != p+"k1" {
		t.Fatal("knowledge get differs from the run's entry")
	}
}

// Mutant "resync-models runs in e2e": the environment-wide re-sync must
// never pass the fence. Its dry run sends nothing; a confirmed run is
// refused by the proxy (403, exit 4) and recorded as a FENCE-VIOLATION, so
// it is NOT run here. This test proves only the first half.
func TestK5b3_ResyncModelsIsNeverSentLive(t *testing.T) {
	requireLive(t)

	before := len(requestsOf(t))
	plan := agentRun(t, "K5b.3", "catalog", "source", "resync-models", "--dry-run")

	if plan["tier"] != "dangerous" || nonGET(t, before) != 0 {
		t.Fatalf("resync-models dry run: tier %v, non-GET %d", plan["tier"], nonGET(t, before))
	}
}

// The agent sweep targets find and delete this run's objects (and only
// them): the test leaves a source, an agent, a model, a knowledge entry and
// an A2A proxy behind on purpose, then sweeps the run.
func TestK5b_SweeperFindsWp5Objects(t *testing.T) {
	requireWrite(t)

	p := runPrefix()

	src := agentRun(t, "K5b.sweep", "catalog", "source", "create", "--kind", "mcp.server",
		"--definition-file", agentFile(t, "s.yaml", "type: mcp-gateway\nname: "+p+"sweep-src\n"))
	sourceID := str(src, "id")

	agentRun(t, "K5b.sweep", "agent", "create", "--source", sourceID, "--name", p+"sweep-agent", "--description", "left behind on purpose")
	agentRun(t, "K5b.sweep", "catalog", "model", "create", "--source", sourceID,
		"--definition-file", agentFile(t, "m.yaml", "name: "+p+"sweep-model\nqueryName: q\nprovider: example\n"))
	agentRun(t, "K5b.sweep", "catalog", "knowledge", "create",
		"-f", agentFile(t, "k.yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: "+p+"sweep-k\n  type: text\n  content: x\n"))
	agentRun(t, "K5b.sweep", "a2a-proxy", "create", "--name", p+"sweep-a2a", "--context-path", "/"+p+"sweep-a2a",
		"--target-url", "https://example.com/a2a/sweep")

	hits, err := findRun(t.Logf)
	if err != nil {
		t.Fatal(err)
	}

	kinds := map[string]bool{}
	for _, h := range hits {
		kinds[h.kind] = true
	}

	for _, k := range []string{"agent-sources", "agent-agents", "agent-catalog-models", "agent-knowledge", "agent-a2a-proxies"} {
		if !kinds[k] {
			t.Fatalf("the sweeper did not find this run's %s", k)
		}
	}

	found, remaining, err := sweepRun(t.Logf, true)
	if err != nil || remaining != 0 {
		t.Fatalf("sweep: found %d, remaining %d (%v)", found, remaining, err)
	}
}

// K5b.8 (G0-write): the LLM provider source leaves on run sources. A
// template provider (llm.provider.openai, BEARER with no credential,
// base URL on example.com) lists its bundled candidates without storing
// anything, and imports one of them as a catalog model (again: skipped).
// A custom provider takes models by hand (add-models; a model without
// queryName is reported in errors), and gctl refuses the template-only
// imports on it before any call (the server answers 500). On an LLM
// source, sync is refused by gctl before any call (exit 2) and
// discover-agents / import-agents by the server (400
// source.not-agent-provider): their route and error mapping, not a
// discovery, which needs a provider account (the sync itself: K5b.11).
func TestK5b8_ProviderSourceLeaves(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	ownSource := func(name, body string) string {
		t.Helper()

		src := agentRun(t, "K5b.8", "catalog", "source", "create", "-f", agentFile(t, name+".yaml", body))
		id := str(src, "id")

		if str(src, "status") != "created" || id == "" || str(src, "name") != p+name {
			t.Fatalf("source create %s: status %q, own name %t; refusing to own it", name, str(src, "status"), str(src, "name") == p+name)
		}

		t.Cleanup(func() {
			if agentCode(t, "K5b.8", "catalog", "source", "get", id) == 0 {
				_ = agentCode(t, "K5b.8", "catalog", "source", "delete", id, "--confirm", agentToken(t, "catalog", "source", "delete", id))
			}
		})

		return id
	}

	tmpl := ownSource("oai", "sourceKind: llm.provider.openai\ndefinition:\n  type: llm-provider\n  name: "+p+"oai\n"+
		"  baseUrl: https://example.com/v1\n  format: OPEN_AI\n  authMethod:\n    type: BEARER\n")
	models := func(id string) int { return totalCount(t, cat+"models?sourceId="+url.PathEscape(id)+"&perPage=1") }

	candidates := agentConfirmed(t, "K5b.8", 0, "catalog", "source", "import-candidates", tmpl)

	data, _ := candidates["data"].([]any)
	if len(data) == 0 || models(tmpl) != 0 {
		t.Fatalf("import-candidates: %d candidate(s), %d model(s) stored", len(data), models(tmpl))
	}

	first, _ := data[0].(map[string]any)
	candidate := str(first, "candidateId")

	imported := agentConfirmed(t, "K5b.8", 0, "catalog", "source", "import-models", tmpl, "--candidate", candidate)
	if imported["imported"] != float64(1) || models(tmpl) != 1 {
		t.Fatalf("import-models: imported %v, %d model(s) read back", imported["imported"], models(tmpl))
	}

	if again := agentRun(t, "K5b.8", "catalog", "source", "import-models", tmpl, "--candidate", candidate); again["imported"] != float64(0) || models(tmpl) != 1 {
		t.Fatalf("import-models again: imported %v, %d model(s)", again["imported"], models(tmpl))
	}

	custom := ownSource("custom", "sourceKind: llm.provider.custom\ndefinition:\n  type: llm-provider\n  name: "+p+"custom\n"+
		"  baseUrl: https://example.com/v1\n  format: OPEN_AI_COMPATIBLE\n  authMethod:\n    type: NONE\n")

	added := agentConfirmed(t, "K5b.8", 0, "catalog", "source", "add-models", custom,
		"-f", agentFile(t, "models.yaml", "models:\n- name: "+p+"m1\n  queryName: "+p+"m1\n  provider: custom\n- name: "+p+"m2\n"))

	created, _ := added["created"].([]any)
	refused, _ := added["errors"].([]any)

	if len(created) != 1 || len(refused) != 1 || models(custom) != 1 {
		t.Fatalf("add-models: %d created, %d refused, %d model(s) read back", len(created), len(refused), models(custom))
	}

	for _, args := range [][]string{
		{"catalog", "source", "import-candidates", custom},
		{"catalog", "source", "import-models", custom, "--candidate", "x"},
	} {
		before := len(requestsOf(t))
		if code := agentCode(t, "K5b.8", args...); code != 2 || nonGET(t, before) != 0 {
			t.Fatalf("%v on a custom provider: exit %d, %d non-GET; want 2 and none", args, code, nonGET(t, before))
		}
	}

	// sync reads the source and refuses a non agent-provider source on the
	// client (s5: exit 2, nothing sent); the other two leave it to the
	// server (400 source.not-agent-provider, stores nothing).
	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.8", "catalog", "source", "sync", custom); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("sync on an LLM source: exit %d, %d non-GET", code, nonGET(t, before))
	}

	for _, args := range [][]string{
		{"catalog", "source", "discover-agents", custom},
		{"catalog", "source", "import-agents", custom, "--agent", "x"},
	} {
		before := len(requestsOf(t))

		r := runCLI(t, "K5b.8", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
		assertNoSecretsOnStderr(t, r.Stderr)

		if r.Code != 7 || !strings.Contains(r.Stderr, "source.not-agent-provider") || nonGET(t, before) != 1 {
			first, _, _ := strings.Cut(r.Stderr, "\n")
			t.Fatalf("%v on an LLM source: exit %d, %d non-GET (%s)", args, r.Code, nonGET(t, before), first)
		}
	}

	for _, id := range []string{tmpl, custom} {
		if del := agentConfirmed(t, "K5b.8", 0, "catalog", "source", "delete", id); str(del, "status") != "deleted" {
			t.Fatalf("source delete: %v", del["status"])
		}

		agentGone(t, cat+"sources/"+url.PathEscape(id))

		if n := models(id); n != 0 {
			t.Fatalf("the source delete left %d model(s)", n)
		}
	}
}
