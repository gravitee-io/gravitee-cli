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

package gamma

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

func apiOfType(apiType string) *client.RecordingClient {
	return client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		return []byte(`{"id":"a1","type":"` + apiType + `","name":"n"}`), nil
	}})
}

func TestResolveProxyType(t *testing.T) {
	for apiType, want := range map[string]ProxyType{"LLM_PROXY": LLMProxy, "MCP_PROXY": MCPProxy, "A2A_PROXY": A2AProxy} {
		rec := apiOfType(apiType)

		got, err := testService(rec).ResolveProxyType("a1")
		if err != nil || got != want {
			t.Fatalf("%s: %v %v", apiType, got, err)
		}

		if c := rec.Calls(); len(c) != 1 || c[0].String() != "GET /management/v2/organizations/DEFAULT/environments/DEFAULT/apis/a1" {
			t.Fatalf("calls %v", c)
		}
	}

	// A PROXY (or any other) API never falls back to an AI route (mutant).
	for _, apiType := range []string{"PROXY", "MESSAGE", "NATIVE", ""} {
		_, err := testService(apiOfType(apiType)).ResolveProxyType("a1")
		if ce, ok := clierr.As(err); !ok || ce.Code != clierr.CodeUnsupported {
			t.Fatalf("%q: want exit 8, got %v", apiType, err)
		}
	}
}

func TestProxyTypeNames(t *testing.T) {
	cases := []struct {
		t          ProxyType
		coll, kind string
		keyless    string
	}{
		{LLMProxy, "llm-proxies", "LLM", "KEY_LESS"},
		{MCPProxy, "mcp-proxies", "MCP", "KEYLESS"},
		{A2AProxy, "a2a-proxies", "A2A", "KEY_LESS"},
	}

	for _, c := range cases {
		k, ok := c.t.Security("keyless")
		if c.t.Collection() != c.coll || c.t.Kind() != c.kind || !ok || k != c.keyless || !IsKeyless(k) {
			t.Fatalf("%s: %s %s %s", c.t.APIType(), c.t.Collection(), c.t.Kind(), k)
		}

		for cli, want := range map[string]string{"api-key": "API_KEY", "jwt": "JWT", "oauth2": "OAUTH2", "mtls": "MTLS"} {
			if got, ok := c.t.Security(cli); !ok || got != want {
				t.Fatalf("%s %s → %s", c.t.APIType(), cli, got)
			}
		}
	}

	if _, ok := MCPProxy.Security("basic"); ok {
		t.Fatal("an unknown security name was accepted")
	}

	if (ProxyType{}).Collection() != "" || !(ProxyType{}).IsZero() {
		t.Fatal("the zero type has a collection")
	}
}

func TestProxyPlanRefusesUnknownActionsAndTypes(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{})
	s := testService(rec)

	if _, err := s.ProxyPlanAction(MCPProxy, "a1", "p1", "_delete", nil); err == nil {
		t.Fatal("unknown action accepted")
	}

	if _, err := s.ListProxyPlans(ProxyType{}, "a1"); err == nil {
		t.Fatal("zero type accepted")
	}

	if _, err := s.CreateProxyPlan(MCPProxy, "../x", nil); err == nil {
		t.Fatal("dot-segment id accepted")
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls made: %v", rec.Calls())
	}
}

// V11-02 / WP11-SEC-09: keyless is recognised in any case and with any
// separator, so a spelling the server might accept never skips the D tier.
func TestIsKeylessInAnySpelling(t *testing.T) {
	for _, s := range []string{"KEY_LESS", "KEYLESS", "keyless", "Keyless", "key_less", "Key-Less", " keyless "} {
		if !IsKeyless(s) {
			t.Errorf("%q is keyless", s)
		}
	}

	for _, s := range []string{"API_KEY", "JWT", "", "KEYLESSX"} {
		if IsKeyless(s) {
			t.Errorf("%q is not keyless", s)
		}
	}
}

// V11-02: a plan body may only carry a security type name of the proxy
// type's DTO; anything else is a usage error before any call.
func TestCheckSecurityType(t *testing.T) {
	for _, c := range []struct {
		t    ProxyType
		name string
		ok   bool
	}{
		{MCPProxy, "KEYLESS", true}, {MCPProxy, "API_KEY", true}, {MCPProxy, "OAUTH2_AM", true},
		{MCPProxy, "keyless", false}, {MCPProxy, "Keyless", false}, {MCPProxy, "KEY_LESS", false}, {MCPProxy, "BASIC", false},
		{LLMProxy, "KEY_LESS", true}, {LLMProxy, "MTLS", true},
		{LLMProxy, "KEYLESS", false}, {LLMProxy, "key_less", false}, {LLMProxy, "OAUTH2_AM", false},
		{A2AProxy, "KEY_LESS", true}, {A2AProxy, "", false},
	} {
		err := c.t.CheckSecurityType(c.name)
		if (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.t.APIType(), c.name, err)
		}

		if err != nil {
			if ce, ok := clierr.As(err); !ok || ce.Code != clierr.CodeUsage {
				t.Errorf("%s %q: want a usage error, got %v", c.t.APIType(), c.name, err)
			}
		}
	}
}

// WP11-SEC-04: an HMAC shared secret in a JWT plan's resolverParameter is
// masked in every plan response; a JWKS URL, a PEM public key and an EL
// reference are kept.
func TestPlanSharedKeyIsMasked(t *testing.T) {
	const secret = "hmac-shared-secret-0123456789abcd"

	body := `[
	 {"id":"p1","security":{"type":"JWT","configuration":{"signature":"HMAC_HS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"` + secret + `"}}},
	 {"id":"p2","security":{"type":"JWT","configuration":{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL","resolverParameter":"https://idp.example.com/jwks"}}},
	 {"id":"p3","security":{"type":"JWT","configuration":{"signature":"RSA_RS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----"}}},
	 {"id":"p4","security":{"type":"JWT","configuration":{"signature":"HMAC_HS512","publicKeyResolver":"GIVEN_KEY","resolverParameter":"{#dictionaries['jwt']['key']}"}}},
	 {"id":"p5","security":{"type":"JWT","configuration":{"publicKeyResolver":"GIVEN_KEY","resolverParameter":"` + secret + `-2"}}}
	]`

	rec := client.NewRecordingClient(&client.FakeClient{
		GetFunc: func(string) ([]byte, error) { return []byte(body), nil },
		PostFunc: func(string, any) ([]byte, error) {
			return []byte(`{"id":"p1","security":{"configuration":{"signature":"HMAC_HS256","resolverParameter":"` + secret + `"}}}`), nil
		},
		PutFunc: func(string, any) ([]byte, error) {
			return []byte(`{"id":"p1","security":{"configuration":{"signature":"hmac_hs384","resolverParameter":"` + secret + `"}}}`), nil
		},
	})
	s := testService(rec)

	list, err := s.ListProxyPlans(MCPProxy, "a1")
	if err != nil {
		t.Fatal(err)
	}

	created, err := s.CreateProxyPlan(MCPProxy, "a1", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}

	updated, err := s.UpdateProxyPlan(MCPProxy, "a1", "p1", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}

	for name, out := range map[string][]byte{"list": list, "create": created, "update": updated} {
		if strings.Contains(string(out), secret) {
			t.Fatalf("%s: the HMAC key survived: %s", name, out)
		}
	}

	for _, keep := range []string{"https://idp.example.com/jwks", "BEGIN PUBLIC KEY", "{#dictionaries['jwt']['key']}"} {
		if !strings.Contains(string(list), keep) {
			t.Fatalf("%q was masked: %s", keep, list)
		}
	}
}

// WP11-SEC-04: the shared key of a -f body is registered with the scrubber.
func TestRegisterPlanSharedKeys(t *testing.T) {
	redact.ResetKnown()
	t.Cleanup(redact.ResetKnown)

	const secret = "hmac-shared-secret-from-file-42"

	RegisterPlanSharedKeys(map[string]any{"security": map[string]any{"type": "JWT", "configuration": map[string]any{
		"signature": "HMAC_HS256", "publicKeyResolver": "GIVEN_KEY", "resolverParameter": secret,
	}}})

	if got := redact.ScrubKnownString("error: " + secret); strings.Contains(got, secret) {
		t.Fatal("the shared key was not registered")
	}
}
