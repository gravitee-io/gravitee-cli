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
	"strings"
	"sync"
	"testing"
)

// wp1-discovery fence additions (07 §3.2 item 7).
func init() {
	// SB-EDGE-3: certificate inspection persists nothing (daemon
	// authentication fingerprint unchanged before/after, spikes.md WP1).
	registerNonpersist(http.MethodPost,
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/edge/daemon-authentication/certificate/_validate$`)

	// W1b.10 / W1b.11: CIMD validation (AM fetches the URL, aim 6.0.0
	// CimdResource.validate needs only READ) and the AM connection test
	// (platform AmConnectionResource.test) persist nothing: the AM domain and
	// am-config fingerprints are unchanged before/after (spikes.md WP1-C1/C2).
	registerNonpersist(http.MethodPost,
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/identity/environments/[^/]+/domains/[^/]+/cimd/validate$`)
	// The AM connection test sends the STORED AM access token when the body
	// has none, so it passes only for the stored baseUrl (or none) or with a
	// run-supplied token (SR-WP1C-05).
	registerNonpersistBody(http.MethodPost,
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/platform/am/am-config/_test$`,
		amTestBodyAllowed(w1StoredAMBaseURL))

	// Creates named by /name (the default identity pointer).
	registerCreateCollection("credentials")
	registerCreateCollection("agent-identity-providers")
}

// w1StoredAMBaseURL is the baseUrl of the stack's stored AM connection, read
// once (GET through the safety proxy) when the fence first needs it; "" when
// it cannot be read, so only a body with its own token passes.
var w1StoredAMBaseURL = sync.OnceValue(func() string {
	status, body, err := rawRequest(http.MethodGet, gammaBase+"/modules/platform/am/am-config", nil, "dr-e2e-"+runID+"-fence")
	if err != nil || status != http.StatusOK {
		return ""
	}

	var cfg struct {
		BaseURL string `json:"baseUrl"`
	}

	if json.Unmarshal(body, &cfg) != nil {
		return ""
	}

	return cfg.BaseURL
})

// amTestBodyAllowed admits an AM connection test whose body carries its own
// serviceAccountAccessToken (a run-supplied token, whatever the URL), or
// whose baseUrl is absent or equal to the stored one: the stored token never
// leaves for another host through the proxy.
func amTestBodyAllowed(stored func() string) func(doc any, owned func(string) bool) bool {
	return func(doc any, _ func(string) bool) bool {
		m, ok := doc.(map[string]any)
		if !ok {
			return false
		}

		if tok, isStr := m["serviceAccountAccessToken"].(string); isStr && tok != "" {
			return true
		}

		raw, has := m["baseUrl"]
		if !has {
			return true
		}

		u, isStr := raw.(string)
		s := stored()

		return isStr && s != "" && strings.TrimRight(u, "/") == strings.TrimRight(s, "/")
	}
}

// SR-WP1C-05: the AM connection test passes the fence only when the stored
// token cannot leave for another host: no baseUrl, the stored baseUrl, or a
// body that carries its own token. Any other baseUrl is a FENCE-VIOLATION
// and never reaches the upstream.
func TestWP1FenceAMTestKeepsTheStoredTokenHome(t *testing.T) {
	const stored = "http://am-management.example.com:8093"

	accept := amTestBodyAllowed(func() string { return stored })
	none := func(string) bool { return false }

	for name, c := range map[string]struct {
		doc  any
		want bool
	}{
		"stored URL":             {map[string]any{"baseUrl": stored + "/"}, true},
		"no baseUrl":             {map[string]any{"defaultDomainHrid": "d"}, true},
		"own token, any URL":     {map[string]any{"baseUrl": "https://other.example.com", "serviceAccountAccessToken": "t"}, true},
		"other URL, stored tok":  {map[string]any{"baseUrl": "https://other.example.com"}, false},
		"empty token, other URL": {map[string]any{"baseUrl": "https://other.example.com", "serviceAccountAccessToken": ""}, false},
		"baseUrl not a string":   {map[string]any{"baseUrl": 1}, false},
		"not an object":          {[]any{}, false},
	} {
		if got := accept(c.doc, none); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}

	if amTestBodyAllowed(func() string { return "" })(map[string]any{"baseUrl": stored}, none) {
		t.Error("an unreadable stored URL admitted a baseUrl")
	}

	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)
	path := tGamma + "/modules/platform/am/am-config/_test"

	if code := send(t, p, http.MethodPost, path, `{"baseUrl":"https://other.example.com"}`); code != http.StatusForbidden || hits.Load() != 0 {
		t.Fatalf("a foreign baseUrl without a token: %d, upstream hits %d", code, hits.Load())
	}

	if code := send(t, p, http.MethodPost, path, `{"baseUrl":"https://other.example.com","serviceAccountAccessToken":"t"}`); code != http.StatusOK {
		t.Fatalf("a body with its own token: %d", code)
	}
}
