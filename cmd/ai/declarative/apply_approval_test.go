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

package declarative

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// subscriptionOnManualPlan: the server accepts an Automation subscription
// at once, also on this MANUAL plan (spike WP6R2-1).
const subscriptionOnManualPlan = `kind: ApiV4Definition
hrid: api-1
name: api-1
version: "1.0"
type: PROXY
listeners: [{type: HTTP, paths: [{path: /api-1/}], entrypoints: [{type: http-proxy}]}]
endpointGroups: [{name: g, type: http-proxy, endpoints: [{name: e, type: http-proxy, configuration: {target: https://api.example.com}}]}]
plans: [{hrid: plan-1, name: plan-1, mode: STANDARD, status: PUBLISHED, validation: MANUAL, security: {type: API_KEY}}]
---
kind: Subscription
apiHrid: api-1
hrid: sub-1
applicationHrid: app-1
planHrid: plan-1
`

// W→D escalation (WP11-SEC-R1-01 for apply): a Subscription on a MANUAL
// plan makes the plan dangerous. No flag, a non-TTY --yes and a wrong token
// make zero writes; the dry-run token, which binds the subscription PUT,
// runs it; the rerun is a noop that needs no token and writes nothing.
func TestApplySubscriptionOnAManualPlanNeedsAToken(t *testing.T) {
	dir := writeFiles(t, map[string]string{"s.yaml": subscriptionOnManualPlan})

	for name, tc := range map[string]struct {
		args []string
		code clierr.Code
	}{
		"no flag":     {nil, clierr.CodeUsage},
		"non-tty yes": {[]string{"--yes"}, clierr.CodeUsage},
		"wrong token": {[]string{"--confirm", "gct1.1.0123456789abcdef"}, clierr.CodeConflict},
	} {
		t.Run(name, func(t *testing.T) {
			r := runCmd(t, newStore().client(), "json", nil, append([]string{"apply", "-f", dir}, tc.args...)...)
			if r.code() != tc.code || len(r.mutating()) != 0 {
				t.Fatalf("code %d (%v), writes %v", r.code(), r.err, r.mutating())
			}
		})
	}

	// A token minted for the same set on an AUTO plan (another body) does
	// not confirm the MANUAL one.
	autoDir := writeFiles(t, map[string]string{"s.yaml": strings.Replace(subscriptionOnManualPlan, "validation: MANUAL", "validation: AUTO", 1)})
	foreign := tokenRE.FindString(runCmd(t, newStore().client(), "json", nil, "apply", "-f", autoDir, "--dry-run").stdout())

	if r := runCmd(t, newStore().client(), "json", nil, "apply", "-f", dir, "--confirm", foreign); foreign == "" ||
		r.code() != clierr.CodeConflict || len(r.mutating()) != 0 {
		t.Fatalf("foreign token: code %d (%v), writes %v", r.code(), r.err, r.mutating())
	}

	st := newStore()
	dry := runCmd(t, st.client(), "json", nil, "apply", "-f", dir, "--dry-run")
	token := tokenRE.FindString(dry.stdout())

	res := decodeResult(t, dry.stdout())
	if res["tier"] != "dangerous" || token == "" || !strings.Contains(dry.stdout(), "this plan's approval is skipped") {
		t.Fatalf("dry run: tier %v token %q\n%s", res["tier"], token, dry.stdout())
	}

	if !planBinds(res, "PUT", autoBase+"apis/api-1/subscriptions", "dangerous") {
		t.Fatalf("the plan does not bind the subscription PUT as dangerous:\n%s", dry.stdout())
	}

	ok := runCmd(t, st.client(), "json", nil, "apply", "-f", dir, "--confirm", token)
	if ok.err != nil {
		t.Fatal(ok.err)
	}

	want := []string{"PUT " + autoBase + "apis?dryRun=true", "PUT " + autoBase + "apis", "PUT " + autoBase + "apis/api-1/subscriptions"}
	if strings.Join(ok.mutating(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("writes = %v", ok.mutating())
	}

	// The server reports the parent hrid on the subscription it stores.
	st.objects["apis/api-1/subscriptions/sub-1"]["apiHrid"] = "api-1"

	again := runCmd(t, st.client(), "json", nil, "apply", "-f", dir)
	if again.err != nil || len(again.mutating()) != 0 {
		t.Fatalf("rerun: %v, writes %v", again.err, again.mutating())
	}

	// The same set with an AUTO plan is a write: no token.
	if w := runCmd(t, newStore().client(), "json", nil, "apply", "-f", autoDir); w.err != nil {
		t.Fatalf("AUTO plan: %v", w.err)
	}
}

// planBinds reports whether the confirm plan of an ApplyResult has a
// request method path, and the plan's tier.
func planBinds(res map[string]any, method, path, tier string) bool {
	plan, _ := res["plan"].(map[string]any)
	if plan["tier"] != tier {
		return false
	}

	items, _ := plan["items"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		if m["method"] == method && m["path"] == path {
			return true
		}
	}

	return false
}
