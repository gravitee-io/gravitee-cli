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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Live e2e of (D6.*, D6b.*). Every object is named dr-e2e-<runid8>-…, every
// write goes through the safety proxy, and each test tears down what it
// created; the run's sweeper checks 0 leftovers.

var declarativeTokenRE = regexp.MustCompile(`gct1\.\d+\.[0-9a-f]{16}`)

// declarativeApplyResult is the part of an ApplyResult the tests read.
type declarativeApplyResult struct {
	Summary struct {
		Create, Update, Noop, Delete, Absent, Failed, Severe int
	} `json:"summary"`
	Items []struct {
		Kind     string `json:"kind"`
		Hrid     string `json:"hrid"`
		Action   string `json:"action"`
		Status   string `json:"status"`
		Tier     string `json:"tier"`
		Findings struct {
			Severe []string `json:"severe"`
		} `json:"findings"`
		Diff []struct {
			Path string `json:"path"`
		} `json:"diff"`
	} `json:"items"`
	Tier string `json:"tier"`
	Plan *struct {
		ConfirmToken string `json:"confirmToken"`
	} `json:"plan"`
}

func declarativeResult(t *testing.T, r Result) declarativeApplyResult {
	t.Helper()

	var res declarativeApplyResult
	if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil {
		t.Fatalf("stdout is not one ApplyResult (exit %d)", r.Code)
	}

	return res
}

// declarativeManifest declarativeWrites content (with RUN replaced by this run's prefix)
// into a new temp file and returns its path.
func declarativeManifest(t *testing.T, name, content string) string {
	t.Helper()

	dir := t.TempDir()
	p := filepath.Join(dir, name)

	if err := os.WriteFile(p, []byte(strings.ReplaceAll(content, "RUN-", runPrefix())), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// declarativeWrites returns the non-GET requests the current test sent.
func declarativeWrites(t *testing.T) []ProxyRecord {
	t.Helper()

	var out []ProxyRecord

	for _, r := range requestsOf(t) {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}

	return out
}

func declarativeNoBlocked(t *testing.T) {
	t.Helper()

	for _, r := range requestsOf(t) {
		if r.Blocked {
			t.Fatalf("the fence blocked %s %s", r.Method, r.Path)
		}
	}
}

func declarativeRawStatus(t *testing.T, path string) int {
	t.Helper()

	status, _ := rawGet(t, path)

	return status
}

// D6.9: a kind apply cannot declare exits 8 naming the alternative, before
// any request.
func TestD69_ImperativeKindExits8(t *testing.T) {
	requireLive(t)

	p := declarativeManifest(t, "wt.yaml", "kind: WorkflowTool\nname: RUN-wt\n")

	r := runCLI(t, "D6.9", CLIOpts{}, "gctl", "ai", "apply", "-f", p, "-o", "json")
	if r.Code != 8 || !strings.Contains(r.Stderr, "workflow-tool") {
		t.Fatalf("exit %d, want 8 naming the workflow-tool command", r.Code)
	}

	if n := len(requestsOf(t)); n != 0 {
		t.Fatalf("%d request(s) before the refusal", n)
	}
}

// D6.10 (G0-pat): gctl-ro ai schema lists every kind and describes one,
// with the module availability the raw module list gives; only GETs.
func TestD610_SchemaReads(t *testing.T) {
	requireLive(t)

	has := declarativeRawModules(t)

	r := runCLI(t, "D6.10", CLIOpts{}, "gctl-ro", "ai", "schema", "-o", "json")
	if r.Code != 0 || strings.Contains(r.Stderr, "could not be read") {
		t.Fatalf("schema exit %d (module list warning %v)", r.Code, strings.Contains(r.Stderr, "could not be read"))
	}

	var list struct {
		Data []declarativeKind `json:"data"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &list); err != nil || len(list.Data) == 0 {
		t.Fatalf("schema output is not a kind list (%d kinds)", len(list.Data))
	}

	// Kinds on APIM core need the apim module, the aim kinds aim.
	want := map[string]bool{"Application": has["apim"], "Subscription": has["apim"], "McpProxy": has["aim"]}
	for _, k := range list.Data {
		if k.Available == nil {
			t.Fatalf("%s: availability unknown", k.ID)
		}

		if w, ok := want[k.ID]; ok && *k.Available != w {
			t.Fatalf("%s available %v, the raw module list says %v", k.ID, *k.Available, w)
		}

		delete(want, k.ID)
	}

	if len(want) != 0 {
		t.Fatalf("kinds missing from the list: %v", want)
	}

	declarativeSchemaOne(t, has["apim"])

	if unknown := runCLI(t, "D6.10", CLIOpts{}, "gctl-ro", "ai", "schema", "NoSuchKind", "-o", "json"); unknown.Code == 0 {
		t.Fatal("schema of an unknown kind exited 0")
	}

	if len(requestsOf(t)) == 0 || len(declarativeWrites(t)) != 0 {
		t.Fatalf("schema sent %d request(s), %d write(s); want GETs only", len(requestsOf(t)), len(declarativeWrites(t)))
	}

	declarativeNoBlocked(t)
}

// declarativeKind is the part of a gctl ai schema entry D6.10 reads.
type declarativeKind struct {
	ID          string `json:"id"`
	ParentField string `json:"parentField"`
	Available   *bool  `json:"available"`
}

// declarativeRawModules returns the module ids of the raw Gamma module list.
func declarativeRawModules(t *testing.T) map[string]bool {
	t.Helper()

	status, body := rawGet(t, gammaBase+"/modules")
	if status != http.StatusOK {
		t.Fatalf("raw module list: %d", status)
	}

	var mods []struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(body, &mods); err != nil {
		t.Fatal("raw module list is not a list")
	}

	has := map[string]bool{}
	for _, m := range mods {
		has[m.ID] = true
	}

	return has
}

// declarativeSchemaOne: gctl-ro ai schema Subscription describes the nested kind.
func declarativeSchemaOne(t *testing.T, apim bool) {
	t.Helper()

	one := runCLI(t, "D6.10", CLIOpts{}, "gctl-ro", "ai", "schema", "Subscription", "-o", "json")

	var sub declarativeKind
	if err := json.Unmarshal([]byte(one.Stdout), &sub); one.Code != 0 || err != nil || sub.ID != "Subscription" || sub.ParentField != "apiHrid" ||
		sub.Available == nil || *sub.Available != apim {
		t.Fatalf("schema Subscription exit %d: id %q parentField %q", one.Code, sub.ID, sub.ParentField)
	}
}

// D6b.1 (G0-nonpersist): apply --dry-run of Application, Dictionary and
// SharedPolicyGroup returns the plan; only PUT ?dryRun=true is sent and no
// object exists afterwards.
func TestD6b1_DryRunPersistsNothing(t *testing.T) {
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}

	p := declarativeManifest(t, "kinds.yaml", `kind: Application
hrid: RUN-app
name: RUN-app
description: gctl ai e2e dry run; never persisted
---
kind: Dictionary
hrid: RUN-dict
name: RUN-dict
type: MANUAL
deployed: false
manual: {properties: {k1: v1}}
---
kind: SharedPolicyGroup
hrid: RUN-spg
name: RUN-spg
apiType: PROXY
phase: REQUEST
steps: []
`)

	r := runCLI(t, "D6b.1", CLIOpts{}, "gctl", "ai", "apply", "-f", p, "--dry-run", "-o", "json")
	if r.Code != 0 {
		for _, it := range declarativeResult(t, r).Items {
			t.Logf("%s: %d severe finding(s): %v", it.Kind, len(it.Findings.Severe), it.Findings.Severe)
		}

		t.Fatalf("exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	res := declarativeResult(t, r)
	if res.Summary.Create != 3 || res.Plan == nil || !declarativeTokenRE.MatchString(res.Plan.ConfirmToken) {
		t.Fatalf("summary %+v, token present %v", res.Summary, res.Plan != nil)
	}

	for _, w := range declarativeWrites(t) {
		if w.Method != http.MethodPut || !strings.Contains(w.Query, "dryRun=true") {
			t.Fatalf("a non-dry-run write was sent: %s %s?%s", w.Method, w.Path, w.Query)
		}
	}

	if n := len(declarativeWrites(t)); n != 3 {
		t.Fatalf("%d dry-run PUTs, want 3", n)
	}

	for _, path := range []string{"/applications/", "/dictionaries/", "/shared-policy-groups/"} {
		kind := map[string]string{"/applications/": "app", "/dictionaries/": "dict", "/shared-policy-groups/": "spg"}[path]
		if s := declarativeRawStatus(t, autoBase+path+runPrefix()+kind); s != http.StatusNotFound {
			t.Fatalf("%s exists after a dry run: %d", path, s)
		}
	}

	declarativeNoBlocked(t)
}

// D6.8: an invalid manifest (an LLM proxy with no model) fails the server
// pre-flight dry run with exit 7 and findings.severe, and nothing is created.
func TestD68_SevereFindingsExit7(t *testing.T) {
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}

	p := declarativeManifest(t, "bad.yaml", strings.Replace(declarativeBadLLM, "models: [{name: dr-model, inputPrice: 0, outputPrice: 0}]", "models: []", 1))

	r := runCLI(t, "D6.8", CLIOpts{}, "gctl", "ai", "apply", "-f", p, "--dry-run", "-o", "json")
	if r.Code != 7 {
		t.Fatalf("exit %d, want 7", r.Code)
	}

	res := declarativeResult(t, r)
	if res.Summary.Severe != 1 || len(res.Items[0].Findings.Severe) == 0 {
		t.Fatalf("summary %+v", res.Summary)
	}

	if s := declarativeRawStatus(t, autoBase+"/apis/"+runPrefix()+"bad"); s != http.StatusNotFound {
		t.Fatalf("the invalid API exists: %d", s)
	}
}

const declarativeBadLLM = `apiVersion: gravitee.io/v1alpha1
kind: ApiV4Definition
metadata: {name: RUN-bad}
spec:
  hrid: RUN-bad
  name: RUN-bad
  version: "1.0"
  type: LLM_PROXY
  state: STOPPED
  lifecycleState: UNPUBLISHED
  listeners: [{type: HTTP, paths: [{path: /RUN-bad/}], entrypoints: [{type: llm-proxy, qos: AUTO, configuration: {}}]}]
  endpointGroups:
    - name: default-group
      type: llm-proxy
      endpoints:
        - name: default
          type: llm-proxy
          weight: 1
          inheritConfiguration: false
          configuration:
            provider: OPEN_AI_COMPATIBLE
            target: https://llm.example.com/v1
            authentication: {type: NONE}
            models: [{name: dr-model, inputPrice: 0, outputPrice: 0}]
  plans: [{hrid: RUN-bad-plan, name: RUN-bad-plan, mode: STANDARD, status: PUBLISHED, security: {type: API_KEY}}]
`

// declarativeBundle scaffolds a template with this run's prefix.
func declarativeBundle(t *testing.T, id, template, name string) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "bundle")

	r := runCLI(t, id, CLIOpts{}, "gctl", "ai", "bundle", "init", "--template", template, "--name", name, "-f", dir, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("bundle init exit %d", r.Code)
	}

	return dir
}

// declarativeDeleteBundle runs delete -f with the token of its own dry run and
// returns the result.
func declarativeDeleteBundle(t *testing.T, id, dir string) declarativeApplyResult {
	t.Helper()

	dry := runCLI(t, id, CLIOpts{}, "gctl", "ai", "delete", "-f", dir, "--dry-run", "-o", "json")
	if dry.Code != 0 {
		t.Fatalf("delete --dry-run exit %d", dry.Code)
	}

	token := declarativeTokenRE.FindString(dry.Stdout)

	r := runCLI(t, id, CLIOpts{}, "gctl", "ai", "delete", "-f", dir, "--confirm", token, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("delete exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	return declarativeResult(t, r)
}

// D6b.2 (+ D6.1, D6.4, D6.5, D6.6, D6.7): bundle Application +
// ApiV4Definition(LLM_PROXY) + Subscription → diff → apply → each GET 200 →
// re-apply makes zero PUTs (proxy log) → export round trip → delete -f in
// reverse rank → gone.
func TestD6b2_LLMBundleRoundTrip(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "b"
	dir := declarativeBundle(t, "D6b.2", "llm-proxy", name)
	applied := false

	t.Cleanup(func() {
		if applied {
			declarativeCleanupBundle(t, dir)
		}
	})

	// D6.1: diff --exit-code is 10 and every item is a create; reads only.
	d := runCLI(t, "D6.1", CLIOpts{}, "gctl", "ai", "diff", "-f", dir, "--exit-code", "-o", "json")
	if d.Code != 10 || declarativeResult(t, d).Summary.Create != 3 {
		t.Fatalf("diff exit %d", d.Code)
	}

	if len(declarativeWrites(t)) != 0 {
		t.Fatal("diff wrote")
	}

	applied = true

	r := runCLI(t, "D6b.2", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("apply exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if res := declarativeResult(t, r); res.Summary.Create != 3 || res.Summary.Failed != 0 {
		t.Fatalf("apply summary %+v", res.Summary)
	}

	for _, p := range []string{"/applications/" + name + "-app", "/apis/" + name + "-llm", "/apis/" + name + "-llm/subscriptions/" + name + "-sub"} {
		if s := declarativeRawStatus(t, autoBase+p); s != http.StatusOK {
			t.Fatalf("GET %s: %d", p, s)
		}
	}

	if s := declarativeAPIType(t, name+"-llm"); s != "LLM_PROXY" {
		t.Fatalf("v2 type = %q", s)
	}

	// D6.4: the second apply is a noop with zero PUTs, from the proxy log.
	before := len(declarativeWrites(t))

	r2 := runCLI(t, "D6.4", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json")
	if r2.Code != 0 || declarativeResult(t, r2).Summary.Noop != 3 {
		t.Fatalf("re-apply exit %d", r2.Code)
	}

	if after := len(declarativeWrites(t)); after != before {
		t.Fatalf("the second apply sent %d write(s)", after-before)
	}

	declarativeExportRoundTrip(t, name+"-llm")

	// D6.7: delete -f in reverse rank order; the API and the subscription
	// are gone, the application is archived (server rule).
	res := declarativeDeleteBundle(t, "D6.7", dir)
	if res.Summary.Delete != 3 || res.Items[0].Kind != "Subscription" || res.Items[2].Kind != "Application" {
		t.Fatalf("delete summary %+v", res.Summary)
	}

	applied = false

	if s := declarativeRawStatus(t, autoBase+"/apis/"+name+"-llm"); s != http.StatusNotFound {
		t.Fatalf("the API survived: %d", s)
	}

	if st := declarativeAppStatus(t, name+"-app"); st != "ARCHIVED" {
		t.Fatalf("application status %q, want ARCHIVED", st)
	}

	if e := runCLI(t, "D6.7", CLIOpts{}, "gctl", "ai", "export", "ApiV4Definition", name+"-llm", "-o", "json"); e.Code != 5 {
		t.Fatalf("export after delete: exit %d, want 5", e.Code)
	}

	declarativeNoBlocked(t)
}

// declarativeExportRoundTrip: D6.5 (the export re-applies as a noop) and D6.6 (a
// changed name diffs at /name with exit 10).
func declarativeExportRoundTrip(t *testing.T, hrid string) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "export.yaml")

	e := runCLI(t, "D6.5", CLIOpts{}, "gctl", "ai", "export", "ApiV4Definition", hrid, "-f", out, "-o", "yaml")
	if e.Code != 0 {
		t.Fatalf("export exit %d", e.Code)
	}

	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("export file mode: %v", err)
	}

	d := runCLI(t, "D6.5", CLIOpts{}, "gctl", "ai", "diff", "-f", out, "--exit-code", "-o", "json")
	if d.Code != 0 || declarativeResult(t, d).Summary.Noop != 1 {
		t.Fatalf("diff of the export: exit %d", d.Code)
	}

	data, err := os.ReadFile(out) //nolint:gosec // the test's own temp file
	if err != nil {
		t.Fatal(err)
	}

	// spec.name is the last "  name: <hrid>" line (metadata.name comes first).
	text, line := string(data), "  name: "+hrid+"\n"

	i := strings.LastIndex(text, line)
	if i < 0 {
		t.Fatal("the export has no spec.name line")
	}

	changed := filepath.Join(t.TempDir(), "changed.yaml")
	if err := os.WriteFile(changed, []byte(text[:i]+"  name: "+hrid+"-renamed\n"+text[i+len(line):]), 0o600); err != nil {
		t.Fatal(err)
	}

	d2 := runCLI(t, "D6.6", CLIOpts{}, "gctl", "ai", "diff", "-f", changed, "--exit-code", "-o", "json")
	if d2.Code != 10 {
		t.Fatalf("diff of a renamed copy: exit %d, want 10", d2.Code)
	}

	res := declarativeResult(t, d2)
	if len(res.Items) != 1 || len(res.Items[0].Diff) != 1 || res.Items[0].Diff[0].Path != "/name" {
		t.Fatalf("diff = %+v", res.Items)
	}
}

func declarativeAPIType(t *testing.T, name string) string {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis?perPage=200")
	if status != http.StatusOK {
		t.Fatalf("v2 apis: %d", status)
	}

	var page struct {
		Data []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"data"`
	}

	_ = json.Unmarshal(body, &page)

	for _, a := range page.Data {
		if a.Name == name {
			return a.Type
		}
	}

	return ""
}

func declarativeAppStatus(t *testing.T, hrid string) string {
	t.Helper()

	_, body := rawGet(t, autoBase+"/applications/"+url.PathEscape(hrid))

	var app struct {
		Status string `json:"status"`
	}

	_ = json.Unmarshal(body, &app)

	return app.Status
}

// declarativeCleanupBundle deletes what a failed test left, through the fence.
func declarativeCleanupBundle(t *testing.T, dir string) {
	r := runCLI(t, "cleanup", CLIOpts{}, "gctl", "ai", "delete", "-f", dir, "--dry-run", "-o", "json")

	token := declarativeTokenRE.FindString(r.Stdout)
	if token == "" {
		t.Logf("cleanup: no token (exit %d)", r.Code)

		return
	}

	c := runCLI(t, "cleanup", CLIOpts{}, "gctl", "ai", "delete", "-f", dir, "--confirm", token, "--continue-on-error", "-o", "json")
	t.Logf("cleanup delete exit %d", c.Code)
}

// D6b.3: an ApiV4Definition of type A2A_PROXY applies, reads back as
// A2A_PROXY, and deletes.
func TestD6b3_A2AProxy(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "a"
	dir := declarativeBundle(t, "D6b.3", "a2a", name)

	t.Cleanup(func() { declarativeCleanupBundle(t, dir) })

	r := runCLI(t, "D6b.3", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json")
	if r.Code != 0 || declarativeResult(t, r).Summary.Create != 3 {
		t.Fatalf("apply exit %d", r.Code)
	}

	if typ := declarativeAPIType(t, name+"-a2a"); typ != "A2A_PROXY" {
		t.Fatalf("v2 type = %q, want A2A_PROXY", typ)
	}

	if res := declarativeDeleteBundle(t, "D6b.3", dir); res.Summary.Delete != 3 {
		t.Fatalf("delete summary %+v", res.Summary)
	}

	if s := declarativeRawStatus(t, autoBase+"/apis/"+name+"-a2a"); s != http.StatusNotFound {
		t.Fatalf("the A2A API survived: %d", s)
	}

	declarativeNoBlocked(t)
}

// D6b.5 (G0-pat): export --from-console of an existing LLM proxy is
// redacted, names what does not round-trip, and makes zero declarativeWrites.
func TestD6b5_ExportFromConsole(t *testing.T) {
	requireLive(t)

	status, body := rawGet(t, v2Base+"/apis?perPage=200")
	if status != http.StatusOK {
		t.Fatalf("v2 apis: %d", status)
	}

	var page struct {
		Data []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"data"`
	}

	_ = json.Unmarshal(body, &page)

	id := ""

	for _, a := range page.Data {
		if a.Type == "LLM_PROXY" {
			id = a.ID

			break
		}
	}

	if id == "" {
		t.Skip("external-drift: no LLM proxy on the stack to export")
	}

	r := runCLI(t, "D6b.5", CLIOpts{}, "gctl", "ai", "export", "--from-console", "llm-proxy", id, "--hrid", runPrefix()+"exported", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var m struct {
		Kind string `json:"kind"`
		Spec struct {
			Type string `json:"type"`
			Hrid string `json:"hrid"`
		} `json:"spec"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil || m.Kind != "ApiV4Definition" || m.Spec.Type != "LLM_PROXY" || m.Spec.Hrid != runPrefix()+"exported" {
		t.Fatalf("manifest kind %q type %q", m.Kind, m.Spec.Type)
	}

	if !strings.Contains(r.Stderr, "never adopts") {
		t.Fatal("no adoption warning")
	}

	// each masked secret is a valueFrom.env placeholder, so
	// the export loads; with the named variables set it diffs (a create:
	// Automation never adopts the console object) with exit 0.
	out := filepath.Join(t.TempDir(), "export.yaml")

	e := runCLI(t, "D6b.5", CLIOpts{}, "gctl", "ai", "export", "--from-console", "llm-proxy", id, "--hrid", runPrefix()+"exported", "-f", out)
	if e.Code != 0 {
		t.Fatalf("export -f exit %d", e.Code)
	}

	env := map[string]string{}
	for _, m := range declarativePlaceholderRE.FindAllStringSubmatch(e.Stderr, -1) {
		env[m[1]] = "dr-e2e-synthetic-" + declarativeItoa(len(env))
	}

	t.Logf("D6b.5: %d masked path(s) exported as valueFrom.env placeholders", len(env))

	d := runCLI(t, "D6b.5", CLIOpts{Env: env}, "gctl", "ai", "diff", "-f", out, "-o", "json")
	if d.Code != 0 {
		t.Fatalf("diff of the export: exit %d (%d placeholder(s))", d.Code, len(env))
	}

	if res := declarativeResult(t, d); len(res.Items) != 1 || res.Items[0].Action != "create" {
		t.Fatalf("diff of the export: %+v", res.Summary)
	}

	assertNoSecrets(t, d.Stdout, d.Stderr)

	if n := len(declarativeWrites(t)); n != 0 {
		t.Fatalf("%d write(s) during an export", n)
	}
}

var declarativePlaceholderRE = regexp.MustCompile(`valueFrom\.env (SECRET_[A-Z0-9_]+)`)

// D6b.7 (live regression): an ApiV4Definition PUT
// replaces flows and plans whole. A manifest that leaves out the flow
// holding an authz-pep step and the plans diffs /flows and /plans as
// removals, plans dangerous, is refused without a token (zero writes), and
// applies only with the dry-run token; the next apply is a noop.
func TestD6b7_OmittedFlowsAndPlansAreDangerous(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "o"
	dir := declarativeBundle(t, "D6b.7", "llm-proxy", name)
	api := filepath.Join(dir, "20-llm-proxy.yaml")

	for _, f := range []string{"10-application.yaml", "30-subscription.yaml"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}

	base, err := os.ReadFile(api) //nolint:gosec // the test's own temp file
	if err != nil {
		t.Fatal(err)
	}

	pep := string(base) + `  flows:
    - name: authz
      enabled: true
      selectors: [{type: HTTP, path: /, pathOperator: STARTS_WITH}]
      request:
        - name: pep
          policy: authz-pep
          enabled: true
          configuration:
            subjectExpr: "{#context.attributes['user']}"
            actionExpr: "{#request.method}"
            resourceExpr: "{#request.path}"
`

	if err := os.WriteFile(api, []byte(pep), 0o600); err != nil {
		t.Fatal(err)
	}

	applied := false

	t.Cleanup(func() {
		if applied {
			declarativeCleanupBundle(t, dir)
		}
	})

	applied = true

	r := runCLI(t, "D6b.7", CLIOpts{}, "gctl", "ai", "apply", "-f", api, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("apply with the pep flow: exit %d", r.Code)
	}

	hrid := name + "-llm"
	if n := declarativeCount(t, hrid, "flows"); n != 1 {
		t.Fatalf("flows after the first apply = %d", n)
	}

	stripped := strings.Replace(string(base), `version: "1.0"`, `version: "1.1"`, 1)
	stripped = stripped[:strings.Index(stripped, "  plans:\n")]

	if err := os.WriteFile(api, []byte(stripped), 0o600); err != nil {
		t.Fatal(err)
	}

	d := runCLI(t, "D6b.7", CLIOpts{}, "gctl", "ai", "diff", "-f", api, "-o", "json")
	if d.Code != 0 {
		t.Fatalf("diff exit %d", d.Code)
	}

	res := declarativeResult(t, d)

	paths := map[string]bool{}
	for _, c := range res.Items[0].Diff {
		paths[c.Path] = true
	}

	if !paths["/flows"] || !paths["/plans"] || !paths["/version"] || res.Items[0].Tier != "dangerous" {
		t.Fatalf("diff paths %v tier %s", paths, res.Items[0].Tier)
	}

	declarativeConfirmedReplace(t, api, hrid)

	declarativeNoBlocked(t)
}

// declarativeConfirmedReplace: the dangerous plan is refused without a token (zero
// writes, flows kept), applies with the dry-run token (flows and plans
// gone), and the next apply is a noop.
func declarativeConfirmedReplace(t *testing.T, api, hrid string) {
	t.Helper()

	before := len(declarativeWrites(t))

	if u := runCLI(t, "D6b.7", CLIOpts{}, "gctl", "ai", "apply", "-f", api, "-o", "json"); u.Code != 2 {
		t.Fatalf("an unconfirmed dangerous apply: exit %d, want 2", u.Code)
	}

	if n := len(declarativeWrites(t)) - before; n != 0 {
		t.Fatalf("an unconfirmed dangerous apply sent %d write(s)", n)
	}

	if n := declarativeCount(t, hrid, "flows"); n != 1 {
		t.Fatalf("flows after the refusal = %d", n)
	}

	dry := runCLI(t, "D6b.7", CLIOpts{}, "gctl", "ai", "apply", "-f", api, "--dry-run", "-o", "json")

	token := declarativeTokenRE.FindString(dry.Stdout)
	if dry.Code != 0 || token == "" {
		t.Fatalf("dry run exit %d", dry.Code)
	}

	if c := runCLI(t, "D6b.7", CLIOpts{}, "gctl", "ai", "apply", "-f", api, "--confirm", token, "-o", "json"); c.Code != 0 {
		t.Fatalf("confirmed apply exit %d", c.Code)
	}

	if f, p := declarativeCount(t, hrid, "flows"), declarativeCount(t, hrid, "plans"); f != 0 || p != 0 {
		t.Fatalf("after the confirmed apply: flows %d plans %d", f, p)
	}

	if again := runCLI(t, "D6b.7", CLIOpts{}, "gctl", "ai", "apply", "-f", api, "-o", "json"); again.Code != 0 || declarativeResult(t, again).Summary.Noop != 1 {
		t.Fatalf("re-apply exit %d", again.Code)
	}
}

// declarativeCount returns the length of a list field of an Automation API.
func declarativeCount(t *testing.T, hrid, field string) int {
	t.Helper()

	status, body := rawGet(t, autoBase+"/apis/"+url.PathEscape(hrid))
	if status != http.StatusOK {
		t.Fatalf("GET api: %d", status)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal("the API is not JSON")
	}

	var list []any
	_ = json.Unmarshal(m[field], &list)

	return len(list)
}
