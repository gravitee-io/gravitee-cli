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
	"net/url"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

// The files load in name order (sub, api, app); apply runs in rank order,
// and the second apply of the same files sends zero writes (D6.4 / D6b.2).
func TestApplyRunsInRankOrderAndASecondRunMakesZeroWrites(t *testing.T) {
	stack := newMemStack()
	files := map[string]string{"a-sub.yaml": subYAML, "b-api.yaml": apiYAML, "c-app.yaml": appYAML}

	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, files))

	var kinds []string
	for _, it := range res.Items {
		kinds = append(kinds, it.Kind+":"+it.Action)
	}

	if got := strings.Join(kinds, ","); got != "Application:create,ApiV4Definition:create,Subscription:create" {
		t.Fatalf("plan order = %s", got)
	}

	if m := mutating(rec); len(m) != 0 {
		t.Fatalf("planning wrote: %v", m)
	}

	e.Run(res, false)

	want := []string{
		"PUT " + autoBase + "applications",
		"PUT " + autoBase + "apis",
		"PUT " + autoBase + "apis/llm-1/subscriptions",
	}
	if got := mutating(rec); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("writes =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if res.Summary.Create != 3 || res.Summary.Failed != 0 {
		t.Fatalf("summary = %+v", res.Summary)
	}

	// The parent field is gctl's: it is never sent to the server.
	if _, sent := stack.objects["apis/llm-1/subscriptions/sub-1"]["apiHrid"]; sent {
		t.Fatal("the subscription PUT carried apiHrid")
	}

	stack.objects["apis/llm-1/subscriptions/sub-1"]["apiHrid"] = "llm-1" // the server state reports it

	e2, rec2 := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, files))

	if res2.Summary.Noop != 3 || res2.Changes() {
		t.Fatalf("second plan = %+v", res2.Summary)
	}

	e2.Run(res2, false)

	if m := mutating(rec2); len(m) != 0 {
		t.Fatalf("an unchanged apply wrote: %v", m)
	}
}

// Spike SB-AUTO-1: the server ignores dryRun on subscriptions and persists,
// so the server dry run is never sent for a Subscription.
func TestServerDryRunSkipsKindsWithoutOne(t *testing.T) {
	stack := newMemStack()
	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": appYAML, "b.yaml": apiYAML, "c.yaml": subYAML}))

	if err := e.ServerDryRun(res); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"PUT " + autoBase + "applications?dryRun=true",
		"PUT " + autoBase + "apis?dryRun=true",
	}
	if got := mutating(rec); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("dry-run writes =\n%s", strings.Join(got, "\n"))
	}

	if len(stack.objects) != 0 {
		t.Fatalf("a dry run persisted %d objects", len(stack.objects))
	}

	if !strings.Contains(strings.Join(res.Notes, "\n"), "Subscription") {
		t.Fatalf("no note for the subscription: %v", res.Notes)
	}
}

func TestSevereFindingsAreReportedAndStopTheRun(t *testing.T) {
	stack := newMemStack()
	bad := strings.Replace(apiYAML, "name: llm-1\n", "name: llm-1\nx-severe: true\n", 1)

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": appYAML, "b.yaml": bad, "c.yaml": subYAML}))

	if err := e.ServerDryRun(res); err != nil {
		t.Fatal(err)
	}

	if res.Summary.Severe != 1 || len(res.Items[1].Findings.Severe) != 1 {
		t.Fatalf("severe = %+v / %+v", res.Summary, res.Items[1].Findings)
	}

	// A real run stops at the failing item; the rest is skipped.
	e2, _ := engineOn(newMemStack())
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": appYAML, "b.yaml": bad, "c.yaml": subYAML}))
	e2.Run(res2, false)

	if got := res2.Items[1].Status + "," + res2.Items[2].Status; got != StatusFailed+","+StatusSkipped {
		t.Fatalf("statuses = %s", got)
	}

	if clierr.Classify(res2.FirstError()).Code != clierr.CodeInvalid {
		t.Fatalf("first error = %v", res2.FirstError())
	}

	// --continue-on-error goes on after the failure.
	badApp := strings.Replace(appYAML, "description: consumer\n", "description: consumer\n  x-severe: true\n", 1)

	e3, _ := engineOn(newMemStack())
	res3 := planOf(t, e3, loadYAML(t, map[string]string{"a.yaml": badApp, "b.yaml": apiYAML}))
	e3.Run(res3, true)

	if res3.Items[0].Status != StatusFailed || res3.Items[1].Status != StatusApplied {
		t.Fatalf("continue-on-error: %s, %s", res3.Items[0].Status, res3.Items[1].Status)
	}
}

func TestUpdateDiffMasksSecretPaths(t *testing.T) {
	stack := newMemStack()
	stack.objects["apis/llm-1"] = map[string]any{
		"hrid": "llm-1", "name": "old-name", "id": "u1",
		"endpointGroups": []any{map[string]any{"name": "g", "endpoints": []any{map[string]any{"name": "e",
			"configuration": map[string]any{"authentication": map[string]any{"apiKey": "old-literal-value-123"}}}}}},
	}

	doc := `kind: ApiV4Definition
hrid: llm-1
name: new-name
endpointGroups: [{name: g, endpoints: [{name: e, configuration: {authentication: {apiKey: "new-literal-value-456"}}}]}]
`

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": doc}))

	it := res.Items[0]
	if it.Action != ActionUpdate || len(it.Diff) != 2 {
		t.Fatalf("item = %s %+v", it.Action, it.Diff)
	}

	out, _ := json.Marshal(res)
	for _, secret := range []string{"old-literal-value-123", "new-literal-value-456"} {
		if strings.Contains(string(out), secret) {
			t.Fatalf("the result carries a secret value")
		}
	}

	if !strings.Contains(string(out), `"from":"old-name"`) || !strings.Contains(string(out), redact.Mask) {
		t.Fatalf("diff = %s", out)
	}

	// APPLY-005 warned about the literal secret.
	if len(it.Lint) == 0 || it.Lint[0].Rule != "APPLY-005" || it.Lint[0].Severity != SeverityWarning {
		t.Fatalf("lint = %+v", it.Lint)
	}
}

func TestRefsArePendingInThePlanAndResolvedAtRun(t *testing.T) {
	stack := newMemStack()
	files := map[string]string{
		"a.yaml": `apiVersion: gctl.gravitee.io/v1alpha1
kind: Provider
name: prov
slug: prov
connection: {type: openai-compatible, targetUri: https://llm.example.com/v1}
authProfileId: {valueFrom: {ref: {kind: AuthProfile, name: cred, field: id}}}
models: [{name: m1, taskType: CHAT, pricingOverride: {currency: USD, inputPer1M: 1, outputPer1M: 2}}]
`,
		"b.yaml": `apiVersion: gctl.gravitee.io/v1alpha1
kind: AuthProfile
name: cred
strategy: BEARER
credentials: {type: bearer, token: {valueFrom: {env: DR_TEST_TOKEN}}}
`,
	}

	t.Setenv("DR_TEST_TOKEN", "a-synthetic-token-value-000")
	t.Cleanup(redact.ResetKnown)

	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, files))

	if res.Items[0].Kind != "AuthProfile" || res.Items[1].Kind != "Provider" {
		t.Fatalf("order = %s, %s", res.Items[0].Kind, res.Items[1].Kind)
	}

	if len(res.Items[1].PendingRefs) != 1 {
		t.Fatalf("pending = %v", res.Items[1].PendingRefs)
	}

	// The env secret is registered with the scrubber before any request.
	if !strings.Contains(string(redact.ScrubKnown([]byte("x a-synthetic-token-value-000"))), redact.Mask) {
		t.Fatal("the valueFrom.env secret is not registered")
	}

	e.Run(res, false)

	if res.Summary.Failed != 0 {
		t.Fatalf("run failed: %+v %s %s", res.Summary, res.Items[0].Error, res.Items[1].Error)
	}

	provs := stack.modules["modules/aim/providers"]
	profiles := stack.modules["modules/aim/auth-profiles"]

	if len(provs) != 1 || len(profiles) != 1 || provs[0]["authProfileId"] != profiles[0]["id"] {
		t.Fatalf("provider = %+v profiles = %+v", provs, profiles)
	}

	models, _ := provs[0]["models"].([]any)
	if m, _ := models[0].(map[string]any); m["pricingOverride"] == nil {
		t.Fatal("the model price was not written")
	}

	if !strings.Contains(strings.Join(mutating(rec), "\n"), "/models/") {
		t.Fatalf("no model price PUT: %v", mutating(rec))
	}

	// Second run: noop, zero writes (credentials are write-only and never
	// compared, models are compared by name).
	e2, rec2 := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, files))

	if res2.Changes() {
		t.Fatalf("second plan changes: %+v %+v", res2.Items[0].Diff, res2.Items[1].Diff)
	}

	e2.Run(res2, false)

	if m := mutating(rec2); len(m) != 0 {
		t.Fatalf("second run wrote %v", m)
	}
}

func TestDeleteRunsInReverseOrderAndTreatsArchivedAsAbsent(t *testing.T) {
	stack := newMemStack()
	files := map[string]string{"a.yaml": appYAML, "b.yaml": apiYAML, "c.yaml": subYAML}

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, files))
	e.Run(res, false)

	stack.objects["apis/llm-1/subscriptions/sub-1"]["apiHrid"] = "llm-1"

	d, rec := engineOn(stack)
	dres := NewResult("ai delete", res.Target)

	if err := d.PlanDelete(loadYAML(t, files), dres); err != nil {
		t.Fatal(err)
	}

	if dres.Tier != cmdmeta.TierDangerous || dres.Summary.Delete != 3 {
		t.Fatalf("delete plan = %s %+v", dres.Tier, dres.Summary)
	}

	d.RunDelete(dres, false)

	want := []string{
		"DELETE " + autoBase + "apis/llm-1/subscriptions/sub-1",
		"DELETE " + autoBase + "apis/llm-1",
		"DELETE " + autoBase + "applications/app-1",
	}
	if got := mutating(rec); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("deletes =\n%s", strings.Join(got, "\n"))
	}

	// An archived application counts as absent: a second delete sends nothing.
	stack.objects["applications/app-1"] = map[string]any{"hrid": "app-1", "status": "ARCHIVED"}

	d2, rec2 := engineOn(stack)
	dres2 := NewResult("ai delete", res.Target)

	if err := d2.PlanDelete(loadYAML(t, files), dres2); err != nil {
		t.Fatal(err)
	}

	d2.RunDelete(dres2, false)

	if dres2.Summary.Absent != 3 || len(mutating(rec2)) != 0 {
		t.Fatalf("second delete = %+v, writes %v", dres2.Summary, mutating(rec2))
	}
}

// 06 §7.6 / 05 §10.2 WP6 (b): a delete dry run never sends a DELETE below
// APIM 4.14, and on 4.14 only for the kinds whose server honours it.
func TestDeleteDryRunIsVersionGated(t *testing.T) {
	spg := `kind: SharedPolicyGroup
hrid: spg-1
name: spg-1
apiType: PROXY
phase: REQUEST
`

	for _, tc := range []struct {
		version string
		want    []string
	}{
		{"4.13.9", nil},
		{"4.14.3", []string{"DELETE " + autoBase + "shared-policy-groups/spg-1?dryRun=true"}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			stack := newMemStack()
			stack.objects["shared-policy-groups/spg-1"] = map[string]any{"hrid": "spg-1"}
			stack.objects["apis/llm-1"] = map[string]any{"hrid": "llm-1"}

			e, rec := engineOn(stack)
			e.APIMVersion = tc.version
			res := NewResult("ai delete", res0())

			if err := e.PlanDelete(loadYAML(t, map[string]string{"a.yaml": spg, "b.yaml": apiYAML}), res); err != nil {
				t.Fatal(err)
			}

			if err := e.DeleteDryRun(res); err != nil {
				t.Fatal(err)
			}

			if got := mutating(rec); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("writes = %v, want %v", got, tc.want)
			}

			if len(stack.objects) != 2 {
				t.Fatal("a delete dry run deleted an object")
			}
		})
	}
}

func TestConfirmPlanBindsBodiesAndStates(t *testing.T) {
	stack := newMemStack()
	e, _ := engineOn(stack)

	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": appYAML}))

	p1, err := e.ConfirmPlan(res, "ai apply")
	if err != nil {
		t.Fatal(err)
	}

	e2, _ := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": strings.Replace(appYAML, "consumer", "changed", 1)}))

	p2, err := e2.ConfirmPlan(res2, "ai apply")
	if err != nil {
		t.Fatal(err)
	}

	if len(p1.Items) != 1 || p1.Items[0].BodyDigest == p2.Items[0].BodyDigest {
		t.Fatalf("plans: %+v / %+v", p1.Items, p2.Items)
	}

	if p1.Items[0].Method != "PUT" || p1.Items[0].Path != autoBase+"applications" || p1.Tier != cmdmeta.TierWrite {
		t.Fatalf("plan item = %+v tier %s", p1.Items[0], p1.Tier)
	}

	if !strings.Contains(strings.Join(p1.Notes, "\n"), "origin KUBERNETES") {
		t.Fatalf("notes = %v", p1.Notes)
	}
}

// SEC-03: a server error that echoes a manifest secret (plain, JSON-escaped,
// URL-encoded) never reaches the result, because every literal secret of the
// manifest is registered with the scrubber when the item is planned.
func TestManifestSecretsAreScrubbedFromServerEchoes(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const secret = `s3cr3t/v@lue"x`

	stack := newMemStack()
	echo := &echoStack{memStack: stack, secret: secret}

	rec := client.NewRecordingClient(echo)
	e := NewEngine(automation.NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}))

	doc := "kind: McpProxy\nhrid: m-1\nproxy: {upstreamAuth: {type: BEARER, token: '" + secret + "'}}\n"
	res := planOf(t, e, loadYAML(t, map[string]string{"m.yaml": doc}))
	e.Run(res, false)

	out, _ := json.Marshal(res)
	for _, form := range []string{secret, `s3cr3t/v@lue\"x`, url.QueryEscape(secret)} {
		if strings.Contains(string(out), form) {
			t.Fatalf("an echoed form of the secret survived: %s", out)
		}
	}

	if res.Items[0].Status != StatusFailed || len(res.Items[0].Findings.Severe) == 0 {
		t.Fatalf("item = %+v", res.Items[0])
	}
}

// echoStack answers every Automation PUT with a 400 that echoes the secret.
type echoStack struct {
	*memStack
	secret string
}

func (s *echoStack) Put(p string, body any) ([]byte, error) {
	esc, _ := json.Marshal(s.secret)

	msg := `{"httpStatus":400,"message":"bad token ` + strings.Trim(string(esc), `"`) + ` / ` + url.QueryEscape(s.secret) + `",` +
		`"details":[{"message":"invalid ` + strings.Trim(string(esc), `"`) + `","location":"proxy"}]}`

	return nil, client.MapHTTPError(400, []byte(msg))
}

// Review V-02: an Automation PUT replaces the owned fields whole, so a
// manifest that leaves them out resets them. The diff names each reset
// field (a plan that shows only /version would wipe the flows) and the
// action is update, not noop; once the server holds them empty, the same
// manifest is a noop.
func TestOmittedOwnedFieldsAreDiffedAsRemovals(t *testing.T) {
	th := []any{obj("name", "th", "policy", "transform-headers", "configuration", obj("a", "b"))}
	cur := obj("hrid", "a-1", "name", "a", "version", "1", "flows", []any{obj("name", "f", "request", th)},
		"properties", []any{obj("key", "k", "value", "v")}, "responseTemplates", obj("DEFAULT", obj()),
		"labels", []any{}, "plans", []any{obj("hrid", "p", "name", "p", "security", obj("type", "API_KEY"), "flows", []any{obj("name", "pf")})})

	stack := newMemStack()
	stack.objects["apis/a-1"] = cur

	manifest := "kind: ApiV4Definition\nhrid: a-1\nname: a\nversion: \"1\"\nplans: [{hrid: p, name: p, security: {type: API_KEY}}]\n"

	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": manifest}))

	it := res.Items[0]

	var paths []string
	for _, c := range it.Diff {
		paths = append(paths, c.Path)
	}

	if it.Action != ActionUpdate || strings.Join(paths, ",") != "/flows,/properties,/responseTemplates,/plans/0/flows" {
		t.Fatalf("action %s, diff paths %v", it.Action, paths)
	}

	if m := mutating(rec); len(m) != 0 {
		t.Fatalf("planning wrote: %v", m)
	}

	// The server now holds them empty: the same manifest is a noop.
	stack.objects["apis/a-1"] = obj("hrid", "a-1", "name", "a", "version", "1", "flows", []any{}, "properties", []any{},
		"responseTemplates", obj(), "labels", []any{}, "plans", []any{obj("hrid", "p", "name", "p", "security", obj("type", "API_KEY"), "flows", []any{})})

	e2, _ := engineOn(stack)
	if res2 := planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": manifest})); res2.Items[0].Action != ActionNoop {
		t.Fatalf("second plan: %s %+v", res2.Items[0].Action, res2.Items[0].Diff)
	}

	// A studio that leaves out enableFGA turns it off: the diff says so.
	stack.objects["aim/mcp-proxies/m-1"] = obj("hrid", "m-1", "name", "m", "state", "STOPPED", "studio", obj("enableFGA", true, "tools", []any{}),
		"plans", []any{obj("name", "p")}, "flows", []any{})

	e3, _ := engineOn(stack)
	res3 := planOf(t, e3, loadYAML(t, map[string]string{"m.yaml": "kind: McpProxy\nhrid: m-1\nname: m\nstudio: {tools: []}\nplans: [{name: p}]\n"}))

	paths = nil
	for _, c := range res3.Items[0].Diff {
		paths = append(paths, c.Path)
	}

	if strings.Join(paths, ",") != "/state,/studio/enableFGA" || res3.Items[0].Tier != cmdmeta.TierDangerous {
		t.Fatalf("studio diff %v tier %s", paths, res3.Items[0].Tier)
	}
}

// Review V-04: under --continue-on-error, an item whose reference names an
// object that failed to apply fails too, and sends nothing: the PUT would
// otherwise carry the literal ${ref:…} placeholder.
func TestAFailedReferenceStopsItsDependentsUnderContinueOnError(t *testing.T) {
	stack := newMemStack()
	bad := strings.Replace(appYAML, "  description: consumer\n", "  description: consumer\n  x-severe: true\n", 1)
	dependent := `kind: ApiV4Definition
hrid: llm-1
name: llm-1
version: "1.0"
description: {valueFrom: {ref: {kind: Application, name: app-1, field: id}}}
`
	independent := "kind: Dictionary\nhrid: dict-1\nname: dict-1\ntype: MANUAL\n"

	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": bad, "b.yaml": dependent, "c.yaml": independent}))

	if len(res.Items[2].PendingRefs) != 1 {
		t.Fatalf("pending = %v", res.Items[2].PendingRefs)
	}

	e.Run(res, true)

	got := map[string]string{}
	for _, it := range res.Items {
		got[it.Kind] = it.Status
	}

	if got["Application"] != StatusFailed || got["ApiV4Definition"] != StatusFailed || got["Dictionary"] != StatusApplied {
		t.Fatalf("statuses = %v", got)
	}

	for _, c := range mutating(rec) {
		if strings.Contains(c, "/apis") {
			t.Fatalf("the dependent item was sent: %v", mutating(rec))
		}
	}

	if !strings.Contains(res.Items[2].Error, "references not resolved") {
		t.Fatalf("error = %q", res.Items[2].Error)
	}
}
