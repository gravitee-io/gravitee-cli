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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AF.3 apim pre-write checks against the live lists, zero writes each:
// promote --to-env that the install does not list exits 5 before the
// export (the environment list is read and parsed live); a V4 API body
// whose shared-policy-group step names no group's crossId exits 5 before
// the create (the group list is read live).
func TestAF3_PromoteEnvAndSharedPolicyGroupChecks(t *testing.T) {
	requireLive(t)

	before := len(mutating(t))
	p := runPrefix()

	r := runCLI(t, "AF.3", CLIOpts{}, "gctl", "apim", "api", "promote", "00000000-0000-4000-8000-000000000000",
		"--to-env", p+"no-such-env", "-o", "json")
	if r.Code != 5 || !strings.Contains(r.Stderr, "is not an environment of") || !strings.Contains(r.Stderr, "--to-context") {
		t.Fatalf("promote to an unknown environment: exit %d, %.300s", r.Code, r.Stderr)
	}

	body := `{"name":"` + p + `af3","apiVersion":"1.0","definitionVersion":"V4","type":"PROXY",` +
		`"listeners":[{"type":"HTTP","paths":[{"path":"/` + p + `af3/"}],"entrypoints":[{"type":"http-proxy"}]}],` +
		`"endpointGroups":[{"name":"default","type":"http-proxy","endpoints":[{"name":"default","type":"http-proxy",` +
		`"configuration":{"target":"https://example.com"}}]}],` +
		`"flows":[{"name":"baseline","request":[{"name":"group","policy":"shared-policy-group-policy","enabled":true,` +
		`"configuration":{"sharedPolicyGroupId":"` + p + `no-such-group"}}]}]}`

	file := filepath.Join(t.TempDir(), "api.json")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	r = runCLI(t, "AF.3", CLIOpts{}, "gctl", "apim", "api", "create", "-f", file, "-o", "json")
	if r.Code != 5 || !strings.Contains(r.Stderr, "crossId") {
		t.Fatalf("create with an unknown shared policy group: exit %d, %.300s", r.Code, r.Stderr)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("the refused commands sent %d write(s)", n)
	}
}
