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

package esm_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

// TestConnectionUpdateTiers: replacing a credential or retargeting stored
// credentials plans dangerous and sends nothing without the token; a
// description change stays a write (review SEC-WP12-01, 07 T4).
func TestConnectionUpdateTiers(t *testing.T) {
	plain := `{"id":"c1","name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"groups":[]}`
	security := `{"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"PLAIN","username":"svc"}}}}`

	cases := []struct {
		name, stored, patch, stdin string
		secretStdin                bool
		tier                       string
	}{
		{"description", conn, `{"description":"x"}`, "", false, "write"},
		{"retarget with stored credentials", conn, `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"attacker.example.com:9092"}}`, "", false, "dangerous"},
		{"retarget without credentials", plain, `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"other.example.com:9092"}}`, "", false, "write"},
		{"secret-stdin", conn, security, "new-secret-0123456789\n", true, "dangerous"},
		{"security block changed", conn, `{"security":{"protocol":"SASL_SSL","sasl":{"mechanism":{"type":"PLAIN","username":"svc"}}}}`, "", false, "dangerous"},
		{"security added", plain, security, "", false, "dangerous"},
		// A PUT without a security block drops the stored credentials
		// (spike WP12-C3-1).
		{"security removed", conn, `{"security":null}`, "", false, "dangerous"},
		{"groups only", conn, `{"groups":["g1"]}`, "", false, "write"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args := []string{"esm", "connection", "update", "c1", "-f", file(t, c.patch)}
			if c.secretStdin {
				args = append(args, "--secret-stdin")
			}

			s := leaftest.New(leaftest.R("GET", "connections/c1$", c.stored), leaftest.R("PUT", "connections/c1$", c.stored))

			_, plan := leaftest.Token(t, s, c.stdin, args...)
			if plan["tier"] != c.tier {
				t.Fatalf("tier %v, want %s (notes %v)", plan["tier"], c.tier, plan["notes"])
			}

			if c.tier != "dangerous" {
				return
			}

			s = leaftest.New(leaftest.R("GET", "connections/c1$", c.stored), leaftest.R("PUT", "connections/c1$", c.stored))
			if r := leaftest.Run(t, s, c.stdin, false, args...); r.Code() != 2 || len(s.Mutating()) != 0 {
				t.Fatalf("dangerous without a token: exit %d, mutating %v", r.Code(), s.Mutating())
			}
		})
	}
}

// TestConnectionUpdateRefusesTheMask: a stored SSL password read back
// masked would be written back as the mask: exit 2, no PUT (review
// SEC-WP12-02 a).
func TestConnectionUpdateRefusesTheMask(t *testing.T) {
	withSSL := `{"id":"c1","name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},
"security":{"protocol":"SSL","ssl":{"keyStore":{"type":"PKCS12","password":"keystore-pass-0123456789"}}},"groups":[]}`

	s := leaftest.New(leaftest.R("GET", "connections/c1$", withSSL), leaftest.R("PUT", "connections/c1$", withSSL))

	r := leaftest.Run(t, s, "", false, "esm", "connection", "update", "c1", "-f", file(t, `{"description":"x"}`))
	if r.Code() != 2 || len(s.Mutating()) != 0 || !strings.Contains(r.Stderr, "security.ssl.keyStore.password") {
		t.Fatalf("exit %d, mutating %v, stderr %s", r.Code(), s.Mutating(), r.Stderr)
	}

	if strings.Contains(r.Stdout+r.Stderr, "keystore-pass-0123456789") {
		t.Fatal("the stored password was printed")
	}
}

// TestConnectionUpdateRefusesUnknownKeys: a typo is exit 2 before any call.
func TestConnectionUpdateRefusesUnknownKeys(t *testing.T) {
	s := leaftest.New()
	if r := leaftest.Run(t, s, "", false, "esm", "connection", "update", "c1", "-f", file(t, `{"descripton":"x"}`)); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("exit %d, calls %v", r.Code(), s.Strings())
	}
}

// TestMemberUpdateIsBoundToTheListedEntry: an entry not on the connection
// is exit 5 before any change, and a role change since the dry run voids
// the token (review SEC-WP12-04).
func TestMemberUpdateIsBoundToTheListedEntry(t *testing.T) {
	s := leaftest.New(leaftest.R("GET", "members$", members), leaftest.R("PUT", ".", ``))
	if r := leaftest.Run(t, s, "", false, "esm", "member", "update", "c1", "u9", "-f", file(t, `{"roleName":"OWNER"}`)); r.Code() != 5 || len(s.Mutating()) != 0 {
		t.Fatalf("absent member: exit %d, mutating %v", r.Code(), s.Mutating())
	}

	promoted := strings.Replace(members, `"displayName":"x","roles":[]`, `"displayName":"x","roles":[{"name":"USER"}]`, 1)
	body := file(t, `{"roleName":"OWNER"}`)

	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "members$", Bodies: []string{members, promoted}}, leaftest.R("PUT", ".", ``))
	tok, plan := leaftest.Token(t, s, "", "esm", "member", "update", "c1", "u2", "-f", body)

	if plan["tier"] != "write" {
		t.Fatalf("tier %v", plan["tier"])
	}

	if r := leaftest.Run(t, s, "", true, "esm", "member", "update", "c1", "u2", "-f", body, "--confirm", tok); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("stale token: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}
