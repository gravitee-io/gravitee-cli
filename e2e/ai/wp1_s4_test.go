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
	"strings"
	"testing"
)

// w1ZeroID is an id no AM environment or domain holds.
const w1ZeroID = "00000000-0000-0000-0000-000000000000"

// w1Canon is a stable string of a decoded JSON value (keys sorted).
func w1Canon(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// w1RawIDs GETs a bare array or a {data} envelope and returns its ids,
// dr-e2e names left out (w1IDs).
func w1RawIDs(t *testing.T, path string) string {
	t.Helper()

	var v any

	w1RawJSON(t, path, &v)

	if m, ok := v.(map[string]any); ok {
		v = m["data"]
	}

	items, _ := v.([]any)

	return strings.Join(w1IDs(items), ",")
}

// w1CLIIDs runs a gctl-ro list leaf and returns the ids of its data.
func w1CLIIDs(t *testing.T, id string, args ...string) string {
	t.Helper()

	o, r := w1CLIJSON(t, id, "gctl-ro", []int{0}, args...)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	data, _ := o["data"].([]any)

	return strings.Join(w1IDs(data), ",")
}

// w1AssertPlatformEqualsRaw (W1b.1d): every platform read equals its raw
// GET (sandwich): am get field by field, env/domain lists and entrypoints by
// id set, domain get field by field; an AM domain or environment id AM does
// not hold exits 5 with empty stdout while the raw GET answers 403
// am_upstream_error (control, spikes.md WP1-C8).
func w1AssertPlatformEqualsRaw(t *testing.T, amEnv, dom string) {
	t.Helper()

	plat := gammaBase + "/modules/platform/am"

	sandwich(t, func() string {
		var raw map[string]any

		w1RawJSON(t, plat+"/am-config", &raw)

		return w1Canon(raw)
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1d", "gctl-ro", []int{0}, "ai", "platform", "am", "get")

		return w1Canon(o)
	})

	sandwich(t, func() string { return w1RawIDs(t, plat+"/environments") },
		func() string { return w1CLIIDs(t, "W1b.1d", "ai", "platform", "am", "env", "list") })

	domains := plat + "/environments/" + url.PathEscape(amEnv) + "/domains"

	sandwich(t, func() string { return w1RawIDs(t, domains) },
		func() string {
			return w1CLIIDs(t, "W1b.1d", "ai", "platform", "am", "domain", "list", "--am-env", amEnv)
		})

	sandwich(t, func() string {
		var raw map[string]any

		w1RawJSON(t, domains+"/"+url.PathEscape(dom), &raw)

		return w1Canon(raw)
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1d", "gctl-ro", []int{0}, "ai", "platform", "am", "domain", "get", dom, "--am-env", amEnv)

		return w1Canon(o)
	})

	sandwich(t, func() string { return w1RawIDs(t, domains+"/"+url.PathEscape(dom)+"/entrypoints") },
		func() string {
			return w1CLIIDs(t, "W1b.1d", "ai", "platform", "am", "domain", "entrypoints", dom, "--am-env", amEnv)
		})

	for _, c := range []struct {
		raw  string
		args []string
	}{
		{domains + "/" + w1ZeroID, []string{"ai", "platform", "am", "domain", "get", w1ZeroID, "--am-env", amEnv}},
		{domains + "/" + w1ZeroID + "/entrypoints", []string{"ai", "platform", "am", "domain", "entrypoints", w1ZeroID, "--am-env", amEnv}},
		{plat + "/environments/" + w1ZeroID + "/domains", []string{"ai", "platform", "am", "domain", "list", "--am-env", w1ZeroID}},
	} {
		status, body := rawGet(t, c.raw)

		var e struct {
			Code string `json:"code"`
		}

		_ = json.Unmarshal(body, &e)

		if status != http.StatusForbidden || e.Code != "am_upstream_error" {
			t.Fatalf("control: raw GET of an unknown id: %d %q, want 403 am_upstream_error", status, e.Code)
		}

		if r := runCLI(t, "W1b.1d", CLIOpts{}, "gctl-ro", append(c.args, "-o", "json")...); r.Code != 5 || strings.TrimSpace(r.Stdout) != "" {
			t.Fatalf("%s: exit %d, want 5 with empty stdout", strings.Join(c.args, " "), r.Code)
		}
	}
}

// w1AssertProviderAndTrustReads (W1b.1e): provider list holds exactly the
// raw provider ids, am-status equals the raw answer, trust-domain list holds
// exactly the raw trust-domain ids (sandwich, gctl-ro).
func w1AssertProviderAndTrustReads(t *testing.T, amEnv, dom string, scope []string) {
	t.Helper()

	idps := gammaBase + "/modules/aim/catalog/agent-identity-providers"

	sandwich(t, func() string { return w1RawIDs(t, idps+"?page=1&perPage=100") },
		func() string { return w1CLIIDs(t, "W1b.1e", "ai", "identity", "provider", "list", "--all") })

	sandwich(t, func() string {
		var raw map[string]any

		w1RawJSON(t, idps+"/access-management", &raw)

		return w1Canon(raw)
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1e", "gctl-ro", []int{0}, "ai", "identity", "provider", "am-status")

		return w1Canon(o)
	})

	td := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom) + "/trust-domains"

	sandwich(t, func() string { return w1RawIDs(t, td) },
		func() string {
			return w1CLIIDs(t, "W1b.1e", append([]string{"ai", "identity", "trust-domain", "list"}, scope...)...)
		})
}

// W1b.12b: the list check of `identity trust-domain create`, live without a
// write. For a trust domain the AM domain already holds (discovered at run
// time; SKIP when there is none): the name with another (https) JWKS URL
// exits 6 with empty stdout, its dry run too; a re-run with the held JWKS URL
// is status exists when that URL passes the https rule, else exit 2 before
// any request (the stack's own trust domain uses an in-network http URL).
// No POST reaches the stack and the trust-domain list is unchanged. (The
// create itself stays BLOCKED-PRODUCT: W1b.12.)
func TestW1b12b_TrustDomainCreateHeldName(t *testing.T) {
	requireLive(t)

	amEnv, dom := w1AMScope(t)
	scope := []string{"--am-env", amEnv, "--domain", dom}
	td := gammaBase + "/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(dom) + "/trust-domains"

	var held []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		JwksURL string `json:"jwksUrl"`
	}

	w1RawJSON(t, td, &held)

	if len(held) == 0 || held[0].JwksURL == "" {
		t.Skip("pending S#: the AM default domain holds no JWKS trust domain")
	}

	before := w1Fingerprint(t, td)
	posts := w1Count(t, http.MethodPost, "/trust-domains")
	h := held[0]
	create := append([]string{"ai", "identity", "trust-domain", "create"}, scope...)
	other, _ := json.Marshal(map[string]string{"name": h.Name, "jwksUrl": "https://example.com/" + runPrefix() + "keys"})

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		args := append(append(append([]string{}, create...), "-f", w1File(t, other), "-o", "json"), extra...)
		if r := runCLI(t, "W1b.12b", CLIOpts{}, "gctl", args...); r.Code != 6 || strings.TrimSpace(r.Stdout) != "" {
			t.Fatalf("the held name with another JWKS URL %v: exit %d, want 6 with empty stdout", extra, r.Code)
		}
	}

	same, _ := json.Marshal(map[string]string{"name": h.Name, "jwksUrl": h.JwksURL})
	r := runCLI(t, "W1b.12b", CLIOpts{}, "gctl", append(create, "-f", w1File(t, same), "-o", "json")...)

	var o map[string]any
	_ = json.Unmarshal([]byte(r.Stdout), &o)

	switch {
	case strings.HasPrefix(h.JwksURL, "https://"):
		if r.Code != 0 || o["status"] != "exists" || o["id"] != h.ID {
			t.Fatalf("re-run: exit %d status %v, want 0 exists with the held id", r.Code, o["status"])
		}
	case r.Code != 2:
		t.Fatalf("re-run with a non-https JWKS URL: exit %d, want 2 (the https rule)", r.Code)
	}

	if n := w1Count(t, http.MethodPost, "/trust-domains"); n != posts {
		t.Fatalf("the CLI sent %d trust-domain POST(s)", n-posts)
	}

	if w1Fingerprint(t, td) != before {
		t.Fatal("the trust domains changed")
	}

	w1NoBlocked(t)
	t.Logf("W1b.12b: %d trust domain(s) held; held name refused (6), re-run exit %d", len(held), r.Code)
}
