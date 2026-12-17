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
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// w1AMConfigFields are the AmConnectionRequest fields other than the token.
var w1AMConfigFields = []string{"baseUrl", "amOrganizationId", "environmentId", "defaultDomainId", "defaultDomainHrid", "gatewayUrl"}

// W1b.8b (round 2, session 4): `platform am set` never writes the shared AM
// connection (07 P1b-8), so its live evidence is read-only. The stored
// connection, written back as the file, is status unchanged with no PUT
// (twice: a re-run is the same); its dry run plans no item; a file without
// amOrganizationId exits 2; a file that leaves out a stored field plans the
// PUT and names the field the server would clear, and without --confirm
// exits 2. No PUT reaches am-config and its fingerprint does not move.
func TestW1b8b_AMSetUnchangedAndClearedFieldsWithoutWriting(t *testing.T) {
	requireLive(t)

	cfgPath := gammaBase + "/modules/platform/am/am-config"
	before := w1Fingerprint(t, cfgPath)

	var raw map[string]any

	w1RawJSON(t, cfgPath, &raw)

	stored := map[string]string{}
	for _, k := range w1AMConfigFields {
		if s, _ := raw[k].(string); s != "" {
			stored[k] = s
		}
	}

	if stored["baseUrl"] == "" || stored["amOrganizationId"] == "" {
		t.Skip("pending S#: the stack has no stored AM connection")
	}

	same, _ := json.Marshal(stored)
	file := w1File(t, same)

	for range 2 {
		if o, _ := w1CLIJSON(t, "W1b.8b", "gctl", []int{0}, "ai", "platform", "am", "set", "-f", file); o["status"] != "unchanged" ||
			o["hasAccessToken"] != raw["hasAccessToken"] {
			t.Fatalf("the stored connection as the file: status %v", o["status"])
		}
	}

	plan, _ := w1CLIJSON(t, "W1b.8b", "gctl", []int{0}, "ai", "platform", "am", "set", "-f", file, "--dry-run")
	if items, _ := plan["items"].([]any); len(items) != 0 {
		t.Fatal("the unchanged dry run plans items")
	}

	noOrg := map[string]string{"baseUrl": stored["baseUrl"]}
	b, _ := json.Marshal(noOrg)

	if r := runCLI(t, "W1b.8b", CLIOpts{}, "gctl", "ai", "platform", "am", "set", "-f", w1File(t, b), "--dry-run", "-o", "json"); r.Code != 2 {
		t.Fatalf("a file without amOrganizationId: exit %d, want 2", r.Code)
	}

	// Leave out the last stored optional field: the plan names it as cleared.
	var left string

	partial := map[string]string{}
	for _, k := range w1AMConfigFields {
		if v, ok := stored[k]; ok {
			partial[k] = v

			if k != "baseUrl" && k != "amOrganizationId" {
				left = k
			}
		}
	}

	if left == "" {
		t.Skip("pending S#: the stored connection has no optional field to leave out")
	}

	delete(partial, left)
	b, _ = json.Marshal(partial)
	pfile := w1File(t, b)

	plan, r := w1CLIJSON(t, "W1b.8b", "gctl", []int{0}, "ai", "platform", "am", "set", "-f", pfile, "--dry-run")
	if items, _ := plan["items"].([]any); len(items) != 2 || !strings.Contains(r.Stdout, "leaves out "+left) {
		t.Fatalf("the partial dry run does not plan the PUT naming %s as cleared", left)
	}

	if r := runCLI(t, "W1b.8b", CLIOpts{}, "gctl", "ai", "platform", "am", "set", "-f", pfile, "-o", "json"); r.Code != 2 {
		t.Fatalf("an unconfirmed change: exit %d, want 2", r.Code)
	}

	if n := w1Count(t, http.MethodPut, "/am/am-config"); n != 0 {
		t.Fatalf("the CLI sent %d am-config PUT(s)", n)
	}

	if w1Fingerprint(t, cfgPath) != before {
		t.Fatal("the AM connection changed")
	}

	w1NoBlocked(t)
	t.Logf("W1b.8b: unchanged x2 (0 PUT), dry run 0 items, no org -> 2, %s left out -> named, unconfirmed -> 2", left)
}

// W1b.1h / PG-WP1-8: AIM 6.0.0 ignores the AM environment segment of the
// domain-scoped identity routes. Control: the raw GETs of trust-domains,
// identity-providers and cimd-status with the stored AM environment and with
// an environment id AM does not hold both answer 200 with equal bodies; the
// CLI therefore lists the same ids for either. An AM domain id AIM does not
// hold answers 404 "Domain not found." and idp list, trust-domain list and a
// trust-domain create dry run exit 5 (no POST).
func TestW1b1h_AMEnvSegmentIgnoredAndUnknownDomain(t *testing.T) {
	requireLive(t)

	amEnv, dom := w1AMScope(t)
	envs := gammaBase + "/modules/aim/identity/environments/"

	for _, leaf := range []string{"trust-domains", "identity-providers", "cimd-status"} {
		s1, b1 := rawGet(t, envs+url.PathEscape(amEnv)+"/domains/"+url.PathEscape(dom)+"/"+leaf)
		s2, b2 := rawGet(t, envs+w1ZeroID+"/domains/"+url.PathEscape(dom)+"/"+leaf)

		if s1 != http.StatusOK || s2 != http.StatusOK || w1CanonBytes(b1) != w1CanonBytes(b2) {
			t.Fatalf("%s: stored env %d, unknown env %d, bodies equal %v", leaf, s1, s2, w1CanonBytes(b1) == w1CanonBytes(b2))
		}
	}

	for _, leaf := range [][]string{{"idp", "list"}, {"trust-domain", "list"}} {
		real := w1CLIIDs(t, "W1b.1h", append([]string{"ai", "identity"}, append(leaf, "--am-env", amEnv, "--domain", dom)...)...)
		zero := w1CLIIDs(t, "W1b.1h", append([]string{"ai", "identity"}, append(leaf, "--am-env", w1ZeroID, "--domain", dom)...)...)

		if real != zero {
			t.Fatalf("%v: ids differ between the stored and an unknown AM environment", leaf)
		}
	}

	if s, body := rawGet(t, envs+url.PathEscape(amEnv)+"/domains/"+w1ZeroID+"/trust-domains"); s != http.StatusNotFound ||
		!strings.Contains(string(body), "Domain not found") {
		t.Fatalf("control: unknown domain answers %d", s)
	}

	posts := w1Count(t, http.MethodPost, "/trust-domains")
	td, _ := json.Marshal(map[string]string{"name": runPrefix() + "td", "jwksUrl": "https://example.com/" + runPrefix() + "keys"})
	scope := []string{"--am-env", amEnv, "--domain", w1ZeroID, "-o", "json"}

	for _, args := range [][]string{
		{"ai", "identity", "idp", "list"},
		{"ai", "identity", "trust-domain", "list"},
		{"ai", "identity", "trust-domain", "create", "-f", w1File(t, td), "--dry-run"},
	} {
		if args[3] == "list" {
			if r := runCLI(t, "W1b.1h", CLIOpts{}, "gctl-ro", append(args, scope...)...); r.Code != 5 {
				t.Fatalf("%v (gctl-ro): exit %d, want 5", args, r.Code)
			}
		}

		if r := runCLI(t, "W1b.1h", CLIOpts{}, "gctl", append(args, scope...)...); r.Code != 5 || strings.TrimSpace(r.Stdout) != "" {
			t.Fatalf("%v: exit %d, want 5 with empty stdout", args, r.Code)
		}
	}

	if n := w1Count(t, http.MethodPost, "/trust-domains"); n != posts {
		t.Fatalf("the CLI sent %d trust-domain POST(s)", n-posts)
	}

	w1NoBlocked(t)
}

// W1b.6e: provider update refuses a change the PUT would drop. On the run's
// own provider: {description} exits 2 with no PUT (dry run too); the get
// output with a new name updates with one PUT and the raw read-back holds the
// name and the same issuer URL; its re-run is unchanged with no PUT. Control (raw PUT on the same
// provider): the server answers 200 to {name, issuerUrl, description} and
// the read-back has no description (AgentIdentityProviderRequest has only
// name and issuerUrl). The provider is deleted and reads 404.
func TestW1b6e_ProviderUpdateRefusesDroppedFields(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "6e"
	issuer := "https://example.com/" + runPrefix() + "6e"

	created, _ := w1CLIJSON(t, "W1b.6e", "gctl", []int{0}, "ai", "identity", "provider", "create", "--name", name, "--issuer-url", issuer)

	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("create output has no id")
	}

	path := gammaBase + "/modules/aim/catalog/agent-identity-providers/" + url.PathEscape(id)
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	puts := func() int { return w1Count(t, http.MethodPut, "/agent-identity-providers/"+id) }
	desc := w1File(t, []byte(`{"description":"`+runPrefix()+`desc"}`))

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		r := runCLI(t, "W1b.6e", CLIOpts{}, "gctl", append([]string{"ai", "identity", "provider", "update", id, "-f", desc, "-o", "json"}, extra...)...)
		if r.Code != 2 || !strings.Contains(r.Stderr, "description") || strings.Contains(r.Stderr, runPrefix()+"desc") || puts() != 0 {
			t.Fatalf("a description change %v: exit %d, %d PUT(s), want 2 naming the field without its value and no PUT", extra, r.Code, puts())
		}
	}

	_, got := rawGet(t, path)

	var edited map[string]any
	if err := json.Unmarshal(got, &edited); err != nil {
		t.Fatal(err)
	}

	edited["name"] = name + "b"
	b, _ := json.Marshal(edited)
	file := w1File(t, b)

	if o, _ := w1CLIJSON(t, "W1b.6e", "gctl", []int{0}, "ai", "identity", "provider", "update", id, "-f", file); o["status"] != "updated" || puts() != 1 {
		t.Fatalf("the edited get output: status %v, %d PUT(s)", o["status"], puts())
	}

	var back map[string]any

	w1RawJSON(t, path, &back)

	if back["name"] != name+"b" || back["issuerUrl"] != issuer {
		t.Fatal("the raw read-back does not hold the new name and the same issuer URL")
	}

	if o, _ := w1CLIJSON(t, "W1b.6e", "gctl", []int{0}, "ai", "identity", "provider", "update", id, "-f", file); o["status"] != "unchanged" || puts() != 1 {
		t.Fatalf("the re-run: status %v, %d PUT(s)", o["status"], puts())
	}

	// Control: the server drops an unknown key with a 200.
	code, _ := rawDoJSON(t, http.MethodPut, path, map[string]any{"name": name + "b", "issuerUrl": issuer, "description": runPrefix() + "desc"})
	if code != http.StatusOK {
		t.Fatalf("control PUT: %d", code)
	}

	var after map[string]any

	w1RawJSON(t, path, &after)

	if _, has := after["description"]; has || after["name"] != name+"b" {
		t.Fatalf("control: the read-back keys %v", w1Keys(after))
	}

	if o, _ := w1Confirm(t, "W1b.6e", "ai", "identity", "provider", "delete", id); o["status"] != "deleted" {
		t.Fatalf("delete status %v", o["status"])
	}

	deleted = true

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("read after delete: %d, want 404", status)
	}

	w1NoBlocked(t)
}

func w1Keys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	return keys
}
