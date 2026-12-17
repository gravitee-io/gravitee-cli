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
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func llmBase() string { return gammaBase + "/modules/aim/llm-proxies" }

// L4.1: llm-proxy list --all --per-page 4 crosses page boundaries and the
// past-the-end 400; its count equals the raw totalElements, and the stderr
// hint appears iff v2 lists more LLM_PROXY APIs (sandwich on both counts).
func TestL41_LLMProxyListAllPages(t *testing.T) {
	requireLive(t)

	var (
		hinted bool
		total  string
	)

	// The items the CLI walks equal the items the raw pages hold; its
	// pagination total equals the raw totalElements. The two differ while
	// AIM counts a proxy it does not list (research 02 §7 #2), so each is
	// compared with its own raw value (a concurrent run's proxy in that
	// state made one count fail against the other).
	sandwich(t, func() string { return rawLLMVisible(t) + "/" + rawLLMCount(t) }, func() string {
		r := gctl(t, "L4.1", 0, "llm-proxy", "list", "--all", "--per-page", "4")
		hinted = strings.Contains(r.Stderr, "AIM hides")

		m := doc(t, r)
		total = jsonNumber(objOf(m["pagination"])["totalCount"])

		return strconv.Itoa(len(listOf(m["data"]))) + "/" + total
	})

	aim, _ := strconv.Atoi(rawLLMCount(t))
	if v2 := rawV2LLMCount(t); hinted != (v2 > aim) {
		t.Fatalf("hint = %v with v2 %d and AIM %d", hinted, v2, aim)
	}

	// An explicit page past the end: empty data, exit 0 (the server's 400
	// pagination.invalid is the end of the data).
	m := doc(t, gctl(t, "L4.1", 0, "llm-proxy", "list", "--page", "999", "--per-page", "4"))
	if len(listOf(m["data"])) != 0 {
		t.Fatal("a page past the end returned data")
	}
}

// rawLLMVisible counts the proxies the raw AIM pages hold (page size 100,
// up to the short page or the past-the-end 400).
func rawLLMVisible(t *testing.T) string {
	t.Helper()

	n := 0

	for page := 0; page < 100; page++ {
		status, body := rawGet(t, llmBase()+"?page="+strconv.Itoa(page)+"&perPage=100")
		if status == 400 {
			break
		}

		var m map[string]any
		if status != 200 || json.Unmarshal(body, &m) != nil {
			t.Fatalf("raw llm-proxies page %d: %d", page, status)
		}

		content := listOf(m["content"])
		n += len(content)

		if len(content) < 100 {
			break
		}
	}

	return strconv.Itoa(n)
}

func rawLLMCount(t *testing.T) string {
	t.Helper()

	m := rawObject(t, llmBase()+"?page=0&perPage=1")

	return jsonNumber(m["totalElements"])
}

func rawV2LLMCount(t *testing.T) int {
	t.Helper()

	n := 0

	for page := 1; page < 100; page++ {
		m := rawObject(t, v2Base+"/apis?page="+strconv.Itoa(page)+"&perPage=100")
		data := listOf(m["data"])

		for _, a := range data {
			if strOf(objOf(a), "type") == "LLM_PROXY" {
				n++
			}
		}

		if len(data) < 100 {
			break
		}
	}

	return n
}

// L4.2 and L4.3: get --section of an existing proxy, and stats over a fixed
// window ending 10 minutes ago equal the raw v2 analytics (read-only).
func TestL42_L43_LLMProxyGetAndStats(t *testing.T) {
	requireLive(t)

	list := doc(t, gctl(t, "L4.2", 0, "llm-proxy", "list", "--per-page", "1"))
	if len(listOf(list["data"])) == 0 {
		t.Skip("external-drift: no LLM proxy on the stack to read")
	}

	id := strOf(objOf(listOf(list["data"])[0]), "id")

	for _, s := range []string{"endpoint-groups", "entrypoints", "flows", "guardrails", "plans"} {
		doc(t, gctl(t, "L4.2", 0, "llm-proxy", "get", id, "--section", s))
	}

	doc(t, gctl(t, "L4.2", 0, "llm-proxy", "get", id))

	to := time.Now().Add(-10 * time.Minute).UnixMilli()
	from := to - int64(7*24*time.Hour/time.Millisecond)
	window := []string{"--from", strconv.FormatInt(from, 10), "--to", strconv.FormatInt(to, 10)}

	// The stats document is the mcp-proxy one (WP8R1-F8): requests equals
	// the raw requests-count total.
	sandwich(t, func() string {
		return canonicalJSON(rawObject(t, fmt.Sprintf("%s/apis/%s/analytics/requests-count?from=%d&to=%d", v2Base, url.PathEscape(id), from, to))["total"])
	}, func() string {
		m := doc(t, gctl(t, "L4.3", 0, append([]string{"llm-proxy", "stats", id}, window...)...))

		return canonicalJSON(m["requests"])
	})
}

func canonicalJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// L4b.5 (read-only): schema and snippet of an existing proxy.
func TestL4b5_LLMReads(t *testing.T) {
	requireLive(t)

	s := doc(t, gctl(t, "L4b.5", 0, "llm-proxy", "schema"))
	if s["provider"] == nil || s["entrypoint"] == nil {
		t.Fatal("schema has no provider/entrypoint")
	}

	list := doc(t, gctl(t, "L4b.5", 0, "llm-proxy", "list", "--per-page", "1"))
	if len(listOf(list["data"])) == 0 {
		t.Skip("external-drift: no LLM proxy on the stack for snippet")
	}

	id := strOf(objOf(listOf(list["data"])[0]), "id")
	sn := doc(t, gctl(t, "L4b.5", 0, "llm-proxy", "snippet", id, "--sdk", "openai"))
	ep := rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/entrypoints")

	if urls := listOf(ep["exposedUrls"]); len(urls) == 0 || sn["baseUrl"] != urls[0] {
		t.Fatal("snippet base URL differs from the proxy's exposed URL")
	}

	// F3: the curl snippet single-quotes the URL and the header.
	if c := doc(t, gctl(t, "L4b.5", 0, "llm-proxy", "snippet", id, "--sdk", "curl")); !strings.HasPrefix(strOf(c, "snippet"), "curl -s '") {
		t.Fatal("the curl snippet does not single-quote the URL")
	}

	doc(t, gctl(t, "L4b.5", 0, "auth-profile", "list", "--all"))
}

// L4b.2 + L4b.3: create an LLM proxy, round-trip and edit its sections
// (flows escalation refused without a token), deploy, export, import a copy,
// reimport it, duplicate, and delete everything.
func TestL4b2_LLMProxyLifecycle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "2"
	created := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "create", "--name", name, "--target", "https://example.com/v1", "--model", runPrefix()+"lm1"))
	id := strOf(created, "id")

	var toDelete []string

	toDelete = append(toDelete, id)

	t.Cleanup(func() {
		for _, d := range toDelete {
			if status, _ := rawGet(t, llmBase()+"/"+url.PathEscape(d)); status == 200 {
				cleanupDelete(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(d)+"?kind=LLM")
			}
		}
	})

	// Read-back (F2): the create answer equals the raw GET.
	raw := rawObject(t, llmBase()+"/"+url.PathEscape(id))
	if strOf(raw, "name") != name || strOf(created, "name") != name || strOf(created, "status") != "created" ||
		strOf(created, "contextPath") != strOf(raw, "contextPath") || strOf(created, "entityId") != strOf(raw, "entityId") {
		t.Fatal("llm-proxy create: the answer differs from the raw GET")
	}

	if m := mutationsDuring(func() {
		gctl(t, "L4b.2", 6, "llm-proxy", "create", "--name", name, "--target", "https://example.com/v1", "--model", "x")
	}); len(m) != 1 {
		t.Fatalf("a second create forwarded %d mutation(s), want the path verify only", len(m))
	}

	llmSections(t, id)
	llmProviders(t, id)

	// set deploys afterwards only from a DEPLOYED proxy (F8), so deploy
	// first; a second deploy of a DEPLOYED proxy makes no call (V4-07).
	dep := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "deploy", id))
	if dep["deploymentState"] != "DEPLOYED" || rawState(t, id) != "DEPLOYED" {
		t.Fatal("deploy: not DEPLOYED")
	}

	assertNoMutation(t, func() {
		if r := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "deploy", id)); strOf(r, "status") != "unchanged" {
			t.Fatalf("second deploy: %v", r["status"])
		}
	})

	llmFlows(t, id)

	ex := gctl(t, "L4b.2", 0, "llm-proxy", "export", id)
	llmExport(t, id, doc(t, ex))

	copyID := llmImport(t, ex.Stdout)
	toDelete = append(toDelete, copyID)

	dupPath := "/" + runPrefix() + "2d"
	dup := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "duplicate", id, "--context-path", dupPath))
	dupID := strOf(dup, "id")
	toDelete = append(toDelete, dupID)

	// Read-back: the copy listens on the requested path (raw GET).
	if paths := listOf(rawObject(t, llmBase()+"/"+url.PathEscape(dupID)+"/entrypoints")["paths"]); len(paths) != 1 ||
		strings.TrimSuffix(strOf(objOf(paths[0]), "path"), "/") != dupPath {
		t.Fatalf("duplicate: the copy's paths are %v", paths)
	}

	// Second run: the path is taken, so it stops at the verify (exit 6).
	onlyVerifies(t, mutationsDuring(func() {
		gctl(t, "L4b.2", 6, "llm-proxy", "duplicate", id, "--context-path", dupPath)
	}))

	llmProviderCanary(t, id)

	// delete is dangerous (F2): refused without a token (no call), then
	// confirmed; the raw GET is 404 and a second run stops at the read
	// (exit 5, no call).
	for _, d := range []string{dupID, copyID, id} {
		assertNoMutation(t, func() { gctl(t, "L4b.2", 2, "llm-proxy", "delete", d) })

		if r := confirmed(t, "L4b.2", "", "llm-proxy", "delete", d); strOf(doc(t, r), "status") != "deleted" {
			t.Fatalf("delete %s", d)
		}

		if status, _ := rawGet(t, llmBase()+"/"+url.PathEscape(d)); status != 404 {
			t.Fatalf("proxy still readable: %d", status)
		}

		assertNoMutation(t, func() { gctl(t, "L4b.2", 5, "llm-proxy", "delete", d, "--confirm", "x") })
	}
}

// llmSections: every section reads; the GET bodies written back are no-ops
// (zero PUTs), the endpoint group included.
func llmSections(t *testing.T, id string) {
	t.Helper()

	for _, s := range []string{"endpoint-groups", "entrypoints", "flows", "guardrails", "plans"} {
		doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "get", id, "--section", s))
	}

	for _, s := range []string{"entrypoints", "guardrails"} {
		f := writeFile(t, s+".json", rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/"+s))
		assertNoMutation(t, func() { gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", s, "-f", f) })
	}

	status, body := rawGet(t, llmBase()+"/"+url.PathEscape(id)+"/endpoint-groups")

	var groups []map[string]any
	if status != 200 || json.Unmarshal(body, &groups) != nil || len(groups) == 0 {
		t.Fatal("no endpoint group")
	}

	group := strOf(groups[0], "name")
	proxy.Register(group) // "llm-proxy.<name>": found under this run's proxy

	f := writeFile(t, "group.json", map[string]any{"name": group, "sharedConfiguration": groups[0]["sharedConfiguration"]})
	assertNoMutation(t, func() { gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", "endpoint-group:"+group, "-f", f) })
}

// llmFlows: adding a policy step is a write (deployed afterwards); removing
// it again is dangerous: exit 2 and zero PUTs without a token.
func llmFlows(t *testing.T, id string) {
	t.Helper()

	cur := rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/flows")
	flows := listOf(cur["flows"])
	step := map[string]any{"name": "dr-e2e-header", "policy": "transform-headers", "enabled": true,
		"configuration": map[string]any{"scope": "REQUEST", "addHeaders": []any{map[string]any{"name": "X-Dr-E2e", "value": "1"}}}}
	added := append([]any{}, flows...)
	added = append(added, map[string]any{"name": runPrefix() + "flow", "enabled": true, "request": []any{step}, "response": []any{},
		"selectors": []any{map[string]any{"type": "HTTP", "path": "/", "pathOperator": "STARTS_WITH"}}})

	addFile := writeFile(t, "add.json", map[string]any{"flows": added, "flowExecution": cur["flowExecution"]})
	r := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", "flows", "-f", addFile))

	if r["deploymentState"] != "DEPLOYED" {
		t.Fatalf("set flows: deploymentState %v, want DEPLOYED", r["deploymentState"])
	}

	assertNoMutation(t, func() { gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", "flows", "-f", addFile) })

	// V4-05: the same flows without flowExecution keep the stored mode: no PUT.
	noExec := writeFile(t, "no-exec.json", map[string]any{"flows": rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/flows")["flows"]})
	assertNoMutation(t, func() { gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", "flows", "-f", noExec) })

	// V4-01: the step kept byte for byte under a selector that never
	// matches is dangerous: refused without a token, no PUT.
	stored := listOf(rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/flows")["flows"])
	narrowed := make([]any, 0, len(stored))

	for _, fl := range stored {
		m := objOf(fl)
		if strOf(m, "name") == runPrefix()+"flow" {
			c := map[string]any{}
			for k, v := range m {
				c[k] = v
			}

			c["selectors"] = []any{map[string]any{"type": "HTTP", "path": "/dr-never-matches", "pathOperator": "EQUALS"}}
			m = c
		}

		narrowed = append(narrowed, m)
	}

	narrowFile := writeFile(t, "narrow.json", map[string]any{"flows": narrowed, "flowExecution": cur["flowExecution"]})
	assertNoMutation(t, func() { gctl(t, "L4b.2", 2, "llm-proxy", "set", id, "--section", "flows", "-f", narrowFile) })

	// The escalation: the step removed again → dangerous, refused, no PUT.
	removeFile := writeFile(t, "remove.json", map[string]any{"flows": flows, "flowExecution": cur["flowExecution"]})
	assertNoMutation(t, func() { gctl(t, "L4b.2", 2, "llm-proxy", "set", id, "--section", "flows", "-f", removeFile) })

	if r := confirmed(t, "L4b.2", "", "llm-proxy", "set", id, "--section", "flows", "-f", removeFile, "--no-deploy"); strOf(doc(t, r), "status") != "updated" {
		t.Fatal("confirmed flows removal")
	}
}

func rawState(t *testing.T, id string) string {
	t.Helper()

	return strOf(rawObject(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(id)+"/general"), "deploymentState")
}

// llmImport (L4b.3): import the export as a renamed copy (no api.id, new
// name and path, SB-LLM-5), then reimport it (dangerous), and return its id.
func llmImport(t *testing.T, export string) string {
	t.Helper()

	var env map[string]any
	if err := json.Unmarshal([]byte(export), &env); err != nil {
		t.Fatal("export is not JSON")
	}

	name := runPrefix() + "3"
	api := objOf(env["api"])
	delete(api, "id")
	api["name"] = name

	for _, l := range listOf(api["listeners"]) {
		for _, p := range listOf(objOf(l)["paths"]) {
			objOf(p)["path"] = "/" + name + "/"
		}
	}

	for _, p := range listOf(env["plans"]) {
		delete(objOf(p), "id")
		delete(objOf(p), "apiId")
	}

	f := writeFile(t, "import.json", env)
	imp := doc(t, gctl(t, "L4b.3", 0, "llm-proxy", "import", "-f", f))
	copyID := strOf(imp, "id")
	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(copyID)+"?kind=LLM") })

	if imp["name"] != name || strOf(rawObject(t, llmBase()+"/"+url.PathEscape(copyID)), "name") != name {
		t.Fatalf("import name %v", imp["name"])
	}

	// Second run: the path and the name are taken → exit 6 at the verify.
	onlyVerifies(t, mutationsDuring(func() { gctl(t, "L4b.3", 6, "llm-proxy", "import", "-f", f) }))

	// T7: an envelope with a KEY_LESS plan is refused without a token.
	keyless := clone(t, env)
	objOf(keyless["api"])["name"] = runPrefix() + "3k"

	for _, l := range listOf(objOf(keyless["api"])["listeners"]) {
		for _, p := range listOf(objOf(l)["paths"]) {
			objOf(p)["path"] = "/" + runPrefix() + "3k/"
		}
	}

	for _, p := range listOf(keyless["plans"]) {
		objOf(p)["security"] = map[string]any{"type": "KEY_LESS"}
	}

	kf := writeFile(t, "keyless.json", keyless)
	assertNoMutation(t, func() { gctl(t, "L4b.3", 2, "llm-proxy", "import", "-f", kf) })

	api["description"] = "reimported by the gctl e2e run"
	re := writeFile(t, "reimport.json", env)

	assertNoMutation(t, func() { gctl(t, "L4b.3", 2, "llm-proxy", "reimport", copyID, "-f", re) }) // dangerous: refused without a token

	if r := confirmed(t, "L4b.3", "", "llm-proxy", "reimport", copyID, "-f", re); strOf(doc(t, r), "status") != "reimported" {
		t.Fatal("reimport")
	}

	if d := strOf(objOf(rawObject(t, llmBase()+"/"+url.PathEscape(copyID)+"/_export")["api"]), "description"); d != "reimported by the gctl e2e run" {
		t.Fatalf("reimport read-back: description %q", d)
	}

	// Second run: the stored export already holds the envelope → no call.
	assertNoMutation(t, func() {
		if r := doc(t, gctl(t, "L4b.3", 0, "llm-proxy", "reimport", copyID, "-f", re)); strOf(r, "status") != "unchanged" {
			t.Fatalf("second reimport: %v", r["status"])
		}
	})

	return copyID
}

// llmExport: the CLI export is the raw _export (same api id, name and plan
// count), and -f writes it to a new 0600 file.
func llmExport(t *testing.T, id string, ex map[string]any) {
	t.Helper()

	raw := rawObject(t, llmBase()+"/"+url.PathEscape(id)+"/_export")
	if strOf(objOf(ex["api"]), "id") != id || strOf(objOf(ex["api"]), "name") != strOf(objOf(raw["api"]), "name") ||
		len(listOf(ex["plans"])) != len(listOf(raw["plans"])) {
		t.Fatal("export differs from the raw _export")
	}

	p := filepath.Join(t.TempDir(), "export.json")
	if r := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "export", id, "-f", p)); strOf(r, "status") != "exported" {
		t.Fatalf("export -f: %v", r["status"])
	}

	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("export file: %v %v", err, st)
	}

	b, _ := os.ReadFile(p)

	var file map[string]any
	if json.Unmarshal(b, &file) != nil || strOf(objOf(file["api"]), "id") != id {
		t.Fatal("the export file is not the proxy's envelope")
	}

	gctl(t, "L4b.2", 2, "llm-proxy", "export", id, "-f", p) // an existing file is refused
}

// llmProviders: adding a model to the inline provider is a write read back
// raw; the same body again makes no PUT; attaching a credential is
// dangerous (T4): refused without a token, no PUT.
func llmProviders(t *testing.T, id string) {
	t.Helper()

	provs := listOf(rawObject(t, llmBase()+"/"+url.PathEscape(id))["providers"])
	if len(provs) != 1 {
		t.Fatalf("providers: %d", len(provs))
	}

	p0 := objOf(provs[0])
	model := runPrefix() + "lm2"
	p0["models"] = append(append([]any{}, listOf(p0["models"])...), map[string]any{"name": model})
	f := writeFile(t, "providers.json", map[string]any{"providers": provs})

	if r := doc(t, gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", "providers", "-f", f)); strOf(r, "status") != "updated" {
		t.Fatalf("set providers: %v", r["status"])
	}

	var names []string
	for _, m := range listOf(objOf(listOf(rawObject(t, llmBase()+"/"+url.PathEscape(id))["providers"])[0])["models"]) {
		names = append(names, strOf(objOf(m), "name"))
	}

	if !slices.Contains(names, model) {
		t.Fatalf("set providers read-back: models %v", names)
	}

	assertNoMutation(t, func() { gctl(t, "L4b.2", 0, "llm-proxy", "set", id, "--section", "providers", "-f", f) })

	p0["authentication"] = map[string]any{"type": "API_KEY", "apiKey": secretValue(t)}
	cred := writeFile(t, "providers-cred.json", map[string]any{"providers": provs})
	assertNoMutation(t, func() { gctl(t, "L4b.2", 2, "llm-proxy", "set", id, "--section", "providers", "-f", cred) })
}

// llmProviderCanary plants a canary API key on the inline provider in the
// shape the 4.14.3 connector schema accepts (API_KEY needs headerName and
// apiKey), proves the server stored it (raw GET), and reads it back through
// every gctl and gctl-ro surface that shows the proxy: none may print it
// (WP9-R2-06). It runs last, so the export and import above carry no
// credential.
func llmProviderCanary(t *testing.T, id string) {
	t.Helper()

	canary := secretValue(t)
	provs := listOf(rawObject(t, llmBase()+"/"+url.PathEscape(id))["providers"])
	objOf(provs[0])["authentication"] = map[string]any{"type": "API_KEY", "headerName": "x-api-key", "apiKey": canary}
	f := writeFile(t, "providers-canary.json", map[string]any{"providers": provs})

	noCanary := func(label string, r Result) {
		t.Helper()

		if strings.Contains(r.Stdout+r.Stderr, canary) {
			t.Errorf("%s prints the provider API key", label)
		}
	}

	dry := gctl(t, "WP9-R2-06", 0, "llm-proxy", "set", id, "--section", "providers", "-f", f, "--no-deploy", "--dry-run")
	noCanary("set --dry-run", dry)

	tok, _ := doc(t, dry)["confirmToken"].(string)
	noCanary("set confirmed", gctl(t, "WP9-R2-06", 0, "llm-proxy", "set", id, "--section", "providers", "-f", f, "--no-deploy", "--confirm", tok))

	if status, body := rawGet(t, llmBase()+"/"+url.PathEscape(id)); status != 200 || !strings.Contains(string(body), canary) {
		t.Fatalf("the canary was not stored (status %d): nothing below would prove redaction", status)
	}

	for _, format := range []string{"json", "yaml", "table"} {
		noCanary("llm-proxy get -o "+format, runCLI(t, "WP9-R2-06", CLIOpts{}, "gctl", "ai", "llm-proxy", "get", id, "-o", format))
	}

	for _, c := range []struct {
		bin  string
		args []string
	}{
		{"gctl", []string{"ai", "llm-proxy", "get", id, "-o", "json", "--debug"}},
		{"gctl-ro", []string{"ai", "llm-proxy", "get", id, "-o", "yaml"}},
		{"gctl", []string{"ai", "llm-proxy", "export", id, "-o", "json"}},
		{"gctl", []string{"ai", "export", "--from-console", "llm-proxy", id}},
		{"gctl-ro", []string{"apim", "api", "get", id, "-o", "json"}},
		{"gctl-ro", []string{"apim", "api", "export", id}},
	} {
		r := runCLI(t, "WP9-R2-06", CLIOpts{}, c.bin, c.args...)
		if r.Code != 0 {
			t.Errorf("%s %s: exit %d (%s)", c.bin, strings.Join(c.args[:3], " "), r.Code, errCode(r.Stderr))
		}

		noCanary(c.bin+" "+strings.Join(c.args[:3], " "), r)
	}
}

// onlyVerifies fails unless every forwarded mutation is a _verify pre-flight
// (they persist nothing): a create-type rerun stopped before the write.
func onlyVerifies(t *testing.T, m []ProxyRecord) {
	t.Helper()

	for _, r := range m {
		if !strings.Contains(r.Path, "/_verify/") {
			t.Fatalf("a second run forwarded %s %s", r.Method, r.Path)
		}
	}
}

// clone deep-copies a decoded JSON object.
func clone(t *testing.T, v map[string]any) map[string]any {
	t.Helper()

	var out map[string]any
	if err := json.Unmarshal([]byte(mustMarshal(v)), &out); err != nil {
		t.Fatal(err)
	}

	return out
}
