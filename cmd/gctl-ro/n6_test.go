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

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// N-6 (amendments, wp10-ro round 2): the four text-checking POST reads run in
// the built gctl-ro binary, each with exactly one POST that the read-only
// allow-list admits and no other write; authz check (POST evaluate) is not in
// gctl-ro and sends nothing.

const (
	n6Authz = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz"
	n6Aim   = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
)

func n6File(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestN6AllowListedPostReadsRunInGctlRO(t *testing.T) {
	fake := gammafake.New(t)
	env := []string{"GCTL_APIM_URL=" + fake.URL, "GCTL_APIM_TOKEN=" + fake.Token}

	policy := n6File(t, "p.gapl", `forbid(principal == User::"dr-e2e-u", action, resource == MCPTool::"dr-e2e.t");`)
	schema := n6File(t, "s.txt", "entity Thing;")
	card := n6File(t, "card.json", `{"name":"c","url":"https://agents.example.com/a","version":"1.0.0"}`)

	cases := []struct {
		args  []string
		route string
		key   string
	}{
		{[]string{"ai", "authz", "policy", "validate", "--text-file", policy}, n6Authz + "/policies/validate", "valid"},
		{[]string{"ai", "authz", "schema", "validate", "-f", schema}, n6Authz + "/schema/validate", "valid"},
		{[]string{"ai", "authz", "schema", "impact", "--name", "n", "--schema-file", schema, "--target", "fake-pdp"}, n6Authz + "/schemas/impact", "brokenTotal"},
		{[]string{"ai", "agent", "card", "parse", "-f", card}, n6Aim + "/catalog/agents/_parseCard", "entrypoints"},
	}

	for _, c := range cases {
		before := len(fake.Requests())

		res := runRO(t, env, append(c.args, "-o", "json")...)
		if res.code != 0 {
			t.Errorf("gctl-ro %s: exit %d: %s", strings.Join(c.args[:4], " "), res.code, res.stderr)

			continue
		}

		var doc map[string]any
		if err := json.Unmarshal([]byte(res.stdout), &doc); err != nil || doc[c.key] == nil {
			t.Errorf("gctl-ro %s: output lacks %q: %v", strings.Join(c.args[:4], " "), c.key, err)
		}

		var posts []string

		for _, r := range fake.Requests()[before:] {
			switch r.Method {
			case http.MethodGet:
			case http.MethodPost:
				posts = append(posts, r.Path)
			default:
				t.Errorf("gctl-ro %s: forwarded %s %s", strings.Join(c.args[:4], " "), r.Method, r.Path)
			}
		}

		if len(posts) != 1 || posts[0] != c.route {
			t.Errorf("gctl-ro %s: POSTs %v, want exactly %s", strings.Join(c.args[:4], " "), posts, c.route)
		}
	}

	// authz check stays out of gctl-ro (N-6): unknown command, nothing sent.
	before := len(fake.Requests())

	res := runRO(t, env, "ai", "authz", "check", "--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`)
	if res.code != 2 || len(fake.Requests()) != before {
		t.Errorf("gctl-ro ai authz check: exit %d, %d request(s); want exit 2 and none", res.code, len(fake.Requests())-before)
	}
}

// The capability listing agrees: gctl commands --json says the four are
// available in gctl-ro and authz check is not.
func TestN6CommandsListingAgrees(t *testing.T) {
	listed := map[string]bool{}
	for _, l := range roLeaves(t, false) {
		listed[l.Path] = true
	}

	for path, want := range map[string]bool{
		"ai authz policy validate": true, "ai authz schema validate": true, "ai authz schema impact": true,
		"ai agent card parse": true, "ai authz check": false,
	} {
		if listed[path] != want {
			t.Errorf("gctl-ro commands --json lists %s = %v, want %v", path, listed[path], want)
		}
	}
}
