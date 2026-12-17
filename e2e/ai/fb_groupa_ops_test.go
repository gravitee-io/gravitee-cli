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
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// FB-35, live part. On 4.14.3 the server refuses a create whose target no
// PDP serves (exit 7) and drops a deleted PDP's target from its policies,
// so the only unserved case is 'default' (or '*') with no PDP at all, as on
// a fresh install: that path is unit-tested (cmd/ai/authz/pdpcover_test.go),
// the shared stack's default PDP must not be touched. Here: the refusal is
// recorded, a served deploy has no "not enforced" note or field (control),
// and doctor's AI-AUTHZ-001 reads the gateways' plugins and finds the PDP
// service on the stack's gateways (Gamma enabled).
func TestFB35_DeployWithoutPDPIsReported(t *testing.T) {
	requireWrite(t)

	if r, _ := jsonOut(t, "FB35", "ai", "authz", "policy", "create", "--name", runPrefix()+"fb35-x", "--type", "MCP",
		"--text-file", harmlessPolicy(t), "--target", runPrefix()+"nopdp"); r.Code != 7 {
		t.Fatalf("create with an unserved target: exit %d, want 7 (server refusal)", r.Code)
	}

	_, served := runPDP(t, "FB35", "fb35-a")
	name := runPrefix() + "fb35"

	created := authzMustJSON(t, "FB35", "ai", "authz", "policy", "create", "--name", name, "--type", "MCP",
		"--text-file", harmlessPolicy(t), "--target", served)
	id, _ := created["id"].(string)

	if id == "" {
		t.Fatal("create: no id")
	}

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/policies/"+url.PathEscape(id)); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/policies/"+url.PathEscape(id), nil)
			t.Logf("cleanup policy: %d", code)
		}
	})

	_, plan := jsonOut(t, "FB35", "ai", "authz", "policy", "deploy", id, "--dry-run")
	if notes := fmt.Sprint(plan["notes"]); strings.Contains(notes, "no PDP serves") || !strings.Contains(notes, "gravitee_gamma_enabled=true") {
		t.Fatalf("served target: notes = %s", notes)
	}

	r, out := authzConfirmedRun(t, "FB35", "ai", "authz", "policy", "deploy", id)
	if r.Code != 0 || out["policyStatus"] != "DEPLOYED" {
		t.Fatalf("deploy: exit %d %v", r.Code, out["policyStatus"])
	}

	if _, ok := out["enforced"]; ok || strings.Contains(r.Stderr, "not enforced") {
		t.Fatalf("served deploy reported as not enforced: %v %q", out["enforced"], firstLine(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if out := authzConfirmed(t, "FB35", "ai", "authz", "policy", "disable", id); out["policyStatus"] != "DISABLED" {
		t.Fatalf("disable: %v", out["policyStatus"])
	}

	if out := authzConfirmed(t, "FB35", "ai", "authz", "policy", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}

	dr, doc := jsonOut(t, "FB35", "ai", "doctor", "--check", "AI-AUTHZ-001")
	checks, _ := doc["checks"].([]any)

	t.Logf("doctor AI-AUTHZ-001: exit %d, %d finding(s)", dr.Code, len(checks))

	for _, c := range checks {
		m, _ := c.(map[string]any)
		if res, _ := m["resource"].(map[string]any); res != nil && res["kind"] == "Gateway" {
			t.Fatalf("a gateway of the stack is reported without the PDP service: %v", m["message"])
		}
	}

	if len(checks) == 0 {
		t.Fatal("doctor: no AI-AUTHZ-001 finding")
	}
}

// FB-02, live control: on the shared stack (Gamma enabled) capabilities has
// no gammaDisabled and AI-MOD-001 passes. The disabled path is unit-tested
// (cmd/ai/version/gamma_disabled_test.go): the stack must not be changed.
func TestFB02_GammaEnabledControl(t *testing.T) {
	requireLive(t)

	caps := authzMustJSON(t, "FB02", "ai", "capabilities")
	if _, ok := caps["gammaDisabled"]; ok {
		t.Fatalf("gammaDisabled on a Gamma-enabled stack: %v", caps["notes"])
	}

	_, doc := jsonOut(t, "FB02", "ai", "doctor", "--check", "AI-MOD-001")
	checks, _ := doc["checks"].([]any)

	for _, c := range checks {
		if m, _ := c.(map[string]any); m["status"] != "pass" {
			t.Fatalf("AI-MOD-001 = %v", m)
		}
	}
}

// FB-31: without --kind, a resource plugin id is found as a resource (get
// and schema), with a note naming the kind; --kind policy still answers 404.
func TestFB31_PluginAnyKind(t *testing.T) {
	requireLive(t)

	for _, verb := range []string{"get", "schema"} {
		r, out := jsonOut(t, "FB31", "ai", "plugin", verb, "oauth2-am-resource")
		if r.Code != 0 || out == nil || !strings.Contains(r.Stderr, "found as kind resource") {
			t.Fatalf("%s: exit %d stderr %q", verb, r.Code, firstLine(r.Stderr))
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	if r, _ := jsonOut(t, "FB31", "ai", "plugin", "get", "oauth2-am-resource", "--kind", "policy"); r.Code != 5 {
		t.Fatalf("--kind policy: exit %d, want 5", r.Code)
	}
}

// FB-37: a Compose service name with '_' is refused client-side (exit 2,
// no request), where the server would answer "Endpoint must have a host".
func TestFB37_UnderscoreHostRefusedClientSide(t *testing.T) {
	requireLive(t)

	before := len(requestsOf(t))

	r, _ := jsonOut(t, "FB37", "ai", "mcp-server", "import", "--url", "http://mcp_tenant_a:8080/mcp", "--name", runPrefix()+"fb37", "--dry-run")
	if r.Code != 2 || !strings.Contains(r.Stderr, "contains '_'") {
		t.Fatalf("exit %d stderr %q", r.Code, firstLine(r.Stderr))
	}

	if n := len(requestsOf(t)) - before; n != 0 {
		t.Fatalf("%d request(s) sent", n)
	}
}

// FB-42: a first page of a longer observe search says "showing N of TOTAL"
// on stderr; truncated stays false (it means --all hit its cap).
func TestFB42_PartialPageIsNamed(t *testing.T) {
	requireN1(t)

	r, out := jsonOut(t, "FB42", "ai", "observe", "decisions", "--since", "30d")
	if r.Code != 0 || out == nil {
		t.Skipf("observe decisions unavailable here: exit %d", r.Code)
	}

	data, _ := out["data"].([]any)
	pg, _ := out["pagination"].(map[string]any)
	total, _ := pg["totalCount"].(float64)

	if int(total) <= len(data) {
		t.Skipf("only %d decision(s) in 30 days: no partial page to check", int(total))
	}

	if !strings.Contains(r.Stderr, fmt.Sprintf("showing %d of %d", len(data), int(total))) || out["truncated"] != false {
		t.Fatalf("stderr %q truncated %v", firstLine(r.Stderr), out["truncated"])
	}
}

// FB-44: apim instance list -o json gives heartbeatAgeSeconds and stale.
func TestFB44_InstanceHeartbeatFields(t *testing.T) {
	requireLive(t)

	r, out := apimJSON(t, "FB44", "instance", "list")
	if r.Code != 0 || out == nil {
		t.Fatalf("exit %d", r.Code)
	}

	data, _ := out["data"].([]any)
	if len(data) == 0 {
		t.Skip("no running gateway instance")
	}

	for _, it := range data {
		m, _ := it.(map[string]any)
		age, ok := m["heartbeatAgeSeconds"].(float64)

		if !ok || age < 0 || m["stale"] != (age > 30) {
			t.Fatalf("instance %v: heartbeatAgeSeconds %v stale %v", m["id"], m["heartbeatAgeSeconds"], m["stale"])
		}
	}
}
