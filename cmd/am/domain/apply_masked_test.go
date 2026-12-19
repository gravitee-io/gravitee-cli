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

package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/printer"
)

// maskedIdPService serves one domain "Test" with one http identity provider
// whose configuration is current, and counts the updates sent.
func maskedIdPService(current string, updates *[]string) *am.MockService {
	return &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`{"id":"dom-t","name":"Test"}`)}, TotalCount: 1}, nil
		},
		GetDomainFunc: func(string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"dom-t","name":"Test"}`), nil
		},
		ListIdentityProvidersFunc: func(string, bool) ([]json.RawMessage, error) {
			return []json.RawMessage{json.RawMessage(`{"id":"idp-t","name":"Corp"}`)}, nil
		},
		GetIdentityProviderFunc: func(string, string) (json.RawMessage, error) {
			body, _ := json.Marshal(map[string]any{"id": "idp-t", "name": "Corp", "type": "http-am-idp",
				"configuration": current, "domainWhitelist": []any{"old.example"}})
			return body, nil
		},
		UpdateIdentityProviderFunc: func(_, _ string, body json.RawMessage) (json.RawMessage, error) {
			*updates = append(*updates, string(body))
			return json.RawMessage(`{}`), nil
		},
	}
}

// A domain export printed to stdout is redacted by gctl. Applied as an
// update of a resource that differs in another field, the values gctl masked
// (which AM returns in clear) must not be sent back as ********.
func TestApplyRefusesGctlMaskedValueOnUpdate(t *testing.T) {
	config := `{"httpHeaders":[{"name":"Authorization","value":"Bearer REAL-TOKEN-0123456789abcdef"}],"password":"REALPW-0123456789"}`

	doc := domainDocument{
		Kind: documentKind, Version: documentVersion,
		Domain: map[string]any{"name": "Test"},
		IdentityProviders: []map[string]any{{"id": "idp-s", "name": "Corp", "type": "http-am-idp",
			"configuration": config, "domainWhitelist": []any{"new.example"}}},
	}
	raw, _ := json.Marshal(doc)
	printed := printer.RedactROText(raw)

	if bytes.Contains(printed, []byte("REAL")) || !bytes.Contains(printed, []byte(maskedValue)) {
		t.Fatalf("the stdout redaction did not mask the secrets: %s", printed)
	}

	var redacted domainDocument
	if err := json.Unmarshal(printed, &redacted); err != nil {
		t.Fatal(err)
	}

	var updates []string

	f, _ := newTestFactory(nil, false)
	f.SetAMService(maskedIdPService(config, &updates))

	err := (&applyOptions{factory: f}).applyDocument(&redacted)

	ce, ok := clierr.As(err)
	if !ok || ce.ExitCode() != 2 {
		t.Fatalf("err = %v, want exit 2", err)
	}

	for _, want := range []string{"identity provider Corp", "configuration.password", "nothing was sent"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want %q", err, want)
		}
	}

	if !strings.Contains(err.Error(), "httpHeaders[0].value") {
		t.Errorf("err = %q, want the header path", err)
	}

	if len(updates) != 0 {
		t.Fatalf("%d update(s) sent with a masked value: %v", len(updates), updates)
	}
}

// A secret AM masked itself comes back as the same mask: AM keeps the
// stored value, so the update is sent.
func TestApplySendsAMMaskedValueOnUpdate(t *testing.T) {
	current := `{"clientId":"corp","clientSecret":"********"}`

	var updates []string

	svc := maskedIdPService(current, &updates)
	doc := &domainDocument{
		Domain: map[string]any{"name": "Test"},
		IdentityProviders: []map[string]any{{"id": "idp-s", "name": "Corp", "type": "http-am-idp",
			"configuration": current, "domainWhitelist": []any{"new.example"}}},
	}

	a := &applier{svc: svc, idMap: map[string]string{}}
	if err := a.apply(doc, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 || !strings.Contains(updates[0], `new.example`) {
		t.Fatalf("updates = %v, want one update", updates)
	}

	if a.updated != 1 {
		t.Errorf("updated = %d, want 1", a.updated)
	}
}

// The domain's own settings follow the same rule, on update and on create.
func TestApplyRefusesMaskedDomainSettings(t *testing.T) {
	patched := 0

	svc := &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`{"id":"dom-t","name":"Test"}`)}, TotalCount: 1}, nil
		},
		GetDomainFunc: func(string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"dom-t","name":"Test","description":"old","scim":{"token":"real-value"}}`), nil
		},
		PatchDomainFunc: func(string, json.RawMessage) (json.RawMessage, error) {
			patched++
			return json.RawMessage(`{}`), nil
		},
	}

	doc := &domainDocument{Domain: map[string]any{"name": "Test", "description": "new", "scim": map[string]any{"token": maskedValue}}}

	err := (&applier{svc: svc, idMap: map[string]string{}}).apply(doc, "")
	if err == nil || !strings.Contains(err.Error(), "domain Test") || !strings.Contains(err.Error(), "scim.token") {
		t.Fatalf("err = %v, want a refusal naming scim.token", err)
	}

	err = (&applier{svc: svc, idMap: map[string]string{}, dryRun: true}).apply(doc, "Copy")
	if err == nil || !strings.Contains(err.Error(), "cannot create it") || !strings.Contains(err.Error(), "scim.token") {
		t.Fatalf("err = %v, want a create refusal naming scim.token", err)
	}

	if patched != 0 {
		t.Fatalf("%d patch(es) sent", patched)
	}
}

func TestUnrestorableMasked(t *testing.T) {
	tests := []struct {
		name             string
		desired, current any
		want             string
	}{
		{"same AM mask", map[string]any{"s": maskedValue}, map[string]any{"s": maskedValue}, ""},
		{"clear on the server", map[string]any{"s": maskedValue}, map[string]any{"s": "real"}, "s"},
		{"absent on the server", map[string]any{"s": maskedValue}, nil, "s"},
		{"partial mask", map[string]any{"h": []any{"Bearer " + maskedValue}}, map[string]any{"h": []any{"Bearer x"}}, "h[0]"},
		{"longer list", []any{"a", maskedValue}, []any{"a"}, "[1]"},
		{"nested JSON", map[string]any{"c": `{"k":"********"}`}, map[string]any{"c": `{"k":"v"}`}, "c.k"},
		{"nested JSON, server not JSON", map[string]any{"c": `{"k":"********"}`}, map[string]any{"c": 1}, "c.k"},
		{"no mask", map[string]any{"s": "x", "n": 1.0}, map[string]any{"s": "y"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string

			unrestorableMasked(tt.desired, tt.current, "", &got)

			if strings.Join(got, ",") != tt.want {
				t.Errorf("paths = %v, want %q", got, tt.want)
			}
		})
	}
}

func TestRefuseMaskedListsAtMostFivePaths(t *testing.T) {
	body := map[string]any{}
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		body[k] = maskedValue
	}

	err := refuseMasked("role r", body, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "7 field(s)") || strings.Contains(err.Error(), "f, g") ||
		!strings.Contains(err.Error(), "a, b, c, d, e") {
		t.Fatalf("err = %v", err)
	}

	if refuseMasked("role r", map[string]any{"a": "x"}, nil) != nil {
		t.Fatal("a body without a mask is refused")
	}
}

func TestMaskedPathFindsPartialMask(t *testing.T) {
	if got := maskedPath(map[string]any{"h": "Bearer " + maskedValue}, ""); got != "h" {
		t.Errorf("maskedPath = %q, want h", got)
	}
}
