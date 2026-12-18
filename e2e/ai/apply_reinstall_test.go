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
	"strings"
	"testing"
)

// Live part of the reinstall fixes. Every run here is a dry run or a diff:
// apply plans the reconcile kinds from GETs only (they have no server dry
// run), so the safety proxy sees no write at all.

// An anthropic Provider (anthropicVersion, the write field) plans a create
// on the live stack with no write. When the stack holds an anthropic
// provider, its export carries anthropicVersion and a diff of that export
// against the same stack is a noop: the read-back (apiVersion) and the
// manifest compare in one shape.
func TestReinstall_AnthropicProviderDryRun(t *testing.T) {
	requireLive(t)

	p := declarativeManifest(t, "prov.yaml", `apiVersion: gctl.gravitee.io/v1alpha1
kind: Provider
metadata: {name: RUN-claude}
spec:
  name: RUN-claude
  slug: RUN-claude
  visibility: PRIVATE
  connection: {type: anthropic, targetUri: https://llm.example.com, anthropicVersion: "2023-06-01"}
  models: [{name: dr-model, taskType: CHAT}]
`)

	r := runCLI(t, "reinstall-provider", CLIOpts{}, "gctl", "ai", "apply", "-f", p, "--dry-run", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("apply --dry-run exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if res := declarativeResult(t, r); res.Summary.Create != 1 || res.Items[0].Kind != "Provider" {
		t.Fatalf("summary %+v", res.Summary)
	}

	if w := declarativeWrites(t); len(w) != 0 {
		t.Fatalf("a dry run wrote: %+v", w)
	}

	declarativeNoBlocked(t)

	slug := anthropicProviderSlug(t)
	if slug == "" {
		t.Log("no anthropic provider on the stack: the export round trip is proved by the unit tests only")

		return
	}

	out := filepath.Join(t.TempDir(), "exported.yaml")

	ex := runCLI(t, "reinstall-provider", CLIOpts{}, "gctl", "ai", "export", "Provider", slug, "-f", out)
	if ex.Code != 0 {
		t.Fatalf("export exit %d (%s)", ex.Code, errorCode(ex.Stderr))
	}

	data, err := os.ReadFile(out) //nolint:gosec // the test's own temp file
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(data), "anthropicVersion") || strings.Contains(string(data), "apiVersion: \"20") {
		t.Fatal("the export does not carry the connection in its write shape (anthropicVersion)")
	}

	d := runCLI(t, "reinstall-provider", CLIOpts{}, "gctl", "ai", "diff", "-f", out, "-o", "json")
	if d.Code != 0 {
		t.Fatalf("diff exit %d (%s)", d.Code, errorCode(d.Stderr))
	}

	if res := declarativeResult(t, d); res.Summary.Noop != 1 || res.Summary.Update != 0 {
		t.Fatalf("diff of the export against its own stack: %+v", res.Summary)
	}

	if w := declarativeWrites(t); len(w) != 0 {
		t.Fatalf("export or diff wrote: %+v", w)
	}
}

// anthropicProviderSlug is the slug of an anthropic provider on the stack,
// or "".
func anthropicProviderSlug(t *testing.T) string {
	t.Helper()

	status, body := rawGet(t, gammaBase+"/modules/aim/providers?page=1&perPage=100")
	if status != 200 {
		t.Fatalf("list providers: %d", status)
	}

	var page struct {
		Data []struct {
			Slug       string         `json:"slug"`
			Connection map[string]any `json:"connection"`
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal("the provider list is not JSON")
	}

	for _, p := range page.Data {
		if p.Connection["type"] == "anthropic" && p.Slug != "" {
			return p.Slug
		}
	}

	return ""
}

// An AuthProfile create without credentials is refused by the plan with
// exit 7 and APPLY-007, in apply --dry-run, apply and diff, before any
// write.
func TestReinstall_AuthProfileWithoutCredentials(t *testing.T) {
	requireLive(t)

	p := declarativeManifest(t, "ap.yaml", `apiVersion: gctl.gravitee.io/v1alpha1
kind: AuthProfile
metadata: {name: RUN-cred}
spec:
  name: RUN-cred
  strategy: BEARER
`)

	for _, args := range [][]string{
		{"ai", "apply", "-f", p, "--dry-run", "-o", "json"},
		{"ai", "apply", "-f", p, "-o", "json"},
		{"ai", "diff", "-f", p, "-o", "json"},
	} {
		r := runCLI(t, "reinstall-auth-profile", CLIOpts{}, "gctl", args...)
		if r.Code != 7 || !strings.Contains(r.Stdout, "APPLY-007") ||
			!strings.Contains(r.Stdout, "add credentials with valueFrom {env|file}") {
			t.Fatalf("%s: exit %d, want 7 with APPLY-007", strings.Join(args[:2], " "), r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	if w := declarativeWrites(t); len(w) != 0 {
		t.Fatalf("a refused plan wrote: %+v", w)
	}

	declarativeNoBlocked(t)
}

// On an existing environment with no edge configuration yet, diff and
// apply --dry-run of an EdgeConfiguration plan the first save (a dangerous
// create) with no write. The test never creates an environment: when every
// environment already has an edge configuration it skips, and the first
// save is proved on the fake (TestDeclarativeEdgeFirstSaveOnTheFake).
func TestReinstall_EdgeFirstSavePlan(t *testing.T) {
	requireLive(t)

	org, _ := orgEnv()

	status, body := rawGet(t, "/management/organizations/"+url.PathEscape(org)+"/environments")
	if status != http.StatusOK {
		t.Fatalf("list environments: %d", status)
	}

	var envs []struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(body, &envs); err != nil {
		t.Fatal("the environment list is not JSON")
	}

	target := ""

	for _, e := range envs {
		s, b := rawGet(t, "/gamma/organizations/"+url.PathEscape(org)+"/environments/"+url.PathEscape(e.ID)+"/modules/edge/configuration")
		if s == http.StatusNotFound && strings.Contains(strings.ToLower(string(b)), "no edge configuration") {
			target = e.ID

			break
		}
	}

	if target == "" {
		t.Skipf("all %d environments have an edge configuration; never creating one", len(envs))
	}

	p := declarativeManifest(t, "edge.yaml", "apiVersion: gctl.gravitee.io/v1alpha1\nkind: EdgeConfiguration\nspec:\n  shadowAi: {domains: []}\n")

	for _, args := range [][]string{{"ai", "diff", "-f", p, "-o", "json"}, {"ai", "apply", "-f", p, "--dry-run", "-o", "json"}} {
		r := runCLI(t, "reinstall-edge-first-save", CLIOpts{Env: map[string]string{"GCTL_ORG": org, "GCTL_ENV": target}}, "gctl", args...)
		if r.Code != 0 {
			t.Fatalf("%s: exit %d (%s)", args[1], r.Code, errorCode(r.Stderr))
		}

		res := declarativeResult(t, r)
		if len(res.Items) != 1 || res.Items[0].Action != "create" || res.Items[0].Tier != "dangerous" ||
			!strings.Contains(r.Stdout, "lock after it") {
			t.Fatalf("%s: %+v", args[1], res.Items)
		}
	}

	if w := declarativeWrites(t); len(w) != 0 {
		t.Fatalf("a first-save plan wrote: %+v", w)
	}

	declarativeNoBlocked(t)
}
