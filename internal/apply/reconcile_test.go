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

package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

const edgeYAML = `apiVersion: gctl.gravitee.io/v1alpha1
kind: EdgeConfiguration
spec:
  proxy:
    apps: [{name: a, domains: [a.example.com]}]
    dnsDomains: []
    routes: []
`

// EdgeConfiguration is always dangerous; its dry run is _validate (FAIL and
// NOT_MET is severe, other NOT_MET outcomes are warnings); it is never
// created nor deleted.
func TestEdgeConfigurationReconcile(t *testing.T) {
	stack := newMemStack()
	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"e.yaml": edgeYAML}))

	it := res.Items[0]
	if it.Action != ActionUpdate || it.Tier != cmdmeta.TierDangerous || it.Reconcile != ReconcileClient {
		t.Fatalf("item = %+v", it)
	}

	if err := e.ServerDryRun(res); err != nil {
		t.Fatal(err)
	}

	if len(it.Findings.Severe) != 1 || len(it.Findings.Warning) != 1 {
		t.Fatalf("findings = %+v", it.Findings)
	}

	want := "POST " + gammaEnv + "modules/edge/configuration/_validate"
	if got := mutating(rec); len(got) != 1 || got[0] != want {
		t.Fatalf("dry run calls = %v", got)
	}

	if stack.edge["gatewayUrl"] != "https://gw.example.com" {
		t.Fatal("the validate call changed the configuration")
	}

	// The PUT keeps the locked URLs the manifest leaves out.
	e.Run(res, false)

	if it.Status != StatusApplied || stack.edge["gatewayUrl"] != "https://gw.example.com" ||
		stack.edge["reactorUrl"] != "https://reactor.example.com" || stack.edge["proxy"] == nil {
		t.Fatalf("status %s, edge after the PUT = %v", it.Status, stack.edge)
	}

	d, drec := engineOn(stack)
	dres := NewResult("ai delete", res0())

	if err := d.PlanDelete(loadYAML(t, map[string]string{"e.yaml": edgeYAML}), dres); err != nil {
		t.Fatal(err)
	}

	d.RunDelete(dres, false)

	if dres.Items[0].Action != ActionNoop || len(mutating(drec)) != 0 {
		t.Fatalf("edge delete = %s, writes %v", dres.Items[0].Action, mutating(drec))
	}
}

func TestAuthProfileUpdateNeverSendsCredentials(t *testing.T) {
	t.Setenv("DR_TEST_TOKEN2", "a-synthetic-token-value-002")
	t.Cleanup(redact.ResetKnown)

	files := map[string]string{
		"c.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: cred\nstrategy: BEARER\n" +
			"credentials: {type: bearer, token: {valueFrom: {env: DR_TEST_TOKEN2}}}\n",
	}

	stack := newMemStack()
	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, files))
	e.Run(res, false)

	if res.Summary.Failed != 0 {
		t.Fatalf("failed: %s", res.Items[0].Error)
	}

	// The profile update never sends credentials (rotation is
	// `gctl ai auth-profile rotate`, D).
	files["c.yaml"] = strings.Replace(files["c.yaml"], "strategy: BEARER", "strategy: BEARER\nserviceId: svc", 1)

	e2, rec2 := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, files))
	e2.Run(res2, false)

	if len(mutating(rec2)) == 0 {
		t.Fatal("the changed profile was not written")
	}

	profile := stack.modules["modules/aim/auth-profiles"][0]
	if _, sent := profile["credentials"]; sent {
		t.Fatal("an auth-profile update sent the credentials")
	}
}

// AiWorkspace is parked with `ai workspace`: it is not a reconcile kind
// and has no backend, so a manifest naming it is an unknown kind.
func TestAiWorkspaceIsNotAnApplyKind(t *testing.T) {
	if reconcileKindByName("AiWorkspace") != nil {
		t.Fatal("AiWorkspace is still a reconcile kind")
	}

	if _, ok := NewBackends(nil)["AiWorkspace"]; ok {
		t.Fatal("AiWorkspace still has a backend")
	}
}

func TestFindRefusesAmbiguousKeys(t *testing.T) {
	stack := newMemStack()
	stack.modules["modules/aim/workflow-tools"] = []map[string]any{{"id": "1", "name": "dup"}, {"id": "2", "name": "dup"}}

	e, _ := engineOn(stack)
	set, _ := Load([]string{"-"}, strings.NewReader("apiVersion: gctl.gravitee.io/v1alpha1\nkind: WorkflowTool\nname: dup\n"))

	if err := e.Plan(set, NewResult("ai apply", res0())); err == nil || !strings.Contains(err.Error(), "share") {
		t.Fatalf("err = %v", err)
	}
}

func TestExportStripsStatusAndNamesMaskedPaths(t *testing.T) {
	stack := newMemStack()
	stack.objects["apis/llm-1"] = map[string]any{
		"hrid": "llm-1", "id": "u1", "crossId": "c", "environmentId": "e", "errors": map[string]any{}, "name": "n",
		"endpointGroups": []any{map[string]any{"endpoints": []any{map[string]any{"configuration": map[string]any{
			"authentication": map[string]any{"apiKey": "literal-key-value-1234"}}}}}},
	}

	auto := automation.NewClient(stack, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"})

	x, err := ExportObject(auto, "ApiV4Definition", "", "llm-1")
	if err != nil {
		t.Fatal(err)
	}

	for _, k := range []string{"id", "crossId", "environmentId", "errors"} {
		if _, ok := x.Body[k]; ok {
			t.Fatalf("status field %s exported", k)
		}
	}

	out, _ := json.Marshal(x.Manifest("gko"))
	if strings.Contains(string(out), "literal-key-value-1234") || len(x.Warnings) != 1 {
		t.Fatalf("export = %s warnings %v", out, x.Warnings)
	}

	// The exported manifest re-applies as a noop (once the masked value is
	// replaced): D6.5.
	spec := x.Manifest("spec")
	delete(spec, "endpointGroups")

	data, _ := json.Marshal(spec)

	set, err := Load([]string{"-"}, strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}

	e, _ := engineOn(stack)
	if res := planOf(t, e, set); res.Changes() {
		t.Fatalf("re-apply of the export changes: %+v", res.Items[0].Diff)
	}
}

func fixtureBody(t *testing.T, name string) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "gamma", "testdata", "recorded", "4.14.3", name+".json"))
	if err != nil {
		t.Fatal(err)
	}

	var fx struct {
		Body json.RawMessage `json:"body"`
	}

	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}

	return fx.Body
}

func TestFromConsole(t *testing.T) {
	const uuid = "6c530064-0b2c-4004-9300-640b2ca00499"

	mcp := fixtureBody(t, "aim.mcp-proxy.proxy")
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		switch {
		case strings.Contains(p, "/automation/") && strings.Contains(p, "hridContainsUUID=true"):
			return []byte(`{"hrid": null, "id": "` + uuid + `", "name": "Support LLM", "type": "LLM_PROXY",
				"endpointGroups": [{"endpoints": [{"configuration": {"authentication": {"apiKey": "literal-key-value-1234"}}}]}]}`), nil
		case strings.Contains(p, "/mcp-proxies/"):
			return mcp, nil
		}

		return nil, client.MapHTTPError(404, nil)
	}})

	auto := automation.NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"})

	x, err := FromConsole(auto, "llm-proxy", "", uuid, "")
	if err != nil {
		t.Fatal(err)
	}

	if x.Kind != "ApiV4Definition" || x.Key != "support-llm" || x.Body["hrid"] != "support-llm" {
		t.Fatalf("llm export = %+v", x)
	}

	warn := strings.Join(x.Warnings, "\n")
	if !strings.Contains(warn, "never adopts") || !strings.Contains(warn, "/apiKey is masked") {
		t.Fatalf("warnings = %s", warn)
	}

	if x2, err := FromConsole(auto, "mcp-proxy", "", uuid, "my-mcp"); err != nil || x2.Kind != "McpProxy" || x2.Key != "my-mcp" {
		t.Fatalf("mcp export: %v %+v", err, x2)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("an export wrote")
	}

	if _, err := FromConsole(auto, "teapot", "", uuid, ""); codeOf(err) != 2 {
		t.Fatalf("unknown type: %v", err)
	}

	if _, err := FromConsole(auto, "llm-proxy", "", "../x", ""); codeOf(err) != 2 {
		t.Fatalf("bad id: %v", err)
	}
}

// the dry run validates the proxy section, as the server
// expects; posting the whole document is a 400.
func TestEdgeValidateSendsTheProxySection(t *testing.T) {
	stack := newMemStack()
	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"e.yaml": edgeYAML}))

	if err := e.ServerDryRun(res); err != nil {
		t.Fatal(err)
	}

	if len(mutating(rec)) != 1 || len(stack.validated) != 1 {
		t.Fatalf("calls = %v", mutating(rec))
	}

	if res.Items[0].Findings.Severe == nil {
		t.Fatalf("no outcome was read: %+v", res.Items[0].Findings)
	}

	body := stack.validated[0]
	if _, whole := body["proxy"]; whole || body["apps"] == nil {
		t.Fatalf("the _validate body is not the proxy section: keys %v", sortedKeys(body))
	}

	// Without a proxy section there is nothing to validate: no request.
	e2, rec2 := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"e.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: EdgeConfiguration\nspec:\n  shadowAi: {domains: []}\n"}))

	if err := e2.ServerDryRun(res2); err != nil {
		t.Fatal(err)
	}

	if m := mutating(rec2); len(m) != 0 {
		t.Fatalf("a manifest without proxy was validated: %v", m)
	}
}

// a manifest that changes a locked URL (gatewayUrl,
// reactorUrl) is refused with exit 2 before any write, as `edge config
// apply` refuses it; leaving them out or repeating them is fine.
func TestEdgeLockedURLsAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		spec string
		ok   bool
	}{
		"gatewayUrl changed": {"  gatewayUrl: https://gw2.example.com\n", false},
		"reactorUrl changed": {"  reactorUrl: https://other.example.com\n", false},
		"gatewayUrl same":    {"  gatewayUrl: https://gw.example.com\n  proxy: {apps: [], dnsDomains: [], routes: [{path: /x}]}\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			stack := newMemStack()
			e, rec := engineOn(stack)
			set := loadYAML(t, map[string]string{"e.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: EdgeConfiguration\nspec:\n" + tc.spec})
			res := NewResult("ai apply", res0())
			err := e.Plan(set, res)

			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}

				return
			}

			if err == nil || clierr.Classify(err).Code != clierr.CodeUsage {
				t.Fatalf("err = %v, want a usage error", err)
			}

			if m := mutating(rec); len(m) != 0 {
				t.Fatalf("writes before the refusal: %v", m)
			}

			// The backend refuses too, should a caller skip the plan.
			doc := set.Docs[0]
			if _, uerr := e.Backends["EdgeConfiguration"].Update(doc, "", doc.Body); uerr == nil || len(mutating(rec)) != 0 {
				t.Fatalf("Update = %v, writes %v", uerr, mutating(rec))
			}
		})
	}
}

// an exported masked secret becomes a valueFrom.env
// placeholder, so the export loads (no APPLY-002) and plans once the named
// variable is set; --hrid on a name-keyed reconcile kind says it does not
// apply.
func TestExportedMaskedSecretsBecomeEnvPlaceholders(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const uuid = "6c530064-0b2c-4004-9300-640b2ca00499"

	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		switch {
		case strings.Contains(p, "hridContainsUUID=true"):
			return []byte(`{"id": "` + uuid + `", "name": "Support LLM", "type": "LLM_PROXY", "state": "STOPPED",
				"endpointGroups": [{"name": "g", "endpoints": [{"name": "e", "configuration": {"authentication": {"type": "API_KEY", "apiKey": "literal-key-value-1234"}}}]}]}`), nil
		case strings.Contains(p, "/providers/"):
			return []byte(`{"id": "p-1", "name": "Prov", "slug": "prov", "connection": {"targetUri": "https://user:secret-pass@llm.example.com"}}`), nil
		}

		return nil, client.MapHTTPError(404, nil)
	}})

	auto := automation.NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"})

	x, err := FromConsole(auto, "llm-proxy", "", uuid, "")
	if err != nil {
		t.Fatal(err)
	}

	const env = "SECRET_API_V4_DEFINITION_SUPPORT_LLM_ENDPOINTGROUPS_0_ENDPOINTS_0_CONFIGURATION_AUTHENTICATION_APIKEY"

	warn := strings.Join(x.Warnings, "\n")
	if !strings.Contains(warn, "valueFrom.env "+env) || !strings.Contains(warn, "/state is exported as STOPPED") {
		t.Fatalf("warnings = %s", warn)
	}

	data, err := yaml.Marshal(x.Manifest("gko"))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(data), redact.Mask) {
		t.Fatalf("the export still holds the mask:\n%s", data)
	}

	set, err := Load([]string{"-"}, strings.NewReader(string(data)))
	if err != nil {
		t.Fatalf("the export does not load: %v", err)
	}

	t.Setenv(env, "the-real-api-key-0001")

	e, _ := engineOn(newMemStack())
	if res := planOf(t, e, set); res.Items[0].Action != ActionCreate {
		t.Fatalf("plan = %+v", res.Items[0])
	}

	p, err := FromConsole(auto, "provider", "", "p-1", "other")
	if err != nil {
		t.Fatal(err)
	}

	pw := strings.Join(p.Warnings, "\n")
	if !strings.Contains(pw, "--hrid does not apply to Provider") || !strings.Contains(pw, "SECRET_PROVIDER_PROV_CONNECTION_TARGETURI") {
		t.Fatalf("provider warnings = %s", pw)
	}

	if strings.HasPrefix(placeholderEnv("", "", "/gctl/x"), "GCTL_") {
		t.Fatal("a placeholder may start with GCTL_")
	}
}

// Guardrail (live in D6b.4): a list item has no policies or version, so
// apply reads the detail to compare (a re-apply is a noop, not a diff of
// every policy); an update is a conditional PUT whose If-Match is the
// version read just before (a plain PUT answers 428); disabling a policy of
// the stored guardrail is dangerous.
func TestGuardrailReconcileIsConditional(t *testing.T) {
	g := "apiVersion: gctl.gravitee.io/v1alpha1\nkind: Guardrail\nname: g1\nspec:\n  name: g1\n  description: one\n" +
		"  phase: REQUEST\n  apiTypes: [llm-proxy]\n  resources: []\n" +
		"  policies: [{name: rule, policy: guardrail-llm-rule, enabled: true, configuration: {action: BLOCK, pattern: x}}]\n"
	stack := newMemStack()

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"g.yaml": g}))
	e.Run(res, false)

	if res.Summary.Create != 1 || res.Summary.Failed != 0 {
		t.Fatalf("create summary %+v", res.Summary)
	}

	// Re-apply: the detail is compared, so nothing is written.
	e2, rec2 := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"g.yaml": g}))
	e2.Run(res2, false)

	if res2.Summary.Noop != 1 || len(mutating(rec2)) != 0 {
		t.Fatalf("re-apply: summary %+v, writes %v", res2.Summary, mutating(rec2))
	}

	// A description change: one conditional PUT with the stored version.
	e3, rec3 := engineOn(stack)
	res3 := planOf(t, e3, loadYAML(t, map[string]string{"g.yaml": strings.Replace(g, "description: one", "description: two", 1)}))

	if res3.Tier != "write" {
		t.Fatalf("description change tier %q", res3.Tier)
	}

	e3.Run(res3, false)

	if res3.Summary.Update != 1 || res3.Summary.Failed != 0 {
		t.Fatalf("update summary %+v (%s)", res3.Summary, res3.Items[0].Error)
	}

	if got := mutating(rec3); len(got) != 1 || !strings.HasPrefix(got[0], "PUT "+gammaEnv+"guardrails/obj-") {
		t.Fatalf("update writes %v", got)
	}

	if len(stack.etags) != 1 || stack.etags[0] != `"0"` {
		t.Fatalf("If-Match values %v, want the stored version \"0\"", stack.etags)
	}

	// The next update sends the new version.
	e4, _ := engineOn(stack)
	res4 := planOf(t, e4, loadYAML(t, map[string]string{"g.yaml": strings.Replace(g, "description: one", "description: three", 1)}))
	e4.Run(res4, false)

	if res4.Summary.Update != 1 || stack.etags[1] != `"1"` {
		t.Fatalf("second update: %+v, If-Match %v", res4.Summary, stack.etags)
	}

	// A disabled policy of the stored guardrail is dangerous.
	e5, _ := engineOn(stack)
	off := strings.Replace(strings.Replace(g, "description: one", "description: three", 1), "enabled: true", "enabled: false", 1)

	if res5 := planOf(t, e5, loadYAML(t, map[string]string{"g.yaml": off})); res5.Tier != "dangerous" {
		t.Fatalf("a disabled policy plans %q, want dangerous", res5.Tier)
	}
}

func TestGuardrailETag(t *testing.T) {
	for _, tc := range []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"version": float64(7)}, `"7"`},
		{map[string]any{"version": float64(0)}, `"0"`},
		{map[string]any{}, ""},
		{map[string]any{"version": "7"}, ""},
		{map[string]any{"version": 1.5}, ""},
		{map[string]any{"version": float64(-1)}, ""},
	} {
		got, err := guardrailETag(tc.in)
		if got != tc.want || (tc.want == "") != (err != nil) {
			t.Errorf("guardrailETag(%v) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

// An environment with no edge configuration yet (404 "No edge
// configuration for environment"): the plan is a create, dangerous, whose
// reason says the first save locks gatewayUrl and reactorUrl; the confirmed
// create is the first-save PUT, after which a second diff is a noop. Any
// other 404 stays an error.
func TestEdgeConfigurationFirstSave(t *testing.T) {
	stack := newMemStack()
	stack.edge = nil

	set := func() *Set {
		return loadYAML(t, map[string]string{"e.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: EdgeConfiguration\nspec:\n" +
			"  gatewayUrl: https://gw.example.com\n  reactorUrl: https://reactor.example.com\n  shadowAi: {domains: []}\n"})
	}

	e, rec := engineOn(stack)
	res := planOf(t, e, set())

	it := res.Items[0]
	if it.Action != ActionCreate || it.Tier != cmdmeta.TierDangerous || !strings.Contains(strings.Join(it.TierReasons, "; "), edgeFirstSave) {
		t.Fatalf("item = %+v", it)
	}

	plan, err := e.ConfirmPlan(res, "ai apply")
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Items) != 1 || plan.Items[0].Method != "PUT" || !strings.Contains(plan.Items[0].Description, "first save") ||
		!strings.Contains(strings.Join(plan.Notes, "\n"), "gatewayUrl and reactorUrl lock after it") {
		t.Fatalf("plan = %+v", plan)
	}

	if got := mutating(rec); len(got) != 0 {
		t.Fatalf("the plan wrote %v", got)
	}

	e.Run(res, false)

	if it.Status != StatusApplied || stack.edge["gatewayUrl"] != "https://gw.example.com" {
		t.Fatalf("status %s (%s), edge %v", it.Status, it.Error, stack.edge)
	}

	if got := mutating(rec); len(got) != 1 || got[0] != "PUT "+gammaEnv+"modules/edge/configuration" {
		t.Fatalf("writes = %v", got)
	}

	e2, _ := engineOn(stack)
	if it2 := planOf(t, e2, set()).Items[0]; it2.Action != ActionNoop {
		t.Fatalf("second diff = %+v", it2)
	}

	// A 404 that is not "no edge configuration" (no edge module) is an error.
	other := &edgeBackend{rest: automation.NewClient(client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		return nil, client.MapHTTPError(404, []byte(`{"message":"not found"}`))
	}}), &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}).REST()}

	if _, _, ferr := other.Find(&Doc{Kind: "EdgeConfiguration"}); ferr == nil {
		t.Fatal("an unrelated 404 planned a create")
	}
}
