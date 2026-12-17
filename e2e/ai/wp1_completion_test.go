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
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// wp1 completion round (completion-r0 wp1 issues): live evidence for
// `identity am-agent set-credential`, `identity cimd validate`, `platform am
// test`, and the trust-domain teardown gap. Every object is this run's
// (N2: AM agents in the existing domain, deleted in the same test).

// w1AgentPath is the raw AIM path of one AM agent of the default domain.
func w1AgentPath(amEnv, dom, id string) string {
	return gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom) +
		"/agents/" + url.PathEscape(id)
}

// w1CreateAgent creates an AM agent through the CLI from body and registers
// its cleanup; it returns the id.
func w1CreateAgent(t *testing.T, id string, scope []string, amEnv, dom string, body string) string {
	t.Helper()

	args := append([]string{"ai", "identity", "am-agent", "create", "-f", w1File(t, []byte(body)),
		"--secret-file", filepath.Join(t.TempDir(), "agent.secret")}, scope...)

	created, r := w1CLIJSON(t, id, "gctl", []int{0}, args...)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	agentID, _ := created["id"].(string)
	if agentID == "" {
		t.Fatal("create output has no id")
	}

	path := w1AgentPath(amEnv, dom, agentID)

	t.Cleanup(func() {
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	return agentID
}

// w1Agent reads the agent raw (settings and linked identity providers).
func w1Agent(t *testing.T, path string) map[string]any {
	t.Helper()

	var a map[string]any

	w1RawJSON(t, path, &a)

	return a
}

func w1OAuth(a map[string]any) map[string]any {
	settings, _ := a["settings"].(map[string]any)
	oauth, _ := settings["oauth"].(map[string]any)

	return oauth
}

// W1b.9: set-credential on the run's own agents. jwks: dry run is
// dangerous → unconfirmed exit 2 (no PUT) → confirmed → the raw agent holds
// the JWKS URI and private_key_jwt → an identical rerun is unchanged (no
// PUT) → disable → spiffe disabled is already in place (no PUT). identity:
// a HOSTED_DELEGATED agent links the domain's first identity provider,
// reruns unchanged, unlinks. Both agents are deleted → 404.
//
//nolint:cyclop,funlen // one linear live scenario
func TestW1b9_AMAgentSetCredential(t *testing.T) {
	requireWrite(t)

	amEnv, dom := w1AMScope(t)
	w1AllowSegment(t, amEnv)
	w1AllowSegment(t, dom)
	w1RegisterAMAgentSweep(amEnv, dom)

	scope := []string{"--am-env", amEnv, "--domain", dom}

	auto := w1CreateAgent(t, "W1b.9", scope, amEnv, dom, `{"name":"`+runPrefix()+`5","agentType":"AUTONOMOUS"}`)
	autoPath := w1AgentPath(amEnv, dom, auto)

	jwksURI := "https://example.com/" + runPrefix() + "jwks.json"
	setJWKS := append([]string{"ai", "identity", "am-agent", "set-credential", auto, "--kind", "jwks", "-f",
		w1File(t, []byte(`{"enabled":true,"jwksUri":"`+jwksURI+`"}`))}, scope...)

	if plan, _ := w1CLIJSON(t, "W1b.9", "gctl", []int{0}, append(setJWKS, "--dry-run")...); plan["tier"] != "dangerous" {
		t.Fatalf("set-credential plan tier %v, want dangerous", plan["tier"])
	}

	if out, _ := w1Confirm(t, "W1b.9", setJWKS...); out["status"] != "credential-set" {
		t.Fatalf("set-credential status %v", out["status"])
	}

	if o := w1OAuth(w1Agent(t, autoPath)); o["jwksUri"] != jwksURI || o["tokenEndpointAuthMethod"] != "private_key_jwt" {
		t.Fatal("the raw agent does not hold the JWKS credential")
	}

	puts := w1Count(t, http.MethodPut, "/agents/"+auto+"/jwks")

	if out, _ := w1CLIJSON(t, "W1b.9", "gctl", []int{0}, setJWKS...); out["status"] != "unchanged" {
		t.Fatalf("identical rerun status %v, want unchanged", out["status"])
	}

	if w1Count(t, http.MethodPut, "/agents/"+auto+"/jwks") != puts {
		t.Fatal("the identical rerun sent a PUT")
	}

	off := append([]string{"ai", "identity", "am-agent", "set-credential", auto, "--kind", "jwks", "-f",
		w1File(t, []byte(`{"enabled":false}`))}, scope...)
	if out, _ := w1Confirm(t, "W1b.9", off...); out["status"] != "credential-set" {
		t.Fatalf("disable status %v", out["status"])
	}

	if o := w1OAuth(w1Agent(t, autoPath)); o["jwksUri"] != nil || o["tokenEndpointAuthMethod"] == "private_key_jwt" {
		t.Fatal("the raw agent still holds the JWKS credential after disabling it")
	}

	spiffeOff := append([]string{"ai", "identity", "am-agent", "set-credential", auto, "--kind", "spiffe", "-f",
		w1File(t, []byte(`{"enabled":false}`))}, scope...)
	if out, _ := w1CLIJSON(t, "W1b.9", "gctl", []int{0}, spiffeOff...); out["status"] != "unchanged" {
		t.Fatalf("spiffe disabled on an agent without SPIFFE: status %v, want unchanged", out["status"])
	}

	if w1Count(t, http.MethodPut, "/agents/"+auto+"/spiffe") != 0 {
		t.Fatal("an unchanged spiffe credential sent a PUT")
	}

	w1SpiffeEnableDisable(t, scope, amEnv, dom, auto)

	// identity: AUTONOMOUS agents take no identity provider (server 400), so
	// a HOSTED_DELEGATED agent (redirect URI required) is used.
	var idps []map[string]any

	w1RawJSON(t, gammaBase+"/modules/aim/identity/environments/"+url.PathEscape(amEnv)+"/domains/"+url.PathEscape(dom)+"/identity-providers", &idps)

	if len(idps) == 0 {
		t.Skip("pending S#: the AM domain has no identity provider")
	}

	idpID, _ := idps[0]["id"].(string)

	hosted := w1CreateAgent(t, "W1b.9", scope, amEnv, dom, `{"name":"`+runPrefix()+`6","agentType":"HOSTED_DELEGATED",`+
		`"redirectUris":["https://example.com/`+runPrefix()+`cb"]}`)
	hostedPath := w1AgentPath(amEnv, dom, hosted)

	link := append([]string{"ai", "identity", "am-agent", "set-credential", hosted, "--kind", "identity", "-f",
		w1File(t, []byte(`{"idpId":"`+idpID+`"}`))}, scope...)
	if out, _ := w1Confirm(t, "W1b.9", link...); out["status"] != "credential-set" {
		t.Fatalf("identity link status %v", out["status"])
	}

	if linked, _ := w1Agent(t, hostedPath)["identityProviders"].([]any); len(linked) != 1 {
		t.Fatalf("the raw agent links %d identity providers, want 1", len(linked))
	}

	if out, _ := w1CLIJSON(t, "W1b.9", "gctl", []int{0}, link...); out["status"] != "unchanged" {
		t.Fatalf("identity rerun status %v, want unchanged", out["status"])
	}

	unlink := append([]string{"ai", "identity", "am-agent", "set-credential", hosted, "--kind", "identity", "-f",
		w1File(t, []byte(`{}`))}, scope...)
	if out, _ := w1Confirm(t, "W1b.9", unlink...); out["status"] != "credential-set" {
		t.Fatalf("identity unlink status %v", out["status"])
	}

	if linked, _ := w1Agent(t, hostedPath)["identityProviders"].([]any); len(linked) != 0 {
		t.Fatal("the raw agent still links an identity provider")
	}

	for _, agentID := range []string{auto, hosted} {
		del := append([]string{"ai", "identity", "am-agent", "delete", agentID}, scope...)
		if out, _ := w1Confirm(t, "W1b.9", del...); out["status"] != "deleted" {
			t.Fatalf("delete status %v", out["status"])
		}

		if status, _ := rawGet(t, w1AgentPath(amEnv, dom, agentID)); status != http.StatusNotFound {
			t.Fatalf("read after delete: %d, want 404", status)
		}
	}

	w1NoBlocked(t)
}

// w1SpiffeEnableDisable (W1b.9, review F1): spiffe enabled:true on the run's
// own AUTONOMOUS agent, bound to the trust domain the AM domain already
// holds (read only; never created or changed): the dry run is dangerous, the
// confirmed PUT leaves the raw agent with that trust domain, the run's
// subject and subjectMatchMode EXACT (the server default for an omitted
// mode), an identical rerun is unchanged with no PUT, and disabling it
// empties settings.spiffe.
func w1SpiffeEnableDisable(t *testing.T, scope []string, amEnv, dom, agentID string) {
	t.Helper()

	var held []struct {
		Name string `json:"name"`
	}

	w1RawJSON(t, gammaBase+"/modules/aim/identity/environments/"+url.PathEscape(amEnv)+"/domains/"+url.PathEscape(dom)+"/trust-domains", &held)

	if len(held) == 0 || held[0].Name == "" {
		t.Log("pending S#: the AM domain holds no trust domain; spiffe enabled not exercised")

		return
	}

	td := held[0].Name
	subject := "spiffe://" + td + "/" + runPrefix() + "wl"
	path := w1AgentPath(amEnv, dom, agentID)
	body, _ := json.Marshal(map[string]any{"enabled": true, "trustDomain": td, "subject": subject})
	on := append([]string{"ai", "identity", "am-agent", "set-credential", agentID, "--kind", "spiffe", "-f", w1File(t, body)}, scope...)

	if plan, _ := w1CLIJSON(t, "W1b.9", "gctl", []int{0}, append(on, "--dry-run")...); plan["tier"] != "dangerous" {
		t.Fatalf("spiffe enable plan tier %v, want dangerous", plan["tier"])
	}

	if out, _ := w1Confirm(t, "W1b.9", on...); out["status"] != "credential-set" {
		t.Fatalf("spiffe enable status %v", out["status"])
	}

	settings, _ := w1Agent(t, path)["settings"].(map[string]any)
	if sp, _ := settings["spiffe"].(map[string]any); sp["trustDomain"] != td || sp["subject"] != subject || sp["subjectMatchMode"] != "EXACT" {
		t.Fatal("the raw agent does not hold the SPIFFE credential (trust domain, subject, EXACT)")
	}

	puts := w1Count(t, http.MethodPut, "/agents/"+agentID+"/spiffe")

	if out, _ := w1CLIJSON(t, "W1b.9", "gctl", []int{0}, on...); out["status"] != "unchanged" {
		t.Fatalf("spiffe identical rerun status %v, want unchanged", out["status"])
	}

	if w1Count(t, http.MethodPut, "/agents/"+agentID+"/spiffe") != puts {
		t.Fatal("the identical spiffe rerun sent a PUT")
	}

	off := append([]string{"ai", "identity", "am-agent", "set-credential", agentID, "--kind", "spiffe", "-f",
		w1File(t, []byte(`{"enabled":false}`))}, scope...)
	if out, _ := w1Confirm(t, "W1b.9", off...); out["status"] != "credential-set" {
		t.Fatalf("spiffe disable status %v", out["status"])
	}

	settings, _ = w1Agent(t, path)["settings"].(map[string]any)
	if sp, _ := settings["spiffe"].(map[string]any); len(sp) != 0 {
		t.Fatal("the raw agent still holds a SPIFFE credential after disabling it")
	}
}

// w1CimdServer serves a client ID metadata document of this run on the
// loopback interface; AM reaches it as E2E_CIMD_HOST (default
// host.docker.internal, the Docker host). Any other path answers 404.
func w1CimdServer(t *testing.T) (base string, hits *atomic.Int32) {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr, isTCP := ln.Addr().(*net.TCPAddr)
	if !isTCP {
		t.Fatal("the CIMD listener is not TCP")
	}

	host := os.Getenv("E2E_CIMD_HOST")
	if host == "" {
		host = "host.docker.internal"
	}

	base = "http://" + host + ":" + strconv.Itoa(addr.Port)
	hits = &atomic.Int32{}
	docPath := "/" + runPrefix() + "cimd.json"

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)

		if r.URL.Path != docPath {
			http.NotFound(w, r)

			return
		}

		doc, _ := json.Marshal(map[string]any{
			"client_id": base + docPath, "client_name": runPrefix() + "cimd", "redirect_uris": []string{"https://example.com/cb"},
			"grant_types": []string{"authorization_code"}, "token_endpoint_auth_method": "none",
		})

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(doc)
	}), ReadHeaderTimeout: 5 * time.Second}

	go func() { _ = srv.Serve(ln) }()

	t.Cleanup(func() { _ = srv.Close() })

	return base, hits
}

// W1b.10: `identity cimd validate` makes AM fetch this run's metadata
// document (served locally) and prints the parsed metadata (exit 0); a
// missing document is the server's 400 (exit 7). Nothing persists: the
// domain's CIMD status, trust domains and identity providers are unchanged.
func TestW1b10_CimdValidate(t *testing.T) {
	w1RequireNonpersist(t)

	amEnv, dom := w1AMScope(t)
	w1AllowSegment(t, amEnv)
	w1AllowSegment(t, dom)

	domPath := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom)

	var status struct {
		Enabled bool `json:"enabled"`
	}

	w1RawJSON(t, domPath+"/cimd-status", &status)

	if !status.Enabled {
		t.Skip("pending S#: CIMD is disabled on the AM domain")
	}

	before := []string{w1Fingerprint(t, domPath+"/cimd-status"), w1Fingerprint(t, domPath+"/trust-domains"),
		w1Fingerprint(t, domPath+"/identity-providers")}

	base, hits := w1CimdServer(t)
	scope := []string{"--am-env", amEnv, "--domain", dom}

	r := runCLI(t, "W1b.10", CLIOpts{}, "gctl", append([]string{"ai", "identity", "cimd", "validate", "--url",
		base + "/" + runPrefix() + "cimd.json", "-o", "json"}, scope...)...)
	if r.Code != 0 && hits.Load() == 0 {
		t.Skip("pending S#: AM cannot reach the e2e host (set E2E_CIMD_HOST)")
	}

	if r.Code != 0 {
		t.Fatalf("cimd validate: exit %d", r.Code)
	}

	var meta map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &meta); err != nil || meta["clientName"] != runPrefix()+"cimd" {
		t.Fatal("cimd validate does not print the served client name")
	}

	if uris, _ := meta["redirectUris"].([]any); len(uris) != 1 {
		t.Fatal("cimd validate does not print the served redirect URIs")
	}

	missing := runCLI(t, "W1b.10", CLIOpts{}, "gctl", append([]string{"ai", "identity", "cimd", "validate", "--url",
		base + "/" + runPrefix() + "missing.json", "-o", "json"}, scope...)...)
	if missing.Code != 7 {
		t.Fatalf("a missing document: exit %d, want 7", missing.Code)
	}

	after := []string{w1Fingerprint(t, domPath+"/cimd-status"), w1Fingerprint(t, domPath+"/trust-domains"),
		w1Fingerprint(t, domPath+"/identity-providers")}
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Fatal("the AM domain changed after cimd validate")
	}

	w1NoBlocked(t)
}

// W1b.11: `platform am test` against the stored connection's base URL exits
// 0 (ok, the stored token is used); with a bogus token from --token-stdin it
// exits 10 (ok false, status 401). The second result proves the token key
// the CLI sends is the one the server reads (O-9: the same DTO is the body
// of PUT am-config). The AM connection is unchanged.
func TestW1b11_PlatformAMTest(t *testing.T) {
	w1RequireNonpersist(t)

	cfgPath := gammaBase + "/modules/platform/am/am-config"
	before := w1Fingerprint(t, cfgPath)

	var cfg struct {
		BaseURL string `json:"baseUrl"`
	}

	w1RawJSON(t, cfgPath, &cfg)

	if cfg.BaseURL == "" {
		t.Skip("pending S#: no AM connection is configured")
	}

	file := w1File(t, []byte(`{"baseUrl":"`+cfg.BaseURL+`"}`))

	ok, r := w1CLIJSON(t, "W1b.11", "gctl", []int{0}, "ai", "platform", "am", "test", "-f", file)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	if ok["ok"] != true {
		t.Fatal("the stored connection does not test ok")
	}

	// SR-WP1C-01: without --token-stdin another baseUrl would receive the
	// stored token, so the CLI refuses it (exit 2) and sends no POST.
	posts := w1Count(t, http.MethodPost, "/am-config/_test")
	foreign := w1File(t, []byte(`{"baseUrl":"https://example.com/`+runPrefix()+`am"}`))

	if r := runCLI(t, "W1b.11", CLIOpts{}, "gctl", "ai", "platform", "am", "test", "-f", foreign); r.Code != 2 ||
		w1Count(t, http.MethodPost, "/am-config/_test") != posts {
		t.Fatalf("a foreign baseUrl without a token: exit %d, POSTs %d -> %d", r.Code, posts, w1Count(t, http.MethodPost, "/am-config/_test"))
	}

	bogus := runPrefix() + "not-a-token"

	r2 := runCLIStdin(t, "W1b.11", bogus, "ai", "platform", "am", "test", "-f", file, "--token-stdin", "-o", "json")
	if r2.Code != 10 {
		t.Fatalf("a bogus token: exit %d, want 10", r2.Code)
	}

	var res map[string]any
	if err := json.Unmarshal([]byte(r2.Stdout), &res); err != nil || res["ok"] != false || res["status"] != float64(http.StatusUnauthorized) {
		t.Fatal("a bogus token does not report ok false / status 401")
	}

	if strings.Contains(r2.Stdout+r2.Stderr, bogus) {
		t.Fatal("the token from stdin reached the output")
	}

	if w1Fingerprint(t, cfgPath) != before {
		t.Fatal("the AM connection changed after a test")
	}

	w1NoBlocked(t)
}

// W1b.12 (product gap, not a pass of `trust-domain create`): AIM 6.0.0
// exposes list and create for trust domains but no delete, so a run could
// not tear a created one down; the leaf stays unit-only plus this live
// evidence. Live: the server validates the create DTO (an empty body is a
// 400 "must not be blank", nothing created), the CLI refuses a non-https
// JWKS URL with no POST, its dry run plans POST + read-back with no POST,
// and a DELETE on a trust-domain id meets no route (the generic 404 body
// {http_status,message}, not an AIM error) while the list route answers 200.
func TestW1b12_TrustDomainHasNoTeardownRoute(t *testing.T) {
	requireWrite(t)

	amEnv, dom := w1AMScope(t)
	w1AllowSegment(t, amEnv)
	w1AllowSegment(t, dom)

	scope := []string{"--am-env", amEnv, "--domain", dom}
	tdPath := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom) + "/trust-domains"
	before := w1Fingerprint(t, tdPath)

	if status, body := rawDoJSON(t, http.MethodPost, tdPath, map[string]any{}); status != http.StatusBadRequest ||
		!strings.Contains(string(body), "must not be blank") {
		t.Fatalf("POST {} to trust-domains: %d, want 400 must not be blank", status)
	}

	name := runPrefix() + "td"

	bad := w1File(t, []byte(`{"name":"`+name+`","jwksUrl":"http://example.com/`+runPrefix()+`keys"}`))
	if r := runCLI(t, "W1b.12", CLIOpts{}, "gctl", append([]string{"ai", "identity", "trust-domain", "create", "-f", bad, "-o", "json"}, scope...)...); r.Code != 2 {
		t.Fatalf("a non-https JWKS URL: exit %d, want 2", r.Code)
	}

	good := w1File(t, []byte(`{"name":"`+name+`","jwksUrl":"https://example.com/`+runPrefix()+`keys"}`))

	plan, _ := w1CLIJSON(t, "W1b.12", "gctl", []int{0}, append([]string{"ai", "identity", "trust-domain", "create", "-f", good, "--dry-run"}, scope...)...)
	if items, _ := plan["items"].([]any); len(items) != 2 {
		t.Fatalf("the dry run plans %d items, want POST + read-back", len(items))
	}

	if w1Count(t, http.MethodPost, "/trust-domains") != 1 {
		t.Fatal("the CLI sent a trust-domain POST (only the raw empty-body probe may)")
	}

	status, body := rawDoJSON(t, http.MethodDelete, tdPath+"/"+runPrefix()+"td", nil)

	var generic map[string]any
	_ = json.Unmarshal(body, &generic)

	if _, isGeneric := generic["http_status"]; status != http.StatusNotFound || !isGeneric {
		t.Fatalf("DELETE trust-domains/{id}: %d, want the generic no-route 404", status)
	}

	if w1Fingerprint(t, tdPath) != before {
		t.Fatal("the trust domains changed")
	}

	w1NoBlocked(t)
}
