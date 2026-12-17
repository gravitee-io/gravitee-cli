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

package proxyplan_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// FB-37: a JWT plan whose JWKS URL host has '_' (a Compose service name)
// is refused before anything is written (AIM rejects it).
func TestPlanCreateRefusesUnderscoreJWKSHost(t *testing.T) {
	srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`).JSON("GET", plansP, `[]`)

	file := filepath.Join(t.TempDir(), "jwt.json")
	_ = os.WriteFile(file, []byte(`{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL",`+
		`"resolverParameter":"http://am_gateway:8092/dom/oidc/.well-known/jwks.json"}`), 0o600)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", file, "--dry-run", "-o", "json")
	if r.Code != 2 || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, "am_gateway") {
		t.Fatalf("code %d mutating %v\n%s", r.Code, srv.Mutating(), r.Stderr)
	}
}
