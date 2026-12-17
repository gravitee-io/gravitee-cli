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
	"slices"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
)

// I2 (06 §7.7): the stub-to-real wiring of the GAPL lint in apply. An
// AuthzPolicy whose policyText holds an unconditional permit fails the
// client lint with GAPL-010 before any call; --allow-broad-permit lets it
// through as a warning and makes the plan dangerous.

const broadPermitPolicy = "kind: AuthzPolicy\nhrid: broad-permit\nname: broad-permit\n" +
	"policyText: \"permit(principal, action, resource);\"\n"

const scopedPermitPolicy = "kind: AuthzPolicy\nhrid: scoped-permit\nname: scoped-permit\n" +
	"policyText: \"permit(principal, action, resource) when { context.agent == AgentIdentity::\\\"a\\\" };\"\n"

func lintFinding(it *Item, rule string) (Finding, bool) {
	i := slices.IndexFunc(it.Lint, func(f Finding) bool { return f.Rule == rule })
	if i < 0 {
		return Finding{}, false
	}

	return it.Lint[i], true
}

func TestUnconditionalPermitFailsWithGAPL010(t *testing.T) {
	stack := newMemStack()
	e, rec := engineOn(stack)

	res := NewResult("ai apply", aicmd.Target{Context: "test", Host: "https://apim.example.com", Org: "DEFAULT", Env: "DEFAULT"})
	err := e.Plan(loadYAML(t, map[string]string{"p.yaml": broadPermitPolicy}), res)

	ce, ok := clierr.As(err)
	if !ok || ce.Code != clierr.CodeInvalid {
		t.Fatalf("plan error = %v, want the client-lint refusal (invalid)", err)
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("the lint refusal made calls: %v", callStrings(rec))
	}

	if len(res.Items) != 1 {
		t.Fatalf("items = %d", len(res.Items))
	}

	f, ok := lintFinding(res.Items[0], "GAPL-010")
	if !ok || f.Severity != SeverityError {
		t.Fatalf("lint = %+v, want a GAPL-010 error", res.Items[0].Lint)
	}
}

func TestAllowBroadPermitMakesThePlanDangerous(t *testing.T) {
	stack := newMemStack()
	e, rec := engineOn(stack)
	e.Lint.AllowBroadPermit = true

	res := planOf(t, e, loadYAML(t, map[string]string{"p.yaml": broadPermitPolicy}))

	if n := len(rec.MutatingCalls()); n != 0 {
		t.Fatalf("planning made %d mutating call(s): %v", n, mutating(rec))
	}

	it := res.Items[0]

	f, ok := lintFinding(it, "GAPL-010")
	if !ok || f.Severity != SeverityWarning {
		t.Fatalf("lint = %+v, want GAPL-010 downgraded to a warning", it.Lint)
	}

	if it.Tier != cmdmeta.TierDangerous || !slices.Contains(it.TierReasons, "--allow-broad-permit (GAPL-010)") {
		t.Fatalf("tier = %s %v, want dangerous with the --allow-broad-permit reason", it.Tier, it.TierReasons)
	}

	if res.Tier != cmdmeta.TierDangerous {
		t.Fatalf("result tier = %s, want dangerous", res.Tier)
	}
}

func TestConditionalPermitHasNoGAPL010(t *testing.T) {
	stack := newMemStack()
	e, _ := engineOn(stack)

	res := planOf(t, e, loadYAML(t, map[string]string{"p.yaml": scopedPermitPolicy}))

	if _, ok := lintFinding(res.Items[0], "GAPL-010"); ok {
		t.Fatalf("a conditional permit was flagged: %+v", res.Items[0].Lint)
	}

	if slices.Contains(res.Items[0].TierReasons, "--allow-broad-permit (GAPL-010)") {
		t.Fatal("the broad-permit reason appears without the flag")
	}
}
