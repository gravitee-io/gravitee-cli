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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
)

// apiWithPlan is apiYAML with plan-1's validation line (none when "").
func apiWithPlan(validation string) string {
	v := ""
	if validation != "" {
		v = ", validation: " + validation
	}

	return strings.Replace(apiYAML, "security: {type: API_KEY}}", "security: {type: API_KEY}"+v+"}", 1)
}

// storedAPI puts llm-1 on the stack with plan-1 of this validation.
func storedAPI(stack *memStack, validation string) {
	plan := map[string]any{"hrid": "plan-1", "name": "plan-1", "security": map[string]any{"type": "API_KEY"}}
	if validation != "" {
		plan["validation"] = validation
	}

	stack.objects["apis/llm-1"] = map[string]any{"id": "id-llm-1", "hrid": "llm-1", "name": "llm-1", "plans": []any{plan}}
}

func itemOf(t *testing.T, res *Result, kind string) *Item {
	t.Helper()

	for _, it := range res.Items {
		if it.Kind == kind {
			return it
		}
	}

	t.Fatalf("no %s item", kind)

	return nil
}

func skipsApproval(it *Item) bool {
	return strings.Contains(strings.Join(it.TierReasons, "\n"), "this plan's approval is skipped")
}

// Spike WP6R2-1: an Automation subscription on a MANUAL plan is ACCEPTED at
// once, so its create is dangerous unless the target plan is known AUTO
// (WP11-SEC-R1-01 for apply). The plan comes from the set when declared
// there, else from one read of the API.
func TestSubscriptionOnAPlanThatIsNotAutoIsDangerous(t *testing.T) {
	cases := []struct {
		name     string
		files    map[string]string
		stored   string // validation of plan-1 on the server; "-" = no API stored
		wantTier string
		cannot   bool // the reason says the validation could not be read
	}{
		{"declared MANUAL", map[string]string{"a.yaml": apiWithPlan("MANUAL"), "b.yaml": subYAML}, "-", cmdmeta.TierDangerous, false},
		{"declared manual, any case", map[string]string{"a.yaml": apiWithPlan("manual"), "b.yaml": subYAML}, "-", cmdmeta.TierDangerous, false},
		{"declared AUTO", map[string]string{"a.yaml": apiWithPlan("AUTO"), "b.yaml": subYAML}, "-", cmdmeta.TierWrite, false},
		{"omitted on a new plan is AUTO", map[string]string{"a.yaml": apiYAML, "b.yaml": subYAML}, "-", cmdmeta.TierWrite, false},
		{"omitted keeps a stored MANUAL", map[string]string{"a.yaml": apiYAML, "b.yaml": subYAML}, "MANUAL", cmdmeta.TierDangerous, false},
		{"declared AUTO over a stored MANUAL", map[string]string{"a.yaml": apiWithPlan("AUTO"), "b.yaml": subYAML}, "MANUAL", cmdmeta.TierWrite, false},
		{"declared but not a string", map[string]string{"a.yaml": apiWithPlan("[AUTO]"), "b.yaml": subYAML}, "-", cmdmeta.TierDangerous, true},
		{"plan missing from the declared API", map[string]string{"a.yaml": strings.ReplaceAll(apiYAML, "plan-1", "plan-2"), "b.yaml": subYAML}, "-", cmdmeta.TierDangerous, true},
		{"server MANUAL", map[string]string{"b.yaml": subYAML}, "MANUAL", cmdmeta.TierDangerous, false},
		{"server AUTO", map[string]string{"b.yaml": subYAML}, "AUTO", cmdmeta.TierWrite, false},
		{"server without a validation", map[string]string{"b.yaml": subYAML}, "", cmdmeta.TierDangerous, true},
		{"server has no such API", map[string]string{"b.yaml": subYAML}, "-", cmdmeta.TierDangerous, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stack := newMemStack()
			if tc.stored != "-" {
				storedAPI(stack, tc.stored)
			}

			e, rec := engineOn(stack)
			res := planOf(t, e, loadYAML(t, tc.files))
			it := itemOf(t, res, "Subscription")

			// The result is at least the item's tier (a declared AUTO over a
			// stored MANUAL makes the API item dangerous, T2).
			if it.Action != ActionCreate || it.Tier != tc.wantTier || (tc.wantTier == cmdmeta.TierDangerous && res.Tier != tc.wantTier) {
				t.Fatalf("action %s tier %s (result %s), want create %s; reasons %v", it.Action, it.Tier, res.Tier, tc.wantTier, it.TierReasons)
			}

			if tc.wantTier == cmdmeta.TierDangerous && !skipsApproval(it) {
				t.Fatalf("reasons %v do not name the skipped approval", it.TierReasons)
			}

			if got := strings.Contains(strings.Join(it.TierReasons, "\n"), "cannot read"); got != tc.cannot {
				t.Fatalf("reasons %v: 'cannot read' = %v, want %v", it.TierReasons, got, tc.cannot)
			}

			if m := mutating(rec); len(m) != 0 {
				t.Fatalf("planning wrote: %v", m)
			}
		})
	}
}

// Only the API of the subscription is read, once, and only when the set
// does not declare it.
func TestSubscriptionEscalationReadsTheAPIOnlyWhenNotDeclared(t *testing.T) {
	stack := newMemStack()
	storedAPI(stack, "AUTO")

	e, rec := engineOn(stack)
	planOf(t, e, loadYAML(t, map[string]string{"b.yaml": subYAML}))

	want := []string{"GET " + autoBase + "apis/llm-1/subscriptions/sub-1", "GET " + autoBase + "apis/llm-1"}
	if got := callStrings(rec); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	e2, rec2 := engineOn(stack)
	planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": apiWithPlan("AUTO"), "b.yaml": subYAML}))

	for _, c := range callStrings(rec2) {
		if c == "GET "+autoBase+"apis/llm-1" {
			n := 0
			for _, d := range callStrings(rec2) {
				if d == c {
					n++
				}
			}

			if n != 1 {
				t.Fatalf("the declared API was read %d times: %v", n, callStrings(rec2))
			}
		}
	}
}

// A read error other than 404 stops the plan (no silent W).
func TestSubscriptionEscalationReadErrorFailsThePlan(t *testing.T) {
	stack := newMemStack()
	stack.failGet = map[string]bool{"apis/llm-1": true}

	e, _ := engineOn(stack)
	res := NewResult("ai apply", aicmd.Target{Context: "test", Org: "DEFAULT", Env: "DEFAULT"})

	if err := e.Plan(loadYAML(t, map[string]string{"b.yaml": subYAML}), res); err == nil {
		t.Fatal("a 500 on the API read planned anyway")
	}
}

// An update that keeps the plan skips no approval (the subscription was
// accepted when it was made); one that moves it to a MANUAL plan does.
func TestSubscriptionUpdateEscalatesOnlyOnAPlanChange(t *testing.T) {
	stack := newMemStack()
	storedAPI(stack, "MANUAL")
	stack.objects["apis/llm-1/subscriptions/sub-1"] = map[string]any{"id": "id-sub-1", "hrid": "sub-1",
		"apiHrid": "llm-1", "applicationHrid": "app-1", "planHrid": "plan-1", "endingAt": "2030-01-01T00:00:00Z"}

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"b.yaml": subYAML + "endingAt: \"2031-01-01T00:00:00Z\"\n"}))

	if it := itemOf(t, res, "Subscription"); it.Action != ActionUpdate || it.Tier != cmdmeta.TierWrite {
		t.Fatalf("same-plan update: %s %s %v", it.Action, it.Tier, it.TierReasons)
	}

	stack.objects["apis/llm-1/subscriptions/sub-1"]["planHrid"] = "plan-0"

	e2, _ := engineOn(stack)
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"b.yaml": subYAML}))

	if it := itemOf(t, res2, "Subscription"); it.Action != ActionUpdate || it.Tier != cmdmeta.TierDangerous || !skipsApproval(it) {
		t.Fatalf("plan-changing update: %s %s %v", it.Action, it.Tier, it.TierReasons)
	}

	// A noop is never escalated.
	stack.objects["apis/llm-1/subscriptions/sub-1"]["planHrid"] = "plan-1"
	delete(stack.objects["apis/llm-1/subscriptions/sub-1"], "endingAt")

	e3, _ := engineOn(stack)
	res3 := planOf(t, e3, loadYAML(t, map[string]string{"b.yaml": subYAML}))

	if it := itemOf(t, res3, "Subscription"); it.Action != ActionNoop || it.Tier != cmdmeta.TierWrite {
		t.Fatalf("noop: %s %s %v", it.Action, it.Tier, it.TierReasons)
	}
}

// A planHrid that is a pending ref cannot be checked before apply: D.
func TestSubscriptionOnAPendingPlanRefIsDangerous(t *testing.T) {
	sub := strings.Replace(subYAML, "planHrid: plan-1", "planHrid: {valueFrom: {ref: {kind: Application, name: app-1, field: hrid}}}", 1)

	e, _ := engineOn(newMemStack())
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": appYAML, "b.yaml": sub}))

	it := itemOf(t, res, "Subscription")
	if it.Tier != cmdmeta.TierDangerous || !strings.Contains(strings.Join(it.TierReasons, "\n"), "(not known before apply)") {
		t.Fatalf("pending plan ref: %s %v", it.Tier, it.TierReasons)
	}
}

// T2 (the `plan update` rule): a stored MANUAL plan that the manifest makes
// AUTO, declared or (ApiV4Definition, Automation default) omitted.
func TestPlanValidationManualToAutoIsDangerous(t *testing.T) {
	cases := []struct {
		name, api string
		want      string
	}{
		{"declared AUTO", apiWithPlan("AUTO"), cmdmeta.TierDangerous},
		{"omitted", apiYAML, cmdmeta.TierDangerous},
		{"kept MANUAL", apiWithPlan("MANUAL"), cmdmeta.TierWrite},
		{"kept manual, any case", apiWithPlan("manual"), cmdmeta.TierWrite},
		// WP6R2-SEC-01: fail closed, anything but MANUAL counts as AUTO.
		{"null", apiWithPlan("null"), cmdmeta.TierDangerous},
		{"tilde", apiWithPlan("~"), cmdmeta.TierDangerous},
		{"empty string", apiWithPlan(`""`), cmdmeta.TierDangerous},
		{"unknown value", apiWithPlan("PENDING"), cmdmeta.TierDangerous},
		{"not a string", apiWithPlan("[MANUAL]"), cmdmeta.TierDangerous},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stack := newMemStack()
			storedAPI(stack, "MANUAL")

			e, _ := engineOn(stack)
			res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": tc.api}))

			it := itemOf(t, res, "ApiV4Definition")
			reason := strings.Contains(strings.Join(it.TierReasons, "\n"), "validation MANUAL to AUTO (T2)")

			// FB-22: the stored fixture lacks the manifest's endpoints, a
			// change that is dangerous on its own, so a kept validation is
			// checked by the absence of the T2 reason, not by the tier.
			if (tc.want == cmdmeta.TierDangerous && it.Tier != tc.want) || reason != (tc.want == cmdmeta.TierDangerous) {
				t.Fatalf("tier %s reasons %v, want %s", it.Tier, it.TierReasons, tc.want)
			}
		})
	}

	// Only a declared AUTO counts for a kind whose default is not AUTO.
	d := &Doc{Kind: "McpProxy"}
	current := map[string]any{"plans": []any{map[string]any{"name": "p", "validation": "MANUAL"}}}

	if r := validationEscalations(d, current, map[string]any{"plans": []any{map[string]any{"name": "p"}}}); len(r) != 0 {
		t.Fatalf("McpProxy omitted validation escalated: %v", r)
	}

	if r := validationEscalations(d, current, map[string]any{"plans": []any{map[string]any{"name": "p", "validation": "AUTO"}}}); len(r) != 1 {
		t.Fatalf("McpProxy declared AUTO: %v", r)
	}

	// A declared key with any value but MANUAL escalates (WP6R2-SEC-01).
	for _, v := range []any{nil, "", "PENDING", 1} {
		if r := validationEscalations(d, current, map[string]any{"plans": []any{map[string]any{"name": "p", "validation": v}}}); len(r) != 1 {
			t.Fatalf("McpProxy declared %#v: %v", v, r)
		}
	}

	if r := validationEscalations(d, current, map[string]any{"plans": []any{map[string]any{"name": "p", "validation": "Manual"}}}); len(r) != 0 {
		t.Fatalf("McpProxy declared Manual escalated: %v", r)
	}
}

// WP6R2-SEC-02: an API that references a document of a higher rank than
// Subscription is planned after the Subscription. The Subscription item
// still reads the stored MANUAL plan (not "new plan, so AUTO").
func TestSubscriptionBeforeItsAPIReadsTheStoredPlan(t *testing.T) {
	theme := "kind: PortalTheme\nhrid: theme-1\nname: theme-1\ndefinition: {}\n"
	api := strings.Replace(apiYAML, "name: llm-1\n", "name: llm-1\ndescription: {valueFrom: {ref: {kind: PortalTheme, name: theme-1, field: name}}}\n", 1)

	stack := newMemStack()
	storedAPI(stack, "MANUAL")

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": api, "b.yaml": subYAML, "c.yaml": theme}))

	order := make([]string, 0, len(res.Items))
	for _, it := range res.Items {
		order = append(order, it.Kind)
	}

	if strings.Join(order, ",") != "Subscription,PortalTheme,ApiV4Definition" {
		t.Fatalf("plan order %v: the test no longer covers a Subscription planned before its API", order)
	}

	sub := itemOf(t, res, "Subscription")
	if sub.Tier != cmdmeta.TierDangerous || !skipsApproval(sub) || strings.Contains(strings.Join(sub.TierReasons, "\n"), "cannot read") {
		t.Fatalf("Subscription before its API: %s %v", sub.Tier, sub.TierReasons)
	}

	// A new API (nothing stored) still gives AUTO for an omitted validation.
	e2, _ := engineOn(newMemStack())
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": api, "b.yaml": subYAML, "c.yaml": theme}))

	if sub := itemOf(t, res2, "Subscription"); sub.Tier != cmdmeta.TierWrite {
		t.Fatalf("Subscription before a new API: %s %v", sub.Tier, sub.TierReasons)
	}
}
