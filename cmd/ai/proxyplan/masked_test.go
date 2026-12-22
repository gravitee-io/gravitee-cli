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

// A plan create whose -f body or --config-file still holds the redaction
// mask (a redacted get pasted back) is refused before any call that writes:
// the server would store "********" as the key, and the management v2 key
// repair would write it back when the AIM route drops it.
func TestPlanCreateRefusesMaskedValues(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "jwt.json")
	_ = os.WriteFile(conf, []byte(`{"signature":"HMAC_HS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"********"}`), 0o600)

	body := filepath.Join(dir, "plan.json")
	_ = os.WriteFile(body, []byte(`{"name":"jwt","security":{"type":"JWT","configuration":`+
		`{"signature":"HMAC_HS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"********"}}}`), 0o600)

	for name, args := range map[string][]string{
		"config-file": {"--name", "jwt", "--security", "jwt", "--config-file", conf},
		"body":        {"-f", body},
	} {
		srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`).JSON("GET", plansP, `[]`)

		r := aioptest.Run(t, srv, append([]string{"plan", "create", "--api", api, "-o", "json"}, args...)...)
		if r.Code != 2 || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, "resolverParameter") {
			t.Fatalf("%s: code %d mutating %v\n%s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}
}

// A masked flag value (--selection-rule) is refused the same way: the AIM
// create would store it, and the management v2 repair would write it again.
func TestPlanCreateRefusesAMaskedSelectionRule(t *testing.T) {
	srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`).JSON("GET", plansP, `[]`)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "-o", "json", "--name", "k", "--security", "api-key",
		"--selection-rule", "{#request.headers['x'][0] == '********'}")
	if r.Code != 2 || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, "selectionRule") {
		t.Fatalf("code %d mutating %v\n%s", r.Code, srv.Mutating(), r.Stderr)
	}
}
