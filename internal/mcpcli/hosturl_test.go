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

package mcpcli

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// FB-37: a host with '_' is refused client-side with exit 2 and a hint.
func TestCheckURLHost(t *testing.T) {
	for raw, bad := range map[string]bool{
		"http://mcp_tenant_a:8080/mcp":     true,
		"https://am_gateway:8092/x/jwks":   true,
		"http://mcp-tenant-a:8080/mcp":     false,
		"https://mcp.example.com/a_b/path": false,
		"http://10.0.0.1:8080":             false,
		"not a url":                        false,
	} {
		err := CheckURLHost("--url", raw)
		if (err != nil) != bad {
			t.Errorf("%s: err = %v, want bad=%v", raw, err, bad)
		}

		if err != nil {
			ce := clierr.Classify(err)
			if ce.Code != clierr.CodeUsage || !strings.Contains(ce.Hint, "alias") || !strings.Contains(err.Error(), "contains '_'") {
				t.Errorf("%s: %v (%s)", raw, err, ce.Hint)
			}
		}
	}
}

func TestCheckURLHostsWalksAConfig(t *testing.T) {
	conf := map[string]any{
		"signature": "RSA_RS256",
		"resolverParameter": []any{
			map[string]any{"url": "http://ok-host/jwks"},
			"https://am_gateway:8092/domain/oidc/.well-known/jwks.json",
		},
	}

	err := CheckURLHosts("--config-file jwt", conf)
	if err == nil || !strings.Contains(err.Error(), "--config-file jwt.resolverParameter[]") {
		t.Fatalf("err = %v", err)
	}

	if err := CheckURLHosts("x", map[string]any{"publicKeyResolver": "JWKS_URL", "u": "https://ok.example.com"}); err != nil {
		t.Fatal(err)
	}
}
