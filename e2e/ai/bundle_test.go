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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// D6b.4 (live part): client-reconcile AuthProfile + Provider (declared
// models, then a price) through the module API; re-apply makes zero declarativeWrites;
// delete -f removes both. Guardrail and WorkflowTool are proved by
// TestD6b4_ReconcileGuardrailAndWorkflowTool.
func TestD6b4_ReconcileProviderStack(t *testing.T) {
	requireWrite(t)

	base := `apiVersion: gctl.gravitee.io/v1alpha1
kind: AuthProfile
metadata: {name: RUN-cred}
spec:
  name: RUN-cred
  strategy: BEARER
  credentials: {type: bearer, token: {valueFrom: {env: DR_E2E_SYNTH_TOKEN}}}
---
apiVersion: gctl.gravitee.io/v1alpha1
kind: Provider
metadata: {name: RUN-prov}
spec:
  name: RUN-prov
  slug: RUN-prov
  visibility: RESTRICTED
  connection: {type: openai-compatible, targetUri: https://llm.example.com/v1}
  authProfileId: {valueFrom: {ref: {kind: AuthProfile, name: RUN-cred, field: id}}}
  models: [{name: dr-model, taskType: CHAT}]
`
	env := map[string]string{"DR_E2E_SYNTH_TOKEN": "synthetic-e2e-token-" + runID}
	p := declarativeManifest(t, "stack.yaml", base)

	t.Cleanup(func() { declarativeCleanupReconcile(t, p, env) })

	r := runCLI(t, "D6b.4", CLIOpts{Env: env}, "gctl", "ai", "apply", "-f", p, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("apply exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if res := declarativeResult(t, r); res.Summary.Create != 2 {
		t.Fatalf("summary %+v", res.Summary)
	}

	prov := declarativeFindBy(t, gammaBase+"/modules/aim/providers", "slug", runPrefix()+"prov")
	if prov == nil {
		t.Fatal("the provider is not listed")
	}

	// The model ids live under this run's provider: register them so the
	// price PUT on …/models/{id} passes the fence.
	models, _ := prov["models"].([]any)
	for _, m := range models {
		mm, _ := m.(map[string]any)
		if id, _ := mm["id"].(string); id != "" {
			proxy.Register(id)
		}
	}

	priced := declarativeManifest(t, "priced.yaml", strings.Replace(base, "models: [{name: dr-model, taskType: CHAT}]",
		"models: [{name: dr-model, taskType: CHAT, pricingOverride: {currency: USD, inputPer1M: 1.5, outputPer1M: 2}}]", 1))

	r2 := runCLI(t, "D6b.4", CLIOpts{Env: env}, "gctl", "ai", "apply", "-f", priced, "-o", "json")
	if r2.Code != 0 || declarativeResult(t, r2).Summary.Update != 1 {
		t.Fatalf("price apply exit %d", r2.Code)
	}

	prov = declarativeFindBy(t, gammaBase+"/modules/aim/providers", "slug", runPrefix()+"prov")
	if !declarativeHasPrice(prov) {
		t.Fatal("the model price did not read back")
	}

	before := len(declarativeWrites(t))

	r3 := runCLI(t, "D6b.4", CLIOpts{Env: env}, "gctl", "ai", "apply", "-f", priced, "-o", "json")
	if r3.Code != 0 || declarativeResult(t, r3).Summary.Noop != 2 || len(declarativeWrites(t)) != before {
		t.Fatalf("re-apply exit %d, writes %d", r3.Code, len(declarativeWrites(t))-before)
	}

	res := declarativeDeleteWithEnv(t, priced, env)
	if res.Summary.Delete != 2 || res.Items[0].Kind != "Provider" {
		t.Fatalf("delete summary %+v", res.Summary)
	}

	if declarativeFindBy(t, gammaBase+"/modules/aim/providers", "slug", runPrefix()+"prov") != nil ||
		declarativeFindBy(t, gammaBase+"/modules/aim/auth-profiles", "name", runPrefix()+"cred") != nil {
		t.Fatal("an object survived the delete")
	}

	declarativeNoBlocked(t)
}

// d6b4GuardrailWorkflow is a Guardrail (platform create shape) and a
// WorkflowTool (mcp create shape: a DRAFT is stored without being
// validated or published). DESC is replaced per step.
const d6b4GuardrailWorkflow = `apiVersion: gctl.gravitee.io/v1alpha1
kind: Guardrail
metadata: {name: RUN-gr}
spec:
  name: RUN-gr
  description: DESC
  phase: REQUEST
  apiTypes: [llm-proxy]
  resources: []
  policies:
    - name: dr-e2e marker
      policy: guardrail-llm-rule
      enabled: true
      configuration: {action: BLOCK, pattern: "dr-e2e-never-matches-[0-9]{12}"}
---
apiVersion: gctl.gravitee.io/v1alpha1
kind: WorkflowTool
metadata: {name: RUN-wf}
spec:
  name: RUN-wf
  description: DESC
  draftArazzo: |
    arazzo: 1.1.0
    info: {title: RUN-wf, version: 0.1.0}
    sourceDescriptions: [{name: src, url: "apim://api/RUN-none", type: openapi}]
    workflows: [{workflowId: wf, steps: [{stepId: s1, operationId: $sourceDescriptions.src.getThing}]}]
`

// D6b.4 (Guardrail, WorkflowTool): apply creates both through the module
// APIs; the area reads (`guardrail get`, `workflow-tool get`) show them;
// a re-apply makes zero writes; a description change updates both, the
// guardrail with one conditional PUT (If-Match = the version just read,
// the server answers 428 without one) and the version grows; the next
// re-apply is a noop again; delete -f removes both (404).
func TestD6b4_ReconcileGuardrailAndWorkflowTool(t *testing.T) {
	requireWrite(t)

	v1 := declarativeManifest(t, "gw.yaml", strings.ReplaceAll(d6b4GuardrailWorkflow, "DESC", "gctl e2e v1"))

	t.Cleanup(func() { declarativeCleanupReconcile(t, v1, nil) })

	r := runCLI(t, "D6b.4", CLIOpts{}, "gctl", "ai", "apply", "-f", v1, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("apply exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if res := declarativeResult(t, r); res.Summary.Create != 2 || res.Summary.Failed != 0 {
		t.Fatalf("summary %+v", res.Summary)
	}

	gr := declarativeFindBy(t, gammaBase+"/guardrails", "name", runPrefix()+"gr")
	wf := declarativeFindBy(t, gammaBase+"/modules/aim/workflow-tools", "name", runPrefix()+"wf")

	if gr == nil || wf == nil {
		t.Fatal("an applied object is not listed")
	}

	grID, wfID := strOf(gr, "id"), strOf(wf, "id")

	// Read back through the area leaves.
	if g := doc(t, gctl(t, "D6b.4", 0, "guardrail", "get", grID)); g["description"] != "gctl e2e v1" || len(listOf(g["policies"])) != 1 {
		t.Fatalf("guardrail get: description %v, %d policies", g["description"], len(listOf(g["policies"])))
	}

	if w := doc(t, gctl(t, "D6b.4", 0, "workflow-tool", "get", wfID)); w["description"] != "gctl e2e v1" {
		t.Fatalf("workflow-tool get: description %v", w["description"])
	}

	before := len(declarativeWrites(t))

	if r2 := runCLI(t, "D6b.4", CLIOpts{}, "gctl", "ai", "apply", "-f", v1, "-o", "json"); r2.Code != 0 || declarativeResult(t, r2).Summary.Noop != 2 || len(declarativeWrites(t)) != before {
		t.Fatalf("re-apply exit %d, writes %d", r2.Code, len(declarativeWrites(t))-before)
	}

	d6b4Update(t, grID, wfID, before)

	v2 := declarativeManifest(t, "gw2.yaml", strings.ReplaceAll(d6b4GuardrailWorkflow, "DESC", "gctl e2e v2"))
	mark := len(declarativeWrites(t))

	if r4 := runCLI(t, "D6b.4", CLIOpts{}, "gctl", "ai", "apply", "-f", v2, "-o", "json"); r4.Code != 0 || declarativeResult(t, r4).Summary.Noop != 2 || len(declarativeWrites(t)) != mark {
		t.Fatalf("second re-apply exit %d, writes %d", r4.Code, len(declarativeWrites(t))-mark)
	}

	res := declarativeDeleteWithEnv(t, v2, nil)
	if res.Summary.Delete != 2 || res.Items[0].Kind != "WorkflowTool" {
		t.Fatalf("delete summary %+v", res.Summary)
	}

	for _, p := range []string{gammaBase + "/guardrails/" + url.PathEscape(grID), gammaBase + "/modules/aim/workflow-tools/" + url.PathEscape(wfID)} {
		if s := declarativeRawStatus(t, p); s != http.StatusNotFound {
			t.Fatalf("GET after delete: %d", s)
		}
	}

	declarativeNoBlocked(t)
}

// d6b4Update: a description change updates both objects; the guardrail
// with exactly one conditional PUT (200) and a new version.
func d6b4Update(t *testing.T, grID, wfID string, before int) {
	t.Helper()

	version := rawObject(t, gammaBase+"/guardrails/"+url.PathEscape(grID))["version"]
	v2 := declarativeManifest(t, "gw2.yaml", strings.ReplaceAll(d6b4GuardrailWorkflow, "DESC", "gctl e2e v2"))

	r3 := runCLI(t, "D6b.4", CLIOpts{}, "gctl", "ai", "apply", "-f", v2, "-o", "json")
	if r3.Code != 0 || declarativeResult(t, r3).Summary.Update != 2 {
		t.Fatalf("update apply exit %d (%s)", r3.Code, errCode(r3.Stderr))
	}

	puts := 0

	for _, w := range declarativeWrites(t)[before:] {
		if w.Method == http.MethodPut && strings.Contains(w.Path, "/guardrails/") {
			puts++

			if w.Status != http.StatusOK {
				t.Fatalf("guardrail PUT answered %d", w.Status)
			}
		}
	}

	after := rawObject(t, gammaBase+"/guardrails/"+url.PathEscape(grID))
	if puts != 1 || after["description"] != "gctl e2e v2" || jsonNumber(after["version"]) == jsonNumber(version) {
		t.Fatalf("guardrail update: %d PUT(s), version %v -> %v", puts, version, after["version"])
	}

	if strOf(rawObject(t, gammaBase+"/modules/aim/workflow-tools/"+url.PathEscape(wfID)), "description") != "gctl e2e v2" {
		t.Fatal("the workflow tool update did not read back")
	}
}

func declarativeHasPrice(prov map[string]any) bool {
	models, _ := prov["models"].([]any)
	for _, m := range models {
		mm, _ := m.(map[string]any)
		if po, ok := mm["pricingOverride"].(map[string]any); ok && po["inputPer1M"] != nil {
			return true
		}
	}

	return false
}

// declarativeFindBy lists an AIM collection (all pages) and returns the item
// whose field equals value, or nil.
func declarativeFindBy(t *testing.T, collection, field, value string) map[string]any {
	t.Helper()

	for page := 1; page < 50; page++ {
		status, body := rawGet(t, collection+"?page="+declarativeItoa(page)+"&perPage=100")
		if status != http.StatusOK {
			t.Fatalf("list %s: %d", collection, status)
		}

		var p struct {
			Data []map[string]any `json:"data"`
		}

		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatal("list is not JSON")
		}

		for _, it := range p.Data {
			if v, _ := it[field].(string); v == value {
				return it
			}
		}

		if len(p.Data) < 100 {
			return nil
		}
	}

	return nil
}

func declarativeItoa(i int) string {
	b, _ := json.Marshal(i)

	return string(b)
}

func declarativeDeleteWithEnv(t *testing.T, file string, env map[string]string) declarativeApplyResult {
	t.Helper()

	dry := runCLI(t, "D6b.4", CLIOpts{Env: env}, "gctl", "ai", "delete", "-f", file, "--dry-run", "-o", "json")

	r := runCLI(t, "D6b.4", CLIOpts{Env: env}, "gctl", "ai", "delete", "-f", file, "--confirm", declarativeTokenRE.FindString(dry.Stdout), "-o", "json")
	if r.Code != 0 {
		t.Fatalf("delete exit %d", r.Code)
	}

	return declarativeResult(t, r)
}

func declarativeCleanupReconcile(t *testing.T, file string, env map[string]string) {
	dry := runCLI(t, "cleanup", CLIOpts{Env: env}, "gctl", "ai", "delete", "-f", file, "--dry-run", "-o", "json")
	if tok := declarativeTokenRE.FindString(dry.Stdout); tok != "" {
		c := runCLI(t, "cleanup", CLIOpts{Env: env}, "gctl", "ai", "delete", "-f", file, "--confirm", tok, "--continue-on-error", "-o", "json")
		t.Logf("cleanup delete exit %d", c.Code)
	}
}

// EdgeConfiguration --dry-run (G0-nonpersist; X5 without the edge API,
// which discovery owns): the plan is dangerous, the dry run posts the
// unchanged proxy section to POST …/configuration/_validate and gets a
// 200 (the whole document is a 400), nothing else is written
// and the configuration is unchanged afterwards. A manifest that changes
// gatewayUrl is refused with exit 2 and no write. The
// configuration is never applied live.
func TestD6b4e_EdgeConfigurationDryRunOnlyValidates(t *testing.T) {
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}

	cfgPath := gammaBase + "/modules/edge/configuration"

	status, raw := rawGet(t, cfgPath)
	if status != http.StatusOK {
		t.Fatalf("edge configuration: %d", status)
	}

	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal("configuration is not JSON")
	}

	// A change outside the proxy section makes the item an update; the
	// proxy section itself is the live one, unchanged.
	shadow, _ := cfg["shadowAi"].(map[string]any)
	if shadow == nil {
		shadow = map[string]any{}
	}

	interval, _ := shadow["reportInterval"].(float64)
	shadow["reportInterval"] = interval + 1
	cfg["shadowAi"] = shadow

	spec, _ := json.Marshal(cfg)
	p := declarativeManifest(t, "edge.json", `{"apiVersion":"gctl.gravitee.io/v1alpha1","kind":"EdgeConfiguration","spec":`+string(spec)+`}`)

	r := runCLI(t, "D6b.4e", CLIOpts{}, "gctl", "ai", "apply", "-f", p, "--dry-run", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("exit %d, want 0", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	res := declarativeResult(t, r)
	if res.Tier != "dangerous" || res.Plan == nil || res.Plan.ConfirmToken == "" || res.Summary.Update != 1 {
		t.Fatalf("tier %q summary %+v", res.Tier, res.Summary)
	}

	validated := 0

	for _, w := range declarativeWrites(t) {
		if w.Method != http.MethodPost || !strings.HasSuffix(w.Path, "/configuration/_validate") {
			t.Fatalf("unexpected write %s %s", w.Method, w.Path)
		}

		if w.Status != http.StatusOK {
			t.Fatalf("_validate answered %d, want 200", w.Status)
		}

		validated++
	}

	if validated != 1 {
		t.Fatalf("%d _validate call(s), want 1", validated)
	}

	if _, after := rawGet(t, cfgPath); declarativeSum(after) != declarativeSum(raw) {
		t.Fatal("the edge configuration changed after a dry run")
	}

	declarativeEdgeLockRefused(t, cfg, raw)

	declarativeNoBlocked(t)
}

// declarativeEdgeLockRefused: a changed gatewayUrl is refused before
// any write (the lock holds once the URL is set).
func declarativeEdgeLockRefused(t *testing.T, cfg map[string]any, raw []byte) {
	t.Helper()

	cfgPath := gammaBase + "/modules/edge/configuration"

	if gw, _ := cfg["gatewayUrl"].(string); gw == "" {
		t.Fatal("external-drift: the stack's edge gatewayUrl is not set, the lock cannot be shown")
	}

	cfg["gatewayUrl"] = "https://gw.example.com"
	spec, _ := json.Marshal(cfg)
	locked := declarativeManifest(t, "edge-locked.json", `{"apiVersion":"gctl.gravitee.io/v1alpha1","kind":"EdgeConfiguration","spec":`+string(spec)+`}`)

	before := len(declarativeWrites(t))

	l := runCLI(t, "D6b.4e", CLIOpts{}, "gctl", "ai", "apply", "-f", locked, "--dry-run", "-o", "json")
	if l.Code != 2 || !strings.Contains(l.Stderr+l.Stdout, "locked") {
		t.Fatalf("a gatewayUrl change: exit %d, want 2", l.Code)
	}

	if n := len(declarativeWrites(t)) - before; n != 0 {
		t.Fatalf("a refused gatewayUrl change sent %d write(s)", n)
	}

	if _, after := rawGet(t, cfgPath); declarativeSum(after) != declarativeSum(raw) {
		t.Fatal("the edge configuration changed")
	}
}

func declarativeSum(b []byte) string {
	h := sha256.Sum256(b)

	return hex.EncodeToString(h[:])
}
