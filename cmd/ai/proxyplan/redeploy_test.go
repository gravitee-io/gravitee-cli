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

package proxyplan_test

import (
	"reflect"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// plan publish and the proxy's deployment (R2-C16): 4.14.3 leaves a
// DEPLOYED proxy NEED_REDEPLOY after a plan publish (spikes.md WP11-R2S1).

const deployHint = "gctl ai mcp-proxy deploy a1"

func publishArgs(extra ...string) []string {
	return append([]string{"plan", "publish", "--api", api, "p2"}, extra...)
}

// Without --deploy: the plan says the publish leaves the proxy
// NEED_REDEPLOY, nothing is deployed, the result carries the state and a
// warning names the deploy leaf.
func TestPublishWithoutDeployWarns(t *testing.T) {
	st := newStore()

	dry := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--dry-run", "-o", "json")...)
	if dry.Err != nil || !strings.Contains(dry.Stdout, "leaves the proxy NEED_REDEPLOY") ||
		!strings.Contains(dry.Stdout, deployHint) {
		t.Fatalf("dry run: %v %s", dry.Err, dry.Stdout)
	}

	srv := st.server("MCP_PROXY")

	r := aioptest.Run(t, srv, publishArgs("-o", "json")...)
	if r.Err != nil || aioptest.DecodeJSON(t, r)["deploymentState"] != "NEED_REDEPLOY" {
		t.Fatalf("publish: %v %s", r.Err, r.Stdout)
	}

	if !strings.Contains(r.Stderr, "Warning: ") || !strings.Contains(r.Stderr, deployHint) || strings.Contains(r.Stdout, "Warning") {
		t.Fatalf("stderr %q", r.Stderr)
	}

	if want := []string{"POST " + plansP + "/p2/_publish"}; !reflect.DeepEqual(srv.Mutating(), want) || len(st.labels) != 0 {
		t.Fatalf("writes %v labels %v", srv.Mutating(), st.labels)
	}

	// Re-run: unchanged, 0 writes, the state and the warning again; with
	// --deploy too (the pending change may not be this publish alone).
	for _, extra := range [][]string{nil, {"--deploy"}} {
		srv = st.server("MCP_PROXY")

		r = aioptest.Run(t, srv, publishArgs(append(extra, "-o", "json")...)...)
		out := aioptest.DecodeJSON(t, r)

		if r.Err != nil || out["status"] != "unchanged" || out["deploymentState"] != "NEED_REDEPLOY" ||
			len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, deployHint) {
			t.Fatalf("re-run %v: %v %v %q", extra, r.Err, srv.Mutating(), r.Stderr)
		}
	}
}

// --deploy on a DEPLOYED proxy: publish, read back, deploy, read the state
// again; the result is DEPLOYED with no warning.
func TestPublishDeployDeploys(t *testing.T) {
	st := newStore()

	dry := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--deploy", "--dry-run", "-o", "json")...)
	plan := aioptest.DecodeJSON(t, dry)

	items, _ := plan["items"].([]any)
	if dry.Err != nil || plan["tier"] != "write" || len(items) != 2 || !strings.Contains(dry.Stdout, "{V2}/apis/a1/deployments") {
		t.Fatalf("dry run: %v %s", dry.Err, dry.Stdout)
	}

	srv := st.server("MCP_PROXY")

	r := aioptest.Run(t, srv, publishArgs("--deploy", "-o", "json")...)
	want := []string{readAPI, readPlans, readGeneral, "POST " + plansP + "/p2/_publish", readPlans, readGeneral,
		"POST " + deployP, readGeneral}

	if r.Err != nil || !reflect.DeepEqual(srv.Calls(), want) {
		t.Fatalf("calls: %v\n got %v\nwant %v", r.Err, srv.Calls(), want)
	}

	out := aioptest.DecodeJSON(t, r)
	if out["deploymentState"] != "DEPLOYED" || out["state"] != "PUBLISHED" || r.Stderr != "" ||
		!reflect.DeepEqual(st.labels, []string{"gctl ai plan publish"}) {
		t.Fatalf("result %v stderr %q labels %v", out, r.Stderr, st.labels)
	}
}

// --deploy on a proxy that already had a pending change: no deploy (it
// would publish that change too); the plan and the warning say so.
func TestPublishDeployKeepsAnEarlierPendingChange(t *testing.T) {
	st := newStore()
	st.state = "NEED_REDEPLOY"

	dry := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--deploy", "--dry-run", "-o", "json")...)
	if items, _ := aioptest.DecodeJSON(t, dry)["items"].([]any); len(items) != 1 ||
		!strings.Contains(dry.Stdout, "not deployed afterwards") {
		t.Fatalf("dry run: %s", dry.Stdout)
	}

	srv := st.server("MCP_PROXY")

	r := aioptest.Run(t, srv, publishArgs("--deploy", "-o", "json")...)
	if r.Err != nil || aioptest.DecodeJSON(t, r)["deploymentState"] != "NEED_REDEPLOY" || len(st.labels) != 0 ||
		len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, deployHint) {
		t.Fatalf("publish: %v %v %q", r.Err, srv.Mutating(), r.Stderr)
	}
}

// A deploy that does not end DEPLOYED is a read-back mismatch (exit 6); a
// failing deploy is its error (500 → exit 9).
func TestPublishDeployReadBack(t *testing.T) {
	st := newStore()
	st.stuck = true

	if r := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--deploy")...); r.Code != 6 {
		t.Fatalf("stuck deploy: exit %d", r.Code)
	}

	st = newStore()
	st.deployFail = 500

	if r := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--deploy")...); r.Code != 9 {
		t.Fatalf("failing deploy: exit %d", r.Code)
	}

	st = newStore()
	st.generalFail = 403
	srv := st.server("MCP_PROXY")

	if r := aioptest.Run(t, srv, publishArgs("--deploy")...); r.Code != 4 || len(srv.Mutating()) != 0 {
		t.Fatalf("state read refused: exit %d writes %v", r.Code, srv.Mutating())
	}
}

// Escalation fixture: a keyless publish with --deploy is dangerous and
// plans the deploy; the token of the plan without --deploy does not confirm
// it (the plan differs), the token of its own plan does.
func TestPublishDeployConfirmation(t *testing.T) {
	st := newStore()
	st.plans[1]["security"] = map[string]any{"type": "KEYLESS"}

	plain := aioptest.Token(t, aioptest.Run(t, st.server("MCP_PROXY"), publishArgs()...))
	srv := st.server("MCP_PROXY")

	if r := aioptest.Run(t, srv, publishArgs("--deploy", "--confirm", plain)...); r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Fatalf("token without --deploy: exit %d writes %v", r.Code, srv.Mutating())
	}

	refusal := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--deploy")...)
	if refusal.Code != 2 || aioptest.PlanTier(t, refusal) != "dangerous" {
		t.Fatalf("refusal: exit %d", refusal.Code)
	}

	r := aioptest.Run(t, st.server("MCP_PROXY"), publishArgs("--deploy", "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
	if r.Err != nil || aioptest.DecodeJSON(t, r)["deploymentState"] != "DEPLOYED" {
		t.Fatalf("confirmed: %v %s", r.Err, r.Stdout)
	}
}

// The warning names the deploy leaf of the proxy's own type.
func TestPublishWarningNamesTheProxyType(t *testing.T) {
	for apiType, coll := range map[string]string{"LLM_PROXY": "llm-proxies", "A2A_PROXY": "a2a-proxies"} {
		srv := aioptest.New().JSON("GET", apiP, `{"type":"`+apiType+`"}`).
			JSON("GET", aioptest.AIMBase+"/"+coll+"/a1/plans", `[{"id":"p2","status":"PUBLISHED"}]`).
			JSON("GET", generalP, `{"deploymentState":"NEED_REDEPLOY"}`)

		r := aioptest.Run(t, srv, publishArgs("-o", "json")...)
		if want := "gctl ai " + strings.TrimSuffix(coll, "ies") + "y deploy a1"; r.Err != nil || !strings.Contains(r.Stderr, want) {
			t.Errorf("%s: %v %q", apiType, r.Err, r.Stderr)
		}
	}
}

// --deploy belongs to publish only.
func TestDeployFlagIsPublishOnly(t *testing.T) {
	for _, verb := range []string{"deprecate", "close"} {
		srv := newStore().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, "plan", verb, "--api", api, "p1", "--deploy"); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s --deploy: exit %d calls %v", verb, r.Code, srv.Calls())
		}
	}
}
