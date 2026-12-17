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
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"testing"
)

// W1b.3b: the daemon-authentication singletons on the live stack without a
// write (07 P1b-8). cert enrol --dry-run plans exactly the PUT of the
// certificate whose id is the thumbprint gctl computes locally (base64url
// SHA-256 of the DER), which is the module's own (the _validate answer);
// without a token it exits 2; set-methods plans zero items for the current
// values and one PUT for the opposite; cert remove of an id daemon
// authentication does not list exits 5. No PUT or DELETE reaches the stack
// and the daemon-authentication fingerprint is unchanged.
func TestW1b3b_DaemonAuthSingletonsPlanWithoutWriting(t *testing.T) {
	w1RequireNonpersist(t)

	const auth = "/modules/edge/daemon-authentication"

	before := w1Fingerprint(t, gammaBase+auth)
	leaf := w1LeafCertificate(t)
	file := w1File(t, leaf)

	block, _ := pem.Decode(leaf)
	sum := sha256.Sum256(block.Bytes)
	local := base64.RawURLEncoding.EncodeToString(sum[:])

	inspected, r := w1CLIJSON(t, "W1b.3b", "gctl", []int{0}, "ai", "edge", "daemon-auth", "cert", "inspect", "-f", file)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	if inspected["thumbprint"] != local {
		t.Fatalf("the module's thumbprint differs from the local base64url SHA-256 of the DER")
	}

	plan, r := w1CLIJSON(t, "W1b.3b", "gctl", []int{0}, "ai", "edge", "daemon-auth", "cert", "enrol", "-f", file, "--dry-run")
	assertNoSecrets(t, r.Stdout, r.Stderr)

	items, _ := plan["items"].([]any)
	first, _ := w1FirstItem(items)

	if len(items) != 2 || first["method"] != http.MethodPut || first["id"] != local {
		t.Fatalf("enrol plan: %d item(s), first %v %v", len(items), first["method"], first["action"])
	}

	if unconfirmed := runCLI(t, "W1b.3b", CLIOpts{}, "gctl", "ai", "edge", "daemon-auth", "cert", "enrol", "-f", file, "-o", "json"); unconfirmed.Code != 2 {
		t.Fatalf("enrol without a token: exit %d, want 2", unconfirmed.Code)
	}

	var cur struct {
		Methods struct {
			MTLS    bool `json:"mtls"`
			Keyless bool `json:"keyless"`
		} `json:"methods"`
	}

	w1RawJSON(t, gammaBase+auth, &cur)

	onOff := map[bool]string{true: "on", false: "off"}

	same, r := w1CLIJSON(t, "W1b.3b", "gctl", []int{0}, "ai", "edge", "daemon-auth", "set-methods", "--mtls", onOff[cur.Methods.MTLS], "--dry-run")
	assertNoSecrets(t, r.Stdout, r.Stderr)

	if items, _ := same["items"].([]any); len(items) != 0 {
		t.Fatalf("set-methods to the current values plans %d item(s)", len(items))
	}

	flip, _ := w1CLIJSON(t, "W1b.3b", "gctl", []int{0}, "ai", "edge", "daemon-auth", "set-methods", "--keyless", onOff[!cur.Methods.Keyless], "--dry-run")
	if items, _ := flip["items"].([]any); len(items) != 2 {
		t.Fatalf("set-methods to the opposite keyless plans %d item(s), want PUT + read-back", len(items))
	}

	if gone := runCLI(t, "W1b.3b", CLIOpts{}, "gctl", "ai", "edge", "daemon-auth", "cert", "remove", runPrefix()+"cert", "--dry-run", "-o", "json"); gone.Code != 5 || gone.Stdout != "" {
		t.Fatalf("remove of an id not listed: exit %d, stdout %d bytes; want 5 and none", gone.Code, len(gone.Stdout))
	}

	if n := w1Count(t, http.MethodPut, "") + w1Count(t, http.MethodDelete, ""); n != 0 {
		t.Fatalf("%d PUT/DELETE request(s) reached the stack", n)
	}

	if w1Fingerprint(t, gammaBase+auth) != before {
		t.Fatal("daemon authentication changed")
	}
}

func w1FirstItem(items []any) (map[string]any, bool) {
	if len(items) == 0 {
		return nil, false
	}

	m, ok := items[0].(map[string]any)

	return m, ok
}
