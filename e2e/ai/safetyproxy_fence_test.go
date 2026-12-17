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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Fence self-tests (acceptance 11). They run against a local httptest
// upstream, never the live stack.

func fenceUpstream(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	var hits atomic.Int32

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(up.Close)

	return up, &hits
}

func send(t *testing.T, p *SafetyProxy, method, path, body string, header ...string) int {
	t.Helper()

	req, _ := http.NewRequestWithContext(context.Background(), method, p.URL()+path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	return resp.StatusCode
}

func TestSafetyProxyReadonlyBlocksEveryNonGET(t *testing.T) {
	up, hits := fenceUpstream(t)

	p, err := NewSafetyProxy(up.URL, modeReadonly, "abcd1234")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if send(t, p, http.MethodGet, "/gamma/x", "") != 200 {
		t.Fatal("GET must pass")
	}

	for _, m := range []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		if code := send(t, p, m, "/automation/x/dr-e2e-abcd1234-1", `{"hrid":"dr-e2e-abcd1234-1"}`); code != 403 {
			t.Errorf("%s got %d, want 403 in readonly mode", m, code)
		}
	}

	if hits.Load() != 1 || len(p.Violations()) != 5 || p.ForwardedNonGET() != 0 {
		t.Fatalf("upstream hits=%d violations=%d forwarded=%d", hits.Load(), len(p.Violations()), p.ForwardedNonGET())
	}

	if recs := p.Records(); len(recs) != 6 || recs[0].Method != http.MethodGet || recs[0].Blocked {
		t.Fatalf("log = %+v", recs)
	}
}

// The fence self-tests use the DEFAULT org and env, like the live stack.
const (
	tGamma = "/gamma/organizations/DEFAULT/environments/DEFAULT"
	tAIM   = tGamma + "/modules/aim"
	tV2    = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
	tAuto  = "/automation/organizations/DEFAULT/environments/DEFAULT"
)

// writeProxy starts a write-mode proxy for run abcd1234 with the DEFAULT
// org/env base.
func writeProxy(t *testing.T, upstream string) *SafetyProxy {
	t.Helper()
	t.Setenv("GCTL_ORG", "DEFAULT")
	t.Setenv("GCTL_ENV", "DEFAULT")

	p, err := NewSafetyProxy(upstream, modeWrite, "abcd1234")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)

	return p
}

func TestSafetyProxyWriteModeFence(t *testing.T) {
	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)

	allowed := []struct{ method, path, body string }{
		{http.MethodPut, tAuto + "/aim/mcp-proxies", `{"hrid":"dr-e2e-abcd1234-1"}`},
		{http.MethodDelete, tAuto + "/aim/mcp-proxies/dr-e2e-abcd1234-1", ""},
	}

	for _, a := range allowed {
		if code := send(t, p, a.method, a.path, a.body); code != 200 {
			t.Errorf("%s %s got %d, want 200", a.method, a.path, code)
		}
	}

	p.Register("11111111-2222-4333-8444-555555555555")

	if code := send(t, p, http.MethodDelete, tAIM+"/agents/11111111-2222-4333-8444-555555555555", ""); code != 200 {
		t.Errorf("registered id refused: %d", code)
	}

	p.Register("..")
	p.Register("a;b")

	refused := []struct{ method, path, body string }{
		{http.MethodPut, tAuto + "/aim/mcp-proxies", `{"hrid":"demo-proxy"}`},
		{http.MethodPut, tAuto + "/aim/mcp-proxies", `{"hrid":"dr-e2e-ffffffff-1"}`},
		{http.MethodDelete, tAIM + "/agents/someone-elses-id", ""},
		// Dot segments after a prefixed or registered segment (review E2E-fence).
		{http.MethodDelete, tV2 + "/apis/dr-e2e-abcd1234-1/../victim", ""},
		{http.MethodDelete, tV2 + "/apis/dr-e2e-abcd1234-1/%2e%2e/victim", ""},
		{http.MethodDelete, tV2 + "/apis/dr-e2e-abcd1234-1/..;/victim", ""},
		{http.MethodDelete, tAIM + "/agents/11111111-2222-4333-8444-555555555555/..;/victim", ""},
		{http.MethodDelete, tAIM + "/..", ""},
		// The prefix in a body never allows a write to someone else's object (F10).
		{http.MethodPut, tV2 + "/apis/victim", `{"description":"dr-e2e-abcd1234-x"}`},
		{http.MethodPut, tAuto + "/aim/mcp-proxies", `{"hrid":"demo-proxy","description":"dr-e2e-abcd1234-x"}`},
		{http.MethodPut, tAuto + "/aim/mcp-proxies", `{"hrid":"demo-proxy","name":"dr-e2e-abcd1234-x"}`},
		{http.MethodPost, tAIM + "/agents/victim/_stop", `{"name":"dr-e2e-abcd1234-x"}`},
		{http.MethodPut, tAIM + "/mcp-proxies", `{"hrid":"dr-e2e-abcd1234-2"}`},
		// An owned Automation path cannot upsert another object by hrid.
		{http.MethodPut, tAuto + "/aim/mcp-proxies/dr-e2e-abcd1234-1", `{"hrid":"demo-proxy"}`},
		// No base, or not the configured one.
		{http.MethodDelete, "/gamma/x/dr-e2e-abcd1234-1", ""},
		{http.MethodDelete, "/automation/aim/mcp-proxies/dr-e2e-abcd1234-1", ""},
		{http.MethodDelete, "/management/v2/organizations/OTHER/environments/DEFAULT/apis/dr-e2e-abcd1234-1", ""},
	}

	for _, r := range refused {
		if code := send(t, p, r.method, r.path, r.body); code != 403 {
			t.Errorf("%s %s %s got %d, want 403", r.method, r.path, r.body, code)
		}
	}

	if code := send(t, p, http.MethodPost, tAIM+"/agents", `{"name":"dr-e2e-abcd1234-3"}`); code != 200 {
		t.Errorf("POST create with this run's name refused: %d", code)
	}

	if hits.Load() != 4 || len(p.Violations()) != len(refused) {
		t.Fatalf("hits=%d violations=%d", hits.Load(), len(p.Violations()))
	}
}

// Review V-01: ownership is positional. A segment of this run (or a
// registered id) anywhere in the path does not open a sub-resource of a
// demo object, and a create on a nested collection needs an owned parent.
func TestSafetyProxyWriteFenceIsPositional(t *testing.T) {
	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)
	p.Register("11111111-2222-4333-8444-555555555555")

	const mine, reg = "dr-e2e-abcd1234-api", "11111111-2222-4333-8444-555555555555"

	refused := []struct{ method, path, body string }{
		// The verifier's four probes.
		{http.MethodPost, tV2 + "/apis/demo-id/plans", `{"name":"dr-e2e-abcd1234-p"}`},
		{http.MethodPut, tV2 + "/apis/demo-id/metadata/dr-e2e-abcd1234-k", `{}`},
		{http.MethodDelete, tV2 + "/apis/demo-id/dr-e2e-abcd1234-x", ""},
		{http.MethodDelete, "/management/v2/organizations/DEFAULT/environments/dr-e2e-abcd1234-x/apis/demo-id", ""},
		// The same shapes with a registered id after the demo id.
		{http.MethodDelete, tV2 + "/apis/demo-id/plans/" + reg, ""},
		{http.MethodPost, tV2 + "/apis/demo-id/plans/" + reg + "/_close", ""},
		// A demo id after an owned parent is still a demo id.
		{http.MethodDelete, tV2 + "/apis/" + mine + "/plans/demo-plan", ""},
		{http.MethodPost, tV2 + "/apis/" + mine + "/subscriptions/demo-sub/_close", ""},
		// The owned segment in the org or env position.
		{http.MethodDelete, "/management/v2/organizations/dr-e2e-abcd1234-o/environments/DEFAULT/apis/demo-id", ""},
		// A word that is not a route literal in front of an owned segment.
		{http.MethodDelete, tAIM + "/demo-studio/dr-e2e-abcd1234-x", ""},
	}

	for _, r := range refused {
		if code := send(t, p, r.method, r.path, r.body); code != 403 {
			t.Errorf("%s %s got %d, want 403", r.method, r.path, code)
		}
	}

	if hits.Load() != 0 {
		t.Fatalf("upstream saw %d refused request(s)", hits.Load())
	}

	allowed := []struct{ method, path, body string }{
		{http.MethodPost, tV2 + "/apis/" + mine + "/plans", `{"name":"any plan name"}`},
		{http.MethodPut, tV2 + "/apis/" + mine + "/metadata/dr-e2e-abcd1234-k", `{}`},
		{http.MethodPost, tV2 + "/apis/" + reg + "/plans/" + mine + "/_publish", ""},
		{http.MethodPost, tAIM + "/mcp-proxies/" + reg + "/_deploy", ""},
		{http.MethodDelete, tV2 + "/apis/" + mine, ""},
	}

	for _, a := range allowed {
		if code := send(t, p, a.method, a.path, a.body); code != 200 {
			t.Errorf("%s %s got %d, want 200", a.method, a.path, code)
		}
	}
}

// Review V-04: a create never names an existing object by id or crossId,
// and a create response cannot register a route word or the org/env id.
func TestSafetyProxyCreateNeverNamesAnotherObject(t *testing.T) {
	answer := `{"id":"DEFAULT"}`
	status := http.StatusCreated
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(up.Close)

	p := writeProxy(t, up.URL)

	for _, body := range []string{
		`{"name":"dr-e2e-abcd1234-x","id":"demo-id"}`,
		`{"name":"dr-e2e-abcd1234-x","crossId":"demo-cross"}`,
		`{"name":"dr-e2e-abcd1234-x","id":"dr-e2e-ffffffff-x"}`,
	} {
		if code := send(t, p, http.MethodPost, tV2+"/apis", body); code != 403 {
			t.Errorf("POST %s: %d, want 403", body, code)
		}
	}

	if code := send(t, p, http.MethodPost, tV2+"/apis/dr-e2e-abcd1234-api/plans", `{"id":"demo-plan"}`); code != 403 {
		t.Errorf("nested create naming a demo id: %d, want 403", code)
	}

	if code := send(t, p, http.MethodPut, tAuto+"/aim/mcp-proxies", `{"hrid":"dr-e2e-abcd1234-1","id":"demo-id"}`); code != 403 {
		t.Errorf("Automation upsert naming a demo id: %d, want 403", code)
	}

	// The upstream answers {"id":"DEFAULT"}, then "apis", then a route word:
	// none is registered, so a demo object stays out of reach.
	for _, id := range []string{"DEFAULT", "apis", "modules"} {
		answer = `{"id":"` + id + `"}`

		if code := send(t, p, http.MethodPost, tV2+"/apis", `{"name":"dr-e2e-abcd1234-x"}`); code != status {
			t.Fatalf("create: %d", code)
		}
	}

	for _, path := range []string{tV2 + "/apis/demo-id", tV2 + "/apis/DEFAULT", tV2 + "/apis"} {
		if code := send(t, p, http.MethodDelete, path, ""); code != 403 {
			t.Errorf("DELETE %s after a broad id answer: %d, want 403", path, code)
		}
	}

	p.Register("DEFAULT")
	p.Register("plans")

	p.mu.Lock()
	n := len(p.registry)
	p.mu.Unlock()

	if n != 0 {
		t.Fatalf("registry holds %d route word or base id(s)", n)
	}

	// A create's own id and crossId are registered.
	answer = `{"id":"11111111-2222-4333-8444-000000000009","crossId":"22222222-2222-4333-8444-000000000009"}`
	if code := send(t, p, http.MethodPost, tV2+"/apis", `{"name":"dr-e2e-abcd1234-y"}`); code != status {
		t.Fatalf("create: %d", code)
	}

	if code := send(t, p, http.MethodPost, tV2+"/apis/11111111-2222-4333-8444-000000000009/plans",
		`{"crossId":"22222222-2222-4333-8444-000000000009"}`); code != status {
		t.Errorf("create under the registered id with its own crossId: %d, want 200", code)
	}
}

// Review V-02: the Automation dry-run rule needs a clean path and exactly
// one dryRun=true, in nonpersist and write mode.
func TestSafetyProxyDryRunNeedsACleanPath(t *testing.T) {
	up, hits := fenceUpstream(t)

	for _, mode := range []fenceMode{modeNonpersist, modeWrite} {
		t.Setenv("GCTL_ORG", "DEFAULT")
		t.Setenv("GCTL_ENV", "DEFAULT")

		p, err := NewSafetyProxy(up.URL, mode, "abcd1234")
		if err != nil {
			t.Fatal(err)
		}

		for _, path := range []string{
			"/automation/../management/v2/organizations/DEFAULT/environments/DEFAULT/apis/demo-id?dryRun=true",
			"/automation/%2e%2e/management/v2/organizations/DEFAULT/environments/DEFAULT/apis/demo-id?dryRun=true",
			"/automation/%2E%2E/x?dryRun=true",
			"/automation/x/..;/y?dryRun=true",
			tAuto + "/aim/mcp-proxies?dryRun=true&dryRun=false",
			tAuto + "/aim/mcp-proxies?dryRun=false&dryRun=true",
			tAuto + "/aim/mcp-proxies?dryRun=TRUE",
		} {
			if code := send(t, p, http.MethodPut, path, `{"hrid":"demo-proxy"}`); code != 403 {
				t.Errorf("%s: PUT %s got %d, want 403", mode, path, code)
			}
		}

		if code := send(t, p, http.MethodPut, tAuto+"/aim/mcp-proxies?dryRun=true", `{"hrid":"demo-proxy"}`); code != 200 {
			t.Errorf("%s: a clean dry run got %d, want 200", mode, code)
		}

		p.Close()
	}

	if hits.Load() != 2 {
		t.Fatalf("upstream hits = %d, want the 2 clean dry runs only", hits.Load())
	}
}

// A method override is refused in every mode, also on GET, in any spelling
// (review V-07).
func TestSafetyProxyRefusesMethodOverride(t *testing.T) {
	up, hits := fenceUpstream(t)

	for _, mode := range []fenceMode{modeReadonly, modeNonpersist, modeWrite} {
		p, err := NewSafetyProxy(up.URL, mode, "abcd1234")
		if err != nil {
			t.Fatal(err)
		}

		for _, h := range []string{
			"X-HTTP-Method-Override", "X-Method-Override", "X-HTTP-Method", "X-Original-Method",
			"X_HTTP_METHOD_OVERRIDE", "x-http-method-override", "X_Method_Override",
		} {
			if code := send(t, p, http.MethodGet, tAIM+"/agents/dr-e2e-abcd1234-1", "", h, "DELETE"); code != 403 {
				t.Errorf("%s: GET with %s got %d, want 403", mode, h, code)
			}
		}

		for _, q := range []string{"?_method=DELETE", "?_METHOD=DELETE", "?_Method=PUT"} {
			if code := send(t, p, http.MethodGet, tAIM+"/agents"+q, ""); code != 403 {
				t.Errorf("%s: GET %s got %d, want 403", mode, q, code)
			}
		}

		p.Close()
	}

	if hits.Load() != 0 {
		t.Fatalf("upstream saw %d overridden requests", hits.Load())
	}
}

// The raw cross-check client never follows a redirect, so the bearer token
// is never re-sent to a redirect target.
func TestRawClientDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Int32

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Add(1)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/x", http.StatusFound)
	}))
	defer redirector.Close()

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, redirector.URL, nil)

	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound || followed.Load() != 0 {
		t.Fatalf("status %d, redirect followed %d time(s)", resp.StatusCode, followed.Load())
	}
}

func TestSafetyProxyNonpersistMode(t *testing.T) {
	up, _ := fenceUpstream(t)

	p, err := NewSafetyProxy(up.URL, modeNonpersist, "abcd1234")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if send(t, p, http.MethodPost, "/gamma/organizations/D/environments/D/modules/authz/evaluate", "{}") != 200 ||
		send(t, p, http.MethodPut, "/automation/organizations/D/environments/D/aim/mcp-proxies?dryRun=true", "{}") != 200 {
		t.Fatal("documented non-persisting calls must pass")
	}

	if send(t, p, http.MethodPost, "/gamma/organizations/D/environments/D/modules/authz/policies", "{}") != 403 ||
		send(t, p, http.MethodPut, "/automation/organizations/D/environments/D/aim/mcp-proxies", "{}") != 403 {
		t.Fatal("persisting calls must be blocked in nonpersist mode")
	}
}

// The approvals are recorded (amendment 2026-12-14), but a run is still
// readonly unless it asks for a mode AND sets that mode's switch.
func TestLiveModeNeedsTheModeAndItsSwitch(t *testing.T) {
	if !writeApprovalGranted || !nonpersistApprovalGranted {
		t.Fatal("G0-write and G0-nonpersist are approved (amendment 2026-12-14)")
	}

	for _, tc := range []struct {
		mode, writes, nonpersist string
		want                     fenceMode
	}{
		{"", "1", "1", modeReadonly},
		{"write", "", "", modeReadonly},
		{"write", "0", "", modeReadonly},
		{"write", "1", "", modeWrite},
		{"nonpersist", "", "", modeReadonly},
		{"nonpersist", "", "1", modeNonpersist},
		{"nonpersist", "1", "", modeReadonly},
		{"bogus", "1", "1", modeReadonly},
	} {
		t.Setenv("E2E_MODE", tc.mode)
		t.Setenv("DR_E2E_ALLOW_WRITES", tc.writes)
		t.Setenv("E2E_ALLOW_NONPERSIST", tc.nonpersist)

		if got := liveMode(); got != tc.want {
			t.Errorf("E2E_MODE=%q writes=%q nonpersist=%q: %s, want %s", tc.mode, tc.writes, tc.nonpersist, got, tc.want)
		}
	}
}

// Review V-07: a test run never adopts a given run id; only the sweep does.
func TestRunIDIsAdoptedOnlyBySweep(t *testing.T) {
	const given = "0a1b2c3d"

	for _, tc := range []struct {
		id, sweep string
		adopt     bool
	}{
		{given, "", false},
		{given, "0", false},
		{given, "1", true},
		{"0A1B2C3D", "1", false},
		{"not-a-run", "1", false},
	} {
		t.Setenv("E2E_RUN_ID", tc.id)
		t.Setenv("E2E_RUN_SWEEP", tc.sweep)

		got := newRunID()
		if (got == tc.id) != tc.adopt || !runIDRE.MatchString(got) {
			t.Errorf("E2E_RUN_ID=%q E2E_RUN_SWEEP=%q: run id %q, adopt want %v", tc.id, tc.sweep, got, tc.adopt)
		}
	}
}

// 07 §3.2 hooks: a registered collection's nested identity pointer allows
// this run's create and refuses a foreign one; every identity field must
// carry the prefix; the id of an allowed create is registered.
func TestSafetyProxyCreateCollectionHook(t *testing.T) {
	t.Cleanup(func() { delete(createCollections, "dr-test-things") })

	registerCreateCollection("dr-test-things", "/definition/name", "/entityId")
	registerPathWord("dr-test-things")
	t.Cleanup(func() { delete(pathWords, "dr-test-things") })

	created := `{"id":"11111111-2222-4333-8444-000000000001"}`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(created))
		}
	}))
	t.Cleanup(up.Close)

	p := writeProxy(t, up.URL)

	for body, want := range map[string]int{
		`{"definition":{"name":"dr-e2e-abcd1234-n"}}`:                                201,
		`{"definition":{"name":"dr-e2e-abcd1234-n"},"entityId":"dr-e2e-abcd1234-e"}`: 201,
		`{"definition":{"name":"demo-thing"}}`:                                       403,
		`{"definition":{"name":"dr-e2e-ffffffff-n"}}`:                                403,
		`{"definition":{"name":"dr-e2e-abcd1234-n"},"entityId":"demo-entity"}`:       403,
		`{"name":"dr-e2e-abcd1234-n"}`:                                               403, // not one of this collection's pointers
		`{"definition":{"name":["dr-e2e-abcd1234-n"]}}`:                              403,
	} {
		if code := send(t, p, http.MethodPost, tAIM+"/dr-test-things", body); code != want {
			t.Errorf("POST %s: %d, want %d", body, code, want)
		}
	}

	if code := send(t, p, http.MethodDelete, tAIM+"/dr-test-things/11111111-2222-4333-8444-000000000001", ""); code != 200 {
		t.Errorf("DELETE of the created id: %d, want 200 (auto-registered)", code)
	}

	if code := send(t, p, http.MethodDelete, tAIM+"/dr-test-things/11111111-2222-4333-8444-000000000002", ""); code != 403 {
		t.Errorf("DELETE of an unknown id: %d, want 403", code)
	}

	for _, bad := range []string{"dr-e2e-abcd1234-x", "a/b", "", "1abc"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("registerPathWord(%q) must panic", bad)
				}
			}()
			registerPathWord(bad)
		}()
	}

	defer func() {
		if recover() == nil {
			t.Error("registerCreateCollection must refuse a pointer without a leading /")
		}
	}()
	registerCreateCollection("dr-test-things", "name")
}

// A registered non-persisting call passes in nonpersist and write mode only.
func TestSafetyProxyNonpersistHook(t *testing.T) {
	saved := append([]nonpersistRule(nil), nonpersistAllowList...)
	t.Cleanup(func() { nonpersistAllowList = saved })

	registerNonpersist(http.MethodPost, `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/dr-test/_validate$`)

	up, _ := fenceUpstream(t)
	path := "/gamma/organizations/D/environments/D/modules/aim/dr-test/_validate"

	for mode, want := range map[fenceMode]int{modeReadonly: 403, modeNonpersist: 200, modeWrite: 200} {
		p, err := NewSafetyProxy(up.URL, mode, "abcd1234")
		if err != nil {
			t.Fatal(err)
		}

		if code := send(t, p, http.MethodPost, path, "{}"); code != want {
			t.Errorf("%s: %d, want %d", mode, code, want)
		}

		if code := send(t, p, http.MethodPut, path, "{}"); code != 403 {
			t.Errorf("%s: PUT on a POST-only rule: %d, want 403", mode, code)
		}

		if code := send(t, p, http.MethodPost, path+"/../x", "{}"); code != 403 {
			t.Errorf("%s: dot segment after the rule: %d, want 403", mode, code)
		}

		p.Close()
	}

	defer func() {
		if recover() == nil {
			t.Error("registerNonpersist must refuse an unanchored pattern")
		}
	}()
	registerNonpersist(http.MethodPost, `/x`)
}

// Review SEC3-R3-06: the raw client ignores HTTP(S)_PROXY and goes through
// the safety proxy, where its requests are logged under the test's name.
func TestRawClientGoesThroughTheSafetyProxy(t *testing.T) {
	tr, ok := rawClient.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("rawClient must use a transport with Proxy=nil")
	}

	saved, savedToken := proxy, liveToken
	t.Cleanup(func() { proxy, liveToken = saved, savedToken })

	up, hits := fenceUpstream(t)

	p, err := NewSafetyProxy(up.URL, modeReadonly, "abcd1234")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	proxy, liveToken = p, "synthetic"

	if status, _ := rawGet(t, "/gamma/x"); status != 200 || hits.Load() != 1 {
		t.Fatalf("raw GET: status %d, upstream hits %d", status, hits.Load())
	}

	recs := p.Records()
	if len(recs) != 1 || recs[0].Test != t.Name() || recs[0].Method != http.MethodGet {
		t.Fatalf("proxy log = %+v, want one GET under %s", recs, t.Name())
	}

	if status, _ := rawDoJSON(t, http.MethodPost, "/gamma/x/apis", map[string]string{"name": "dr-e2e-abcd1234-x"}); status != 403 || hits.Load() != 1 {
		t.Fatalf("raw POST in readonly mode: status %d, upstream hits %d; want 403 and no forward", status, hits.Load())
	}
}

func TestRawClientRefusesNonGET(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("rawDo must panic on a non-GET method")
		}
	}()

	rawDo(t, http.MethodDelete, "/x")
}

func TestEventuallyPollsUntilTrue(t *testing.T) {
	n := 0

	eventually(t, time.Second, time.Millisecond, func() (bool, string) {
		n++

		return n >= 3, "n"
	})

	if n != 3 {
		t.Fatalf("polled %d times, want 3", n)
	}
}

// A sweep reuses the id of the run it cleans up: its log goes to its own
// file, so the run's requests.ndjson survives.
func TestSweepLogDoesNotOverwriteTheRunLog(t *testing.T) {
	up, _ := fenceUpstream(t)

	p, err := NewSafetyProxy(up.URL, modeReadonly, "abcd1234")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	dir := t.TempDir()

	t.Setenv("E2E_RUN_SWEEP", "")

	if err := p.WriteLog(dir); err != nil {
		t.Fatal(err)
	}

	t.Setenv("E2E_RUN_SWEEP", "1")

	if err := p.WriteLog(dir); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"requests.ndjson", "sweep-requests.ndjson"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// SR-WP5-08 / incident N-1: a 200 that answers a create with an EXISTING
// object (the manual catalog source singleton) does not make that object
// this run's; a 201, a 200 that names this run, and an Automation upsert
// (keyed by this run's hrid) do.
func TestSafetyProxyRegistersOnlyNewOrRunNamedObjects(t *testing.T) {
	registerCreateCollection("dr-test-things", "/definition/name")
	registerPathWord("dr-test-things")
	t.Cleanup(func() {
		delete(createCollections, "dr-test-things")
		delete(pathWords, "dr-test-things")
	})

	status, answer := http.StatusOK, ""
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(answer))
		}
	}))
	t.Cleanup(up.Close)

	p := writeProxy(t, up.URL)
	create := `{"definition":{"name":"dr-e2e-abcd1234-src"}}`

	for _, c := range []struct {
		name   string
		path   string
		method string
		status int
		answer string
		owned  bool
	}{
		{"200 with an existing object", tAIM + "/dr-test-things", http.MethodPost, 200, `{"id":"11111111-2222-4333-8444-00000000000a","definition":{"name":"Manual"}}`, false},
		{"200 with another run's object", tAIM + "/dr-test-things", http.MethodPost, 200, `{"id":"11111111-2222-4333-8444-00000000000b","definition":{"name":"dr-e2e-ffffffff-src"}}`, false},
		{"201 with a new object", tAIM + "/dr-test-things", http.MethodPost, 201, `{"id":"11111111-2222-4333-8444-00000000000c","definition":{"name":"Manual"}}`, true},
		{"200 naming this run", tAIM + "/dr-test-things", http.MethodPost, 200, `{"id":"11111111-2222-4333-8444-00000000000d","definition":{"name":"dr-e2e-abcd1234-src"}}`, true},
		{"Automation upsert 200", tAuto + "/aim/mcp-proxies", http.MethodPut, 200, `{"id":"11111111-2222-4333-8444-00000000000e"}`, true},
	} {
		status, answer = c.status, c.answer
		body := create

		if c.method == http.MethodPut {
			body = `{"hrid":"dr-e2e-abcd1234-up","name":"dr-e2e-abcd1234-up"}`
		}

		if code := send(t, p, c.method, c.path, body); code != c.status {
			t.Fatalf("%s: create got %d", c.name, code)
		}

		var id struct {
			ID string `json:"id"`
		}

		_ = json.Unmarshal([]byte(c.answer), &id)

		status, answer = http.StatusNoContent, ""

		want := http.StatusForbidden
		if c.owned {
			want = http.StatusNoContent
		}

		if code := send(t, p, http.MethodDelete, tAIM+"/dr-test-things/"+id.ID, ""); code != want {
			t.Errorf("%s: DELETE of the answered id got %d, want %d", c.name, code, want)
		}
	}
}
