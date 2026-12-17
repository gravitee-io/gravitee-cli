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
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// w1AMScope returns the AM environment and the default AM domain the AM
// connection points to (read live), or skips.
func w1AMScope(t *testing.T) (string, string) {
	t.Helper()

	var cfg struct {
		EnvironmentID   string `json:"environmentId"`
		DefaultDomainID string `json:"defaultDomainId"`
	}

	w1RawJSON(t, gammaBase+"/modules/platform/am/am-config", &cfg)

	if cfg.EnvironmentID == "" || cfg.DefaultDomainID == "" {
		t.Skip("pending S#: the AM connection has no default domain")
	}

	return cfg.EnvironmentID, cfg.DefaultDomainID
}

// Identity reads (W1b.1 extension): providers, AM status, AM agents, trust
// domains, identity providers and CIMD of the default domain.
func TestW1b1_IdentityReads(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var raw struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}

		w1RawJSON(t, gammaBase+"/modules/aim/catalog/agent-identity-providers?page=1&perPage=1", &raw)

		return fmt.Sprint(raw.Pagination.TotalCount)
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "identity", "provider", "list", "--all")
		data, _ := o["data"].([]any)

		return fmt.Sprint(len(data))
	})

	if o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "identity", "provider", "am-status"); o["connected"] == nil {
		t.Fatal("am-status has no connected flag")
	}

	amEnv, dom := w1AMScope(t)
	scope := []string{"--am-env", amEnv, "--domain", dom}

	sandwich(t, func() string {
		var raw struct {
			Total int `json:"total"`
		}

		w1RawJSON(t, gammaBase+"/modules/aim/identity/environments/"+url.PathEscape(amEnv)+"/domains/"+url.PathEscape(dom)+"/agents?page=0&perPage=1", &raw)

		return fmt.Sprint(raw.Total)
	}, func() string {
		o, r := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, append([]string{"ai", "identity", "am-agent", "list", "--all"}, scope...)...)
		assertNoSecrets(t, r.Stdout, r.Stderr)

		data, _ := o["data"].([]any)

		return fmt.Sprint(len(data))
	})

	for _, leaf := range [][]string{{"trust-domain", "list"}, {"idp", "list"}, {"cimd", "status"}} {
		_, r := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, append(append([]string{"ai", "identity"}, leaf...), scope...)...)
		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	w1AssertIDPAndCimd(t, amEnv, dom, scope)
	w1AssertProviderAndTrustReads(t, amEnv, dom, scope)
}

// w1AssertIDPAndCimd (W1b.1c): `identity idp list` lists exactly the raw
// identity provider ids of the domain (sandwich) and `cimd status` reports
// the raw enabled flag (sandwich).
func w1AssertIDPAndCimd(t *testing.T, amEnv, dom string, scope []string) {
	t.Helper()

	domPath := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom)

	sandwich(t, func() string {
		var raw []map[string]any

		w1RawJSON(t, domPath+"/identity-providers", &raw)

		ids := make([]any, 0, len(raw))
		for _, p := range raw {
			ids = append(ids, map[string]any{"id": p["id"]})
		}

		return strings.Join(w1IDs(ids), ",")
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, append([]string{"ai", "identity", "idp", "list"}, scope...)...)
		data, _ := o["data"].([]any)

		return strings.Join(w1IDs(data), ",")
	})

	sandwich(t, func() string {
		var raw map[string]any

		w1RawJSON(t, domPath+"/cimd-status", &raw)

		return fmt.Sprint(raw["enabled"])
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, append([]string{"ai", "identity", "cimd", "status"}, scope...)...)

		return fmt.Sprint(o["enabled"])
	})
}

// W1b.6: identity provider create → get → update → idempotent update (no
// PUT) → delete --confirm → 404.
func TestW1b6_IdentityProviderLifecycle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "3"
	issuer := "https://example.com/" + strings.TrimSuffix(runPrefix(), "-")

	created, _ := w1CLIJSON(t, "W1b.6", "gctl", []int{0}, "ai", "identity", "provider", "create",
		"--name", name, "--issuer-url", issuer)

	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("create output has no id")
	}

	path := gammaBase + "/modules/aim/catalog/agent-identity-providers/" + url.PathEscape(id)
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	w1AssertProviderGet(t, path, id, name)

	// W1b.6b idempotent re-run: the same create finds the provider (status
	// exists, same id) and sends no POST; another provider's name or issuer
	// URL exits 6 with no POST (the server stores a duplicate name and
	// answers a taken issuer with 409, spikes.md WP1-C7).
	posts := w1Count(t, http.MethodPost, "/agent-identity-providers")

	if again, _ := w1CLIJSON(t, "W1b.6", "gctl", []int{0}, "ai", "identity", "provider", "create",
		"--name", name, "--issuer-url", issuer); again["status"] != "exists" || again["id"] != id {
		t.Fatalf("re-run status %v id match %v", again["status"], again["id"] == id)
	}

	if dup := runCLI(t, "W1b.6", CLIOpts{}, "gctl", "ai", "identity", "provider", "create", "--name", name,
		"--issuer-url", "https://example.com/x", "-o", "json"); dup.Code != 6 || !strings.Contains(dup.Stderr, "provider update "+id) {
		t.Fatalf("taken name: exit %d, want 6 naming the holder", dup.Code)
	}

	if dup := runCLI(t, "W1b.6", CLIOpts{}, "gctl", "ai", "identity", "provider", "create", "--name", name+"x",
		"--issuer-url", issuer, "-o", "json"); dup.Code != 6 || !strings.Contains(dup.Stderr, "provider get "+id) {
		t.Fatalf("taken issuer: exit %d, want 6 naming the holder", dup.Code)
	}

	if n := w1Count(t, http.MethodPost, "/agent-identity-providers"); n != posts {
		t.Fatalf("the re-run and the refused creates sent %d POSTs, want 0", n-posts)
	}

	change := w1File(t, []byte(`{"name":"`+name+`b"}`))

	if out, _ := w1CLIJSON(t, "W1b.6", "gctl", []int{0}, "ai", "identity", "provider", "update", id, "-f", change); out["status"] != "updated" {
		t.Fatalf("update status %v", out["status"])
	}

	puts := w1Count(t, http.MethodPut, "/agent-identity-providers/"+id)

	if out, _ := w1CLIJSON(t, "W1b.6", "gctl", []int{0}, "ai", "identity", "provider", "update", id, "-f", change); out["status"] != "unchanged" {
		t.Fatalf("second update status %v", out["status"])
	}

	if w1Count(t, http.MethodPut, "/agent-identity-providers/"+id) != puts {
		t.Fatal("the second identical update sent a PUT")
	}

	// SR-WP1-04: a new issuer URL is dangerous: refused without a token (no
	// PUT), applied with one (exactly one PUT).
	moved := w1File(t, []byte(`{"issuerUrl":"https://example.com/`+runPrefix()+`moved"}`))
	if out, _ := w1Confirm(t, "W1b.6", "ai", "identity", "provider", "update", id, "-f", moved); out["status"] != "updated" {
		t.Fatalf("issuer update status %v", out["status"])
	}

	if n := w1Count(t, http.MethodPut, "/agent-identity-providers/"+id); n != puts+1 {
		t.Fatalf("issuer update sent %d PUTs, want 1", n-puts)
	}

	if out, _ := w1Confirm(t, "W1b.6", "ai", "identity", "provider", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete status %v", out["status"])
	}

	deleted = true

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("read after delete: %d, want 404", status)
	}

	// W1b.6c: a second delete finds nothing: exit 5, no DELETE.
	w1DeleteAgain(t, "W1b.6", "/agent-identity-providers/"+id, "ai", "identity", "provider", "delete", id)

	w1NoBlocked(t)
}

// w1AssertProviderGet: `provider get` (gctl-ro) returns the raw GET's id,
// name and issuer URL.
func w1AssertProviderGet(t *testing.T, path, id, name string) {
	t.Helper()

	var raw map[string]any

	w1RawJSON(t, path, &raw)

	got, _ := w1CLIJSON(t, "W1b.6", "gctl-ro", []int{0}, "ai", "identity", "provider", "get", id)
	if got["name"] != name {
		t.Fatal("get does not return the created name")
	}

	for _, k := range []string{"id", "name", "issuerUrl"} {
		if got[k] != raw[k] {
			t.Fatalf("get %s differs from the raw GET", k)
		}
	}
}

// w1DeleteAgain re-runs a delete of a deleted object: exit 5 with empty
// stdout and no DELETE request ending in suffix.
func w1DeleteAgain(t *testing.T, id, suffix string, args ...string) {
	t.Helper()

	dels := w1Count(t, http.MethodDelete, suffix)

	r := runCLI(t, id, CLIOpts{}, "gctl", append(args, "-o", "json")...)
	if r.Code != 5 || strings.TrimSpace(r.Stdout) != "" {
		t.Fatalf("second delete: exit %d, want 5 with empty stdout", r.Code)
	}

	if w1Count(t, http.MethodDelete, suffix) != dels {
		t.Fatal("the second delete sent a DELETE")
	}
}

// W1b.7 (owner decision N2): an AM agent created through AIM in the existing default
// domain; its one-time secret goes to a 0600 file only; update; idempotent
// update (no PATCH); delete --confirm → 404.
func TestW1b7_AMAgentLifecycle(t *testing.T) {
	requireWrite(t)

	amEnv, dom := w1AMScope(t)

	// The fence is positional: the AM environment and domain ids sit in the
	// path, so they are registered for this run (N2 allows agents there).
	w1AllowSegment(t, amEnv)
	w1AllowSegment(t, dom)
	w1RegisterAMAgentSweep(amEnv, dom)

	scope := []string{"--am-env", amEnv, "--domain", dom}
	name := runPrefix() + "4"
	secretFile := filepath.Join(t.TempDir(), "agent.secret")

	created, r := w1CLIJSON(t, "W1b.7", "gctl", []int{0}, append([]string{"ai", "identity", "am-agent", "create",
		"--name", name, "--agent-type", "AUTONOMOUS", "--secret-file", secretFile}, scope...)...)

	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("create output has no id")
	}

	base := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom) + "/agents/" + url.PathEscape(id)
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, base, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	secret, err := os.ReadFile(secretFile) //nolint:gosec // the test's own temp file
	if err != nil || len(secret) == 0 {
		t.Fatal("the secret file is missing or empty")
	}

	if fi, _ := os.Stat(secretFile); fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode %v, want 0600", fi.Mode().Perm())
	}

	streams := r.Stdout + r.Stderr

	got, r := w1CLIJSON(t, "W1b.7", "gctl-ro", []int{0}, append([]string{"ai", "identity", "am-agent", "get", id}, scope...)...)
	streams += r.Stdout + r.Stderr

	if got["name"] != name {
		t.Fatal("get does not return the created name")
	}

	streams += w1AMAgentRerunAndReads(t, amEnv, dom, id, name)

	change := w1File(t, []byte(`{"description":"`+runPrefix()+`updated"}`))
	upd := append([]string{"ai", "identity", "am-agent", "update", id, "-f", change}, scope...)

	if out, _ := w1CLIJSON(t, "W1b.7", "gctl", []int{0}, upd...); out["status"] != "updated" {
		t.Fatalf("update status %v", out["status"])
	}

	patches := w1Count(t, http.MethodPatch, "/agents/"+id)

	if out, _ := w1CLIJSON(t, "W1b.7", "gctl", []int{0}, upd...); out["status"] != "unchanged" {
		t.Fatalf("second update status %v", out["status"])
	}

	if w1Count(t, http.MethodPatch, "/agents/"+id) != patches {
		t.Fatal("the second identical update sent a PATCH")
	}

	// W1b.7d (WP1-R2S3): the AIM PATCH applies only name and description
	// (PG-WP1-3), so a change to any other field exits 2 naming it, in a plain
	// run and a dry run, and sends no PATCH; an edited `get` output whose other
	// fields keep their values is accepted and its PATCH carries only the
	// description. Then the product gap itself, raw, on this run's agent.
	w1AMAgentUpdateFieldRule(t, base, id, scope)

	out, s := w1Confirm(t, "W1b.7", append([]string{"ai", "identity", "am-agent", "delete", id}, scope...)...)
	if out["status"] != "deleted" {
		t.Fatalf("delete status %v", out["status"])
	}

	deleted = true
	streams += s

	if strings.Contains(streams, string(secret)) {
		t.Fatal("the one-time client secret reached the CLI output")
	}

	if status, _ := rawGet(t, base); status != http.StatusNotFound {
		t.Fatalf("read after delete: %d, want 404", status)
	}

	// W1b.7c: a second delete finds nothing: exit 5, no DELETE.
	w1DeleteAgain(t, "W1b.7", "/agents/"+id, append([]string{"ai", "identity", "am-agent", "delete", id}, scope...)...)

	w1NoBlocked(t)
}

// w1AMAgentRerunAndReads (W1b.7b): a re-run of the create with the same name
// exits 6 naming the agent, sends no POST and writes no secret file (AM
// itself would store a second agent, spikes.md WP1-C7); `am-agent list`
// (gctl-ro, --all) holds the agent; `get` keys equal the raw GET's; an id the
// domain never held exits 5 while the raw route answers 403
// am_upstream_error (control, spikes.md WP1-C7). It returns the streams it saw.
func w1AMAgentRerunAndReads(t *testing.T, amEnv, dom, id, name string) string {
	t.Helper()

	scope := []string{"--am-env", amEnv, "--domain", dom}
	agents := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom) + "/agents"
	posts := w1Count(t, http.MethodPost, "/agents")
	again := filepath.Join(t.TempDir(), "again.secret")

	r := runCLI(t, "W1b.7", CLIOpts{}, "gctl", append([]string{"ai", "identity", "am-agent", "create", "--name", name,
		"--agent-type", "AUTONOMOUS", "--secret-file", again, "-o", "json"}, scope...)...)
	if r.Code != 6 || !strings.Contains(r.Stderr, "am-agent get "+id) {
		t.Fatalf("re-run create: exit %d, want 6 naming the agent", r.Code)
	}

	if _, err := os.Stat(again); !os.IsNotExist(err) {
		t.Fatal("the refused re-run wrote a secret file")
	}

	if w1Count(t, http.MethodPost, "/agents") != posts {
		t.Fatal("the re-run sent a POST")
	}

	streams := r.Stdout + r.Stderr

	list, lr := w1CLIJSON(t, "W1b.7", "gctl-ro", []int{0}, append([]string{"ai", "identity", "am-agent", "list", "--all"}, scope...)...)
	data, _ := list["data"].([]any)

	listed := false

	for _, it := range data {
		m, _ := it.(map[string]any)
		listed = listed || (m["id"] == id && m["name"] == name)
	}

	if !listed {
		t.Fatal("am-agent list does not hold the created agent")
	}

	var raw map[string]any

	w1RawJSON(t, agents+"/"+url.PathEscape(id), &raw)

	got, gr := w1CLIJSON(t, "W1b.7", "gctl-ro", []int{0}, append([]string{"ai", "identity", "am-agent", "get", id}, scope...)...)
	for _, k := range []string{"id", "name", "clientId", "enabled", "subType"} {
		if fmt.Sprint(got[k]) != fmt.Sprint(raw[k]) {
			t.Fatalf("get %s differs from the raw GET", k)
		}
	}

	unknown := "00000000-0000-4000-8000-" + runID + "0000"

	status, body := rawGet(t, agents+"/"+unknown)

	var relay struct {
		Code string `json:"code"`
	}

	_ = json.Unmarshal(body, &relay)

	if status != http.StatusForbidden || relay.Code != "am_upstream_error" {
		t.Fatalf("control: raw GET of an unknown agent id: %d %q, want 403 am_upstream_error (has the product changed?)", status, relay.Code)
	}

	u := runCLI(t, "W1b.7", CLIOpts{}, "gctl-ro", append([]string{"ai", "identity", "am-agent", "get", unknown, "-o", "json"}, scope...)...)
	if u.Code != 5 {
		t.Fatalf("get of an unknown agent id: exit %d, want 5", u.Code)
	}

	return streams + lr.Stdout + lr.Stderr + gr.Stdout + gr.Stderr + u.Stdout + u.Stderr
}

// w1AllowSegment lets the write fence accept seg in a path for this test
// only. Register refuses an id equal to the APIM org or env id (on 4.14.3
// the AM environment id is "DEFAULT", like the APIM env), so such a segment
// is admitted as a route word until the test ends; the create body must
// still carry this run's name and every other segment must be a route word
// or this run's.
func w1AllowSegment(t *testing.T, seg string) {
	t.Helper()

	org, env := orgEnv()
	if seg != org && seg != env {
		proxy.Register(seg)

		return
	}

	if pathWords[seg] {
		return
	}

	pathWords[seg] = true

	t.Cleanup(func() { delete(pathWords, seg) })
}

// w1AMAgentUpdateFieldRule (W1b.7d): the am-agent update field rule live,
// and the minimal repro of PG-WP1-3 with its control on this run's agent.
func w1AMAgentUpdateFieldRule(t *testing.T, base, id string, scope []string) {
	t.Helper()

	patches := w1Count(t, http.MethodPatch, "/agents/"+id)

	for _, tc := range []struct{ body, field string }{
		{`{"redirectUris":["https://example.com/` + runPrefix() + `cb"]}`, "redirectUris"},
		{`{"enabled":false}`, "enabled"},
		{`{"description":"` + runPrefix() + `d","settings":{"oauth":{"grantTypes":["authorization_code"]}}}`, "settings"},
	} {
		args := append([]string{"ai", "identity", "am-agent", "update", id, "-f", w1File(t, []byte(tc.body)), "-o", "json"}, scope...)

		for _, extra := range [][]string{nil, {"--dry-run"}} {
			r := runCLI(t, "W1b.7", CLIOpts{}, "gctl", append(args, extra...)...)
			if r.Code != 2 || !strings.Contains(r.Stderr, "drop the change to "+tc.field) || strings.TrimSpace(r.Stdout) != "" {
				t.Fatalf("update %s %v: exit %d, want 2 naming the field with empty stdout", tc.field, extra, r.Code)
			}
		}
	}

	if w1Count(t, http.MethodPatch, "/agents/"+id) != patches {
		t.Fatal("a refused update sent a PATCH")
	}

	// An edited get output: every other field keeps its value.
	var cur map[string]any

	w1RawJSON(t, base, &cur)

	cur["description"] = runPrefix() + "edited"

	edited, _ := json.Marshal(cur)
	if out, _ := w1CLIJSON(t, "W1b.7", "gctl", []int{0}, append([]string{"ai", "identity", "am-agent", "update", id,
		"-f", w1File(t, edited)}, scope...)...); out["status"] != "updated" {
		t.Fatalf("edited get output: status %v", out["status"])
	}

	if w1Count(t, http.MethodPatch, "/agents/"+id) != patches+1 {
		t.Fatal("the edited get output did not send exactly one PATCH")
	}

	// Its re-run (wp1 r2s5): the PATCH moved updatedAt, so the file now holds
	// a stale one. The re-run is unchanged with no PATCH, not a refusal.
	var moved map[string]any

	w1RawJSON(t, base, &moved)

	stale := fmt.Sprint(cur["updatedAt"]) != fmt.Sprint(moved["updatedAt"])
	if out, _ := w1CLIJSON(t, "W1b.7", "gctl", []int{0}, append([]string{"ai", "identity", "am-agent", "update", id,
		"-f", w1File(t, edited)}, scope...)...); out["status"] != "unchanged" {
		t.Fatalf("re-run of the edited get output: status %v (updatedAt moved on the server: %v)", out["status"], stale)
	}

	if w1Count(t, http.MethodPatch, "/agents/"+id) != patches+1 {
		t.Fatal("the re-run of the edited get output sent a PATCH")
	}

	t.Logf("W1b.7d re-run of an edited get output: unchanged, 0 PATCH (updatedAt moved on the server: %v)", stale)

	// PG-WP1-3 repro. Control: a description-only PATCH applies (200, read
	// back). Repro: the same PATCH with enabled and redirectUris answers 200
	// but applies only the description; without name/description it is 400.
	var before map[string]any

	w1RawJSON(t, base, &before)

	desc := runPrefix() + "raw"
	if code, _ := rawDoJSON(t, http.MethodPatch, base, map[string]any{"description": desc + "1"}); code != http.StatusOK {
		t.Fatalf("control: raw description PATCH %d, want 200", code)
	}

	code, _ := rawDoJSON(t, http.MethodPatch, base, map[string]any{
		"description": desc + "2", "enabled": false, "redirectUris": []string{"https://example.com/" + runPrefix() + "cb"},
	})

	var after map[string]any

	w1RawJSON(t, base, &after)

	if code != http.StatusOK || after["description"] != desc+"2" {
		t.Fatalf("raw mixed PATCH: %d, description applied %v (has the product changed?)", code, after["description"] == desc+"2")
	}

	if fmt.Sprint(after["enabled"]) != fmt.Sprint(before["enabled"]) || fmt.Sprint(after["redirectUris"]) != fmt.Sprint(before["redirectUris"]) {
		t.Fatalf("PG-WP1-3 no longer reproduces: enabled %v -> %v, redirectUris changed %v; widen agentPatchKeys",
			before["enabled"], after["enabled"], fmt.Sprint(after["redirectUris"]) != fmt.Sprint(before["redirectUris"]))
	}

	if code, _ := rawDoJSON(t, http.MethodPatch, base, map[string]any{"enabled": false}); code != http.StatusBadRequest {
		t.Fatalf("raw enabled-only PATCH: %d, want 400 (has the product changed?)", code)
	}

	t.Logf("PG-WP1-3: control 200; mixed PATCH 200 applied description only (enabled stays %v); enabled-only PATCH 400", after["enabled"])
}
