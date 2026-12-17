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

package client

import (
	"errors"
	"net/http"
	"regexp"
	"testing"
)

const authzBase = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz"

// testAllowList is a test-only allow-list for the RO-5 matrix (it admits
// evaluate, which the shipped list does not).
var testAllowList = []*regexp.Regexp{
	regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/(evaluate|policies/validate)$`),
}

const aimBase = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"

// N-6 (amendments, wp10-ro round 2): the shipped list admits exactly the four
// text-checking reads with SEC-S2 evidence (spikes: WP2 SEC-S2 evidence, WP5
// SB-AG-1, WP10 N-6) and the two B1 log searches (spikes B1-2), and nothing
// else; evaluate (authz check) stays out, and so does a log search with a
// paging query.
func TestShippedAllowListIsTheN6Set(t *testing.T) {
	allowed := []string{
		authzBase + "/policies/validate",
		authzBase + "/schema/validate",
		authzBase + "/schemas/impact",
		aimBase + "/catalog/agents/_parseCard",
		"/gamma/organizations/org-1/environments/env-2/modules/authz/schemas/impact",
		"/gamma/organizations/DEFAULT/environments/DEFAULT/observability/logs/search",
		"/management/v2/organizations/DEFAULT/environments/DEFAULT/logs/search",
	}
	refused := []string{
		authzBase + "/evaluate",
		authzBase + "/policies",
		authzBase + "/schemas",
		authzBase + "/schema",
		authzBase + "/schemas/impactx",
		authzBase + "/schemas/x/impact",
		authzBase + "/policies/validate/x",
		authzBase + "/scim/connections/_test",
		authzBase + "/scim/connections/_discover",
		aimBase + "/catalog/agents",
		aimBase + "/catalog/agents/_fetchCard",
		aimBase + "/catalog/agents/x/_parseCard",
		aimBase + "/catalog/knowledge/_fetchRemote",
		aimBase + "/workflow-tools/validate",
		aimBase + "/mcp-proxies/_import/preview",
		"/gamma/organizations/DEFAULT/environments/DEFAULT/observability/logs/search?page=1&perPage=10",
		"/gamma/organizations/DEFAULT/environments/DEFAULT/observability/traces/search",
		"/gamma/organizations/DEFAULT/environments/DEFAULT/observability/analytics/measures",
		"/gamma/organizations/DEFAULT/environments/DEFAULT/observability/logs/search/x",
		"/management/v2/organizations/DEFAULT/environments/DEFAULT/logs/search?page=2",
		"/management/v2/organizations/DEFAULT/environments/DEFAULT/apis/x/logs/search",
		"/management/v2/environments/DEFAULT/logs/search",
		"/management/v2/organizations/DEFAULT/environments/DEFAULT/analytics/measures",
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/edge/configuration/_validate",
		"/management/v2/organizations/DEFAULT/environments/DEFAULT/apis/_search",
		"/automation" + authzBase + "/policies/validate",
		// The RO-5 spellings, on a shipped entry.
		authzBase + "/policies/validate/",
		authzBase + "/policies/./validate",
		authzBase + "/Policies/validate",
		authzBase + "/policies/validate?x=1",
		authzBase + "/policies/validate;x=1",
		authzBase + "/policies%2Fvalidate",
		authzBase + "/x/..%2Fpolicies/validate",
		"/gamma/organizations/../environments/DEFAULT/modules/authz/policies/validate",
		"/gamma/organizations/%252e%252e/environments/DEFAULT/modules/aim/catalog/agents/_parseCard",
	}

	if len(ROPostAllowList) != 4 {
		t.Fatalf("ROPostAllowList has %d entries, want the 2 N-6 and 2 B1 patterns; a new entry needs SEC-S2 evidence and an amendment", len(ROPostAllowList))
	}

	rec := NewRecordingClient(nil)
	g := NewReadOnlyGuard(rec, ROPostAllowList)

	for _, p := range allowed {
		if _, err := g.Post(p, map[string]any{}); err != nil {
			t.Errorf("POST %s refused: %v", p, err)
		}
	}

	for _, p := range refused {
		var guardErr *GuardError
		if _, err := g.Post(p, nil); !errors.As(err, &guardErr) {
			t.Errorf("POST %s allowed, want GuardError", p)
		}
	}

	if len(rec.Calls()) != len(allowed) {
		t.Fatalf("inner client saw %d calls, want only the %d allowed POSTs", len(rec.Calls()), len(allowed))
	}
}

// TestGuardMatrix is the RO-5 table (05 §8.1).
func TestGuardMatrix(t *testing.T) {
	allowed := []string{authzBase + "/evaluate", authzBase + "/policies/validate"}
	refused := []string{
		authzBase + "/evaluate/../policies",
		authzBase + "/%2e%2e/policies",
		authzBase + "/%2E%2E/policies",
		authzBase + "/evaluate%2Fx",
		authzBase + "/evaluate/",
		authzBase + "//evaluate",
		authzBase + "/Evaluate",
		authzBase + "/evaluate?x=1",
		authzBase + "/policies?x=/evaluate",
		authzBase + "/evaluate#frag",
		authzBase + "/./evaluate",
		// The anchored pattern alone would accept these ([^/]+ matches a
		// dot segment): only the dot-segment check refuses them.
		"/gamma/organizations/../environments/DEFAULT/modules/authz/evaluate",
		"/gamma/organizations/DEFAULT/environments/./modules/authz/evaluate",
		// Encoded dots and slashes in a segment the pattern accepts: only
		// the encoded-character check refuses them (F3).
		"/gamma/organizations/%2e%2e/environments/DEFAULT/modules/authz/evaluate",
		"/gamma/organizations/a%2Fb/environments/DEFAULT/modules/authz/evaluate",
		"/gamma/organizations/a%5Cb/environments/DEFAULT/modules/authz/evaluate",
		// Path parameters and double encoding: Jetty-style servers treat
		// "..;" as "..", and "%252e" decodes to "%2e" on a second pass.
		"/gamma/organizations/..;/environments/DEFAULT/modules/authz/evaluate",
		"/gamma/organizations/x;y=1/environments/DEFAULT/modules/authz/evaluate",
		"/gamma/organizations/%252e%252e/environments/DEFAULT/modules/authz/evaluate",
		"/gamma/organizations/...x/environments/DEFAULT/modules/authz/evaluate",
		authzBase + "/policies",
		`/gamma\..\x`,
		"/automation/organizations/DEFAULT/environments/DEFAULT/authz/policies",
		"relative/evaluate",
	}

	rec := NewRecordingClient(nil)
	g := NewReadOnlyGuard(rec, testAllowList)

	for _, p := range allowed {
		if _, err := g.Post(p, map[string]any{}); err != nil {
			t.Errorf("POST %s refused: %v", p, err)
		}
	}

	for _, p := range refused {
		var guardErr *GuardError
		if _, err := g.Post(p, nil); !errors.As(err, &guardErr) {
			t.Errorf("POST %s allowed, want GuardError", p)
		}
	}

	if len(rec.Calls()) != len(allowed) {
		t.Fatalf("inner client saw %d calls, want only the %d allowed POSTs", len(rec.Calls()), len(allowed))
	}
}

func TestGuardRefusesWritesAndAllowsGet(t *testing.T) {
	rec := NewRecordingClient(nil)
	g := NewReadOnlyGuard(rec, testAllowList)

	if _, err := g.Get(authzBase + "/policies"); err != nil {
		t.Fatalf("GET refused: %v", err)
	}

	checks := map[string]error{}
	_, checks[http.MethodPut] = g.Put(authzBase+"/evaluate", nil)
	_, checks[http.MethodPatch] = g.Patch(authzBase+"/evaluate", nil)
	checks[http.MethodDelete] = g.Delete(authzBase + "/evaluate")

	for method, err := range checks {
		var guardErr *GuardError
		if !errors.As(err, &guardErr) || guardErr.Method != method {
			t.Errorf("%s: err = %v, want GuardError", method, err)
		}
	}

	if calls := rec.Calls(); len(calls) != 1 || calls[0].Method != http.MethodGet {
		t.Fatalf("inner client calls = %v, want only the GET", calls)
	}

	if g.Unwrap() != rec {
		t.Error("Unwrap must return the inner client")
	}
}

// F2: the allowed pattern embedded in a longer path, or extended after its
// end, is refused. These cases kill an unanchored allow-list.
func TestGuardRefusesPrefixAndSuffixExtensions(t *testing.T) {
	g := NewReadOnlyGuard(NewRecordingClient(nil), testAllowList)

	for _, p := range []string{
		"/x" + authzBase + "/evaluate",
		"/management/organizations/DEFAULT" + authzBase + "/evaluate",
		authzBase + "/evaluate/x",
		authzBase + "/evaluateX",
		authzBase + "/policies/validateX",
		"/automation/organizations/D/environments/D/modules/authz/evaluate",
		"/automation" + authzBase + "/evaluate",
	} {
		if g.PostAllowed(p) {
			t.Errorf("POST %s allowed, want refused", p)
		}
	}
}

// F2: every allow-list entry, shipped or test, is anchored at both ends.
func TestAllowListsAreAnchored(t *testing.T) {
	for name, list := range map[string][]*regexp.Regexp{"ROPostAllowList": ROPostAllowList, "testAllowList": testAllowList} {
		for _, re := range list {
			if !Anchored(re) {
				t.Errorf("%s entry %q is not anchored (^…$)", name, re)
			}
		}
	}
}

// F2: the guard itself ignores an unanchored entry (fails closed).
func TestGuardIgnoresUnanchoredPatterns(t *testing.T) {
	loose := []*regexp.Regexp{
		regexp.MustCompile(`/modules/authz/evaluate`),
		regexp.MustCompile(`^/gamma/.*/evaluate`),
		regexp.MustCompile(`/gamma/.*/evaluate$`),
		regexp.MustCompile(`^/gamma/.*/evaluate\$`),
	}

	g := NewReadOnlyGuard(NewRecordingClient(nil), loose)
	if g.PostAllowed(authzBase + "/evaluate") {
		t.Fatal("an unanchored pattern allowed a POST")
	}
}

// SEC3-R3-08: an allow-list entry written as [^/]+ does not accept raw
// spaces, non-ASCII look-alike dots, controls or a bad percent escape in a
// segment; RFC 3986 path characters and valid escapes still match.
func TestGuardRefusesNonRFC3986Segments(t *testing.T) {
	g := NewReadOnlyGuard(&FakeClient{}, []*regexp.Regexp{regexp.MustCompile(`^/o/[^/]+/authz/evaluate$`)})

	for _, seg := range []string{"．．", "x y", "x\ty", "café", "x%2", "x%zz", "x\x7f", "x\"y", "x<y", "x`y", "x|y", "x^y", "x{y}"} {
		if g.PostAllowed("/o/" + seg + "/authz/evaluate") {
			t.Errorf("segment %q allowed", seg)
		}
	}

	for _, seg := range []string{"DEFAULT", "a-b_c.d~e", "x%41y", "a:b@c", "a!$&'()*+,=b"} {
		if !g.PostAllowed("/o/" + seg + "/authz/evaluate") {
			t.Errorf("segment %q refused", seg)
		}
	}
}

// Review V-06: percent-escapes of C0 controls, DEL, ";", "?", "#" and of
// non-ASCII bytes are refused like their raw forms; escapes of ordinary
// printable characters still match.
func TestGuardRefusesUnsafePercentEscapes(t *testing.T) {
	g := NewReadOnlyGuard(&FakeClient{}, []*regexp.Regexp{regexp.MustCompile(`^/o/[^/]+/authz/evaluate$`)})

	for _, seg := range []string{
		"x%00", "x%0a", "x%0D", "x%1f", "x%7F", "x%3b", "x%3B", "x%3f", "x%23",
		"x%EF%BC%8E", "%ef%bc%8e%ef%bc%8e", "x%c3%a9", "x%80",
	} {
		if g.PostAllowed("/o/" + seg + "/authz/evaluate") {
			t.Errorf("segment %q allowed", seg)
		}
	}

	for _, seg := range []string{"x%20y", "x%41y", "x%7e", "x%40y", "x%3A"} {
		if !g.PostAllowed("/o/" + seg + "/authz/evaluate") {
			t.Errorf("segment %q refused", seg)
		}
	}
}
