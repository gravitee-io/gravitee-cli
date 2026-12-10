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

package oidctest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

func TestDecodeJWT(t *testing.T) {
	// A valid JWT with known payload (header.payload.signature)
	// eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1c2VyMSIsImV4cCI6OTk5OTk5OTk5OX0.sig
	//nolint:gosec
	token := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1c2VyMSIsImV4cCI6OTk5OTk5OTk5OX0.test_signature"
	header, payload, err := decodeJWT(token)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if header["alg"] != "RS256" {
		t.Errorf("expected alg RS256, got %v", header["alg"])
	}
	if payload["sub"] != "user1" {
		t.Errorf("expected sub user1, got %v", payload["sub"])
	}
}

func TestTruncateToken(t *testing.T) {
	cases := []struct {
		token    string
		maxLen   int
		expected string
	}{
		{"abcdefghijklmnopqrstuvwxyz1234567890", 10, "abcdefghij...(truncated)"},
		{"short", 10, "short"},
		{"exactlyten", 10, "exactlyten"},
	}
	for _, tc := range cases {
		got := truncateToken(tc.token, tc.maxLen)
		if got != tc.expected {
			t.Errorf("truncateToken(%q, %d) = %q, want %q", tc.token, tc.maxLen, got, tc.expected)
		}
	}
}

func TestDiscoverDomainFlag(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/flag-domain/oidc/.well-known/openid-configuration" {
			t.Errorf("unexpected gateway path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"issuer":"https://issuer.example.com"}`))
	}))
	defer gw.Close()

	var gotPath string
	fake := &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			gotPath = path
			return json.Marshal(map[string]any{"id": "dom-flag", "path": "/flag-domain"})
		},
	}
	tc := testutil.NewAMTestFactory(fake, "")

	err := testutil.Execute(NewTestCmd(tc.Factory), "discover", "--domain", "dom-flag", "--gateway", gw.URL)

	testutil.AssertNoError(t, err)
	if !strings.HasSuffix(gotPath, "/domains/dom-flag") {
		t.Errorf("expected the flag domain to be fetched, got %s", gotPath)
	}
	testutil.AssertOutputContains(t, tc.Out, "https://issuer.example.com")
}
