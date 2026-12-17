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
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The shape rule masks at ingress in the write binary. One run-owned
// authorization entity carries every shape in its attributes (the entity
// store keeps nested attributes as sent), each with its own canary: the
// HMAC resolverParameter, storepass, keypass, a PKCS12-typed content, a
// keystore file's content, an encrypted property value and an
// X-Authorization-Extra header value. The raw GET proves every canary is
// stored; gctl (json, yaml, table, --debug, the upsert plan) and gctl-ro
// then must print none of them.
func TestShapeRuleLiveCanaries(t *testing.T) {
	requireWrite(t)

	id := runPrefix() + "shapes"

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodPost, authzBase()+"/entities/_bulk-delete", map[string]any{"entityIds": []any{id}})
		t.Logf("cleanup bulk delete: %d", code)
	})

	canary := map[string]string{}
	for _, s := range []string{"hmac resolverParameter", "storepass", "keypass", "PKCS12 content", "keystore file content",
		"encrypted property value", "X-Authorization-Extra value"} {
		canary[s] = secretValue(t)
	}

	attrs := map[string]any{
		"jwt":        map[string]any{"signature": "HMAC_HS256", "publicKeyResolver": "GIVEN_KEY", "resolverParameter": canary["hmac resolverParameter"]},
		"jks":        map[string]any{"alias": "dr", "storepass": canary["storepass"], "keypass": canary["keypass"]},
		"trustStore": map[string]any{"type": "PKCS12", "content": canary["PKCS12 content"]},
		"certFile":   map[string]any{"name": "client.p12", "content": canary["keystore file content"]},
		"properties": []any{map[string]any{"key": "upstream.note", "value": canary["encrypted property value"], "encrypted": true}},
		"addHeaders": []any{map[string]any{"name": "X-Authorization-Extra", "value": canary["X-Authorization-Extra value"]}},
	}

	noCanary := func(label string, r Result) {
		t.Helper()

		for shape, c := range canary {
			if strings.Contains(r.Stdout+r.Stderr, c) {
				t.Errorf("%s prints the %s", label, shape)
			}
		}
	}

	f := a213File(t, a213Tool(id, attrs))

	dry := runCLI(t, "SECURITY-R3-02", CLIOpts{}, "gctl", "ai", "authz", "entity", "bulk", "upsert", "-f", f, "--dry-run", "-o", "json")
	noCanary("bulk upsert --dry-run", dry)

	r, out := authzConfirmedRun(t, "SECURITY-R3-02", "ai", "authz", "entity", "bulk", "upsert", "-f", f)
	noCanary("bulk upsert --confirm", r)

	if r.Code != 0 || out["created"] != float64(1) {
		t.Fatalf("upsert: exit %d, created %v (%s)", r.Code, out["created"], r.Stderr)
	}

	status, body := rawGet(t, authzBase()+"/entities/"+url.PathEscape(id))
	if status != http.StatusOK {
		t.Fatalf("raw GET entity: %d", status)
	}

	for shape, c := range canary {
		if !strings.Contains(string(body), c) {
			t.Fatalf("the %s canary was not stored: nothing below would prove redaction", shape)
		}
	}

	for _, format := range []string{"json", "yaml", "table"} {
		noCanary("entity get -o "+format, runCLI(t, "SECURITY-R3-02", CLIOpts{}, "gctl", "ai", "authz", "entity", "get", id, "-o", format))
	}

	for _, c := range []struct {
		bin  string
		args []string
	}{
		{"gctl", []string{"ai", "authz", "entity", "get", id, "-o", "json", "--debug"}},
		{"gctl-ro", []string{"ai", "authz", "entity", "get", id, "-o", "json"}},
		{"gctl-ro", []string{"ai", "authz", "entity", "get", id, "-o", "yaml"}},
	} {
		r := runCLI(t, "SECURITY-R3-02", CLIOpts{}, c.bin, c.args...)
		if r.Code != 0 {
			t.Errorf("%s %s: exit %d (%s)", c.bin, strings.Join(c.args, " "), r.Code, errCode(r.Stderr))
		}

		noCanary(c.bin+" "+strings.Join(c.args, " "), r)
	}

	// The re-run plan diffs the stored entity against the file: it must not
	// print the stored canaries either.
	noCanary("bulk upsert rerun --dry-run", runCLI(t, "SECURITY-R3-02", CLIOpts{}, "gctl", "ai", "authz", "entity", "bulk", "upsert", "-f", f, "--dry-run", "-o", "json"))
}
