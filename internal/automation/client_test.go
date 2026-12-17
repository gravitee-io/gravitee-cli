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

package automation

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

const base = "/automation/organizations/DEFAULT/environments/DEFAULT/"

func newClient(inner client.GraviteeClient) (Client, *client.RecordingClient) {
	rec := client.NewRecordingClient(inner)

	return NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}), rec
}

func echo() *client.FakeClient {
	return &client.FakeClient{
		GetFunc:    func(string) ([]byte, error) { return []byte(`{"hrid":"h","token":"secret-literal-0001"}`), nil },
		PutFunc:    func(_ string, b any) ([]byte, error) { return json.Marshal(b) },
		DeleteFunc: func(string) error { return nil },
	}
}

func TestRoutes(t *testing.T) {
	c, rec := newClient(echo())

	sub := Ref{Kind: KindByName("Subscription"), Parent: "api.1", Hrid: "sub.1"}
	spg := Ref{Kind: KindByName("SharedPolicyGroup"), Hrid: "spg-1"}
	mcp := Ref{Kind: KindByName("McpProxy"), Hrid: "m-1"}

	_, _ = c.Get(sub)
	_, _ = c.Put(sub, json.RawMessage(`{"hrid":"sub.1"}`), false)
	_ = c.Delete(sub, false)
	_, _ = c.Put(mcp, json.RawMessage(`{}`), true)
	_ = c.Delete(spg, true)
	_, _ = c.GetAPIByUUID("6c530064-0b2c-4004-9300-640b2ca00499")

	want := []string{
		"GET " + base + "apis/api.1/subscriptions/sub.1",
		"PUT " + base + "apis/api.1/subscriptions",
		"DELETE " + base + "apis/api.1/subscriptions/sub.1",
		"PUT " + base + "aim/mcp-proxies?dryRun=true",
		"DELETE " + base + "shared-policy-groups/spg-1?dryRun=true",
		"GET " + base + "apis/6c530064-0b2c-4004-9300-640b2ca00499?hridContainsUUID=true",
	}

	var got []string
	for _, call := range rec.Calls() {
		got = append(got, call.String())
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls =\n%s", strings.Join(got, "\n"))
	}
}

// Live probe: a dry run the server would ignore is refused before
// any request.
func TestNoServerDryRunIsRefusedWithoutACall(t *testing.T) {
	c, rec := newClient(echo())

	if _, err := c.Put(Ref{Kind: KindByName("Subscription"), Parent: "a-1", Hrid: "s-1"}, nil, true); !errors.Is(err, ErrNoServerDryRun) {
		t.Fatalf("subscription dry-run PUT: %v", err)
	}

	for _, kind := range []string{"ApiV4Definition", "Application", "McpProxy", "AuthzSchema"} {
		if err := c.Delete(Ref{Kind: KindByName(kind), Hrid: "x-1"}, true); !errors.Is(err, ErrNoServerDryRun) {
			t.Fatalf("%s dry-run DELETE: %v", kind, err)
		}
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls = %v", rec.Calls())
	}
}

func TestIDsAreValidatedAndReadsRedacted(t *testing.T) {
	c, rec := newClient(echo())

	if _, err := c.Get(Ref{Kind: KindByName("Group"), Hrid: "../x"}); err == nil {
		t.Fatal("a dot-dot hrid was accepted")
	}

	if _, err := c.Get(Ref{Kind: KindByName("Subscription"), Hrid: "s"}); err == nil {
		t.Fatal("a nested kind without its parent was accepted")
	}

	if _, err := c.GetAPIByUUID("not-a-uuid"); err == nil {
		t.Fatal("a non-UUID id was accepted")
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls = %v", rec.Calls())
	}

	body, err := c.Get(Ref{Kind: KindByName("Group"), Hrid: "g-1"})
	if err != nil || strings.Contains(string(body), "secret-literal-0001") || !strings.Contains(string(body), redact.Mask) {
		t.Fatalf("Get is not redacted: %s %v", body, err)
	}

	raw, _ := c.GetUnredacted(Ref{Kind: KindByName("Group"), Hrid: "g-1"})
	if !strings.Contains(string(raw), "secret-literal-0001") {
		t.Fatal("GetUnredacted redacted the body")
	}

	r, err := c.Put(Ref{Kind: KindByName("Group"), Hrid: "g-1"}, json.RawMessage(`{"hrid":"g-1","password":"pw-literal-0002"}`), false)
	if err != nil || strings.Contains(string(r.State), "pw-literal-0002") {
		t.Fatalf("Put state is not redacted: %s", r.State)
	}
}

func TestFindings(t *testing.T) {
	ok := ParseState([]byte(`{"hrid":"x","errors":{"severe":["$.models: must have at least 1 items"],"warning":["w \u001b[31m"]}}`))
	if len(ok.Severe) != 1 || len(ok.Warning) != 1 || strings.Contains(ok.Warning[0], "\x1b") {
		t.Fatalf("state findings = %+v", ok)
	}

	if f := ParseState([]byte(`{"hrid":"x"}`)); f.Severe == nil || f.HasSevere() {
		t.Fatalf("no errors = %+v", f)
	}

	details := client.MapHTTPError(400, []byte(`{"httpStatus":400,"message":"bad","technicalCode":"api.invalid",
		"details":[{"message":"must not be blank","location":"spec.name"}]}`))
	if f, isFinding := ParseError(details); !isFinding || len(f.Severe) != 1 || f.Severe[0] != "spec.name: must not be blank" {
		t.Fatalf("400 details = %+v", f)
	}

	plain := client.MapHTTPError(400, []byte(`{"httpStatus":400,"message":"plan already subscribed","technicalCode":"plan.subscribed"}`))
	if f, _ := ParseError(plain); len(f.Severe) != 1 || !strings.HasPrefix(f.Severe[0], "plan.subscribed: ") {
		t.Fatalf("400 message = %+v", f)
	}

	if _, isFinding := ParseError(client.MapHTTPError(500, nil)); isFinding {
		t.Fatal("a 500 is not a finding")
	}

	echoed := client.MapHTTPError(400, []byte(`{"message":"bad token Bearer abcdefghijklmnopqrstuvwxyz012345"}`))
	if f, _ := ParseError(echoed); strings.Contains(f.Severe[0], "abcdefghijklmnop") {
		t.Fatalf("a server echo of a bearer survived: %q", f.Severe[0])
	}
}

func TestKindRegistry(t *testing.T) {
	seen := map[string]bool{}

	for _, k := range Kinds {
		if seen[k.Name] {
			t.Fatalf("duplicate kind %s", k.Name)
		}

		seen[k.Name] = true

		if k.Nested() != (k.ParentField != "") || (k.Tier != TierWrite && k.Tier != TierDangerous) {
			t.Fatalf("kind %s is inconsistent", k.Name)
		}
	}

	// Live-derived server dry-run capabilities.
	if KindByName("Subscription").DryRunPut || KindByName("ApiV4Definition").DryRunDelete || !KindByName("SharedPolicyGroup").DryRunDelete {
		t.Fatal("dry-run capabilities differ from the live probe")
	}

	for _, h := range []string{"a-b", "a.b_c-1", "x1y"} {
		if !ValidHrid(h) {
			t.Fatalf("%q rejected", h)
		}
	}

	for _, h := range []string{"a", "x1", "-ab", "ab-", "a/b", "a..b", strings.Repeat("a", 257)} {
		if ValidHrid(h) {
			t.Fatalf("%q accepted", h)
		}
	}

	if ImperativeHint("Agent") == "" || ImperativeHint("Application") != "" {
		t.Fatal("imperative hints")
	}
}

// The aim and authz modules refuse a '.' in an hrid (AimHrid, the authz
// Hrid); the core kinds accept one.
func TestModuleHridHasNoDot(t *testing.T) {
	for _, name := range []string{"AuthzSchema", "AuthzPdp", "AuthzEntity", "AuthzPolicy", "CatalogMcpServer", "McpProxy"} {
		if k := KindByName(name); !k.NoDotHrid() || ValidHridFor(k, "a.b_c-1") || !ValidHridFor(k, "a-b_c-1") {
			t.Fatalf("%s accepts a dotted hrid", name)
		}
	}

	if k := KindByName("ApiV4Definition"); k.NoDotHrid() || !ValidHridFor(k, "a.b_c-1") || !ValidHridFor(nil, "a.b") {
		t.Fatal("a core kind refuses a dotted hrid")
	}
}
