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

// w1Confirm runs args with --dry-run, then again with the plan's token. It
// returns the confirmed result and every stream it saw.
func w1Confirm(t *testing.T, id string, args ...string) (map[string]any, string) {
	t.Helper()

	plan, r := w1CLIJSON(t, id, "gctl", []int{0}, append(args, "--dry-run")...)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	tok, _ := plan["confirmToken"].(string)
	if !strings.HasPrefix(tok, "gct1.") {
		t.Fatal("the dry run printed no confirm token")
	}

	// Without the token a dangerous leaf refuses with exit 2.
	r1 := runCLI(t, id, CLIOpts{}, "gctl", append(args, "-o", "json")...)
	if r1.Code != 2 {
		t.Fatalf("unconfirmed exit %d, want 2", r1.Code)
	}

	out, r2 := w1CLIJSON(t, id, "gctl", []int{0}, append(args, "--confirm", tok)...)
	assertNoSecrets(t, r2.Stdout, r2.Stderr)

	return out, r.Stdout + r.Stderr + r1.Stdout + r1.Stderr + r2.Stdout + r2.Stderr
}

// W1b.5: credential create (secret from a file) → get (masked) → update →
// idempotent update (no PUT) → rotate --confirm → consumers (empty) →
// delete --confirm → 404. The synthetic secret never appears in any output.
func TestW1b5_CredentialLifecycle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "2"
	secret := runPrefix() + "synthetic-value-not-a-real-secret"
	rotated := secret + "-rotated"

	file := w1File(t, []byte(`{"name":"`+name+`","strategy":"API_KEY","configuration":{"headerName":"X-Api-Key"},"values":{"value":"`+secret+`"}}`))

	created, r := w1CLIJSON(t, "W1b.5", "gctl", []int{0}, "ai", "credential", "create", "-f", file)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	outputs := []string{r.Stdout + r.Stderr}

	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("create output has no id")
	}

	path := gammaBase + "/credentials/" + url.PathEscape(id)
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	got, r := w1CLIJSON(t, "W1b.5", "gctl-ro", []int{0}, "ai", "credential", "get", id)
	outputs = append(outputs, r.Stdout+r.Stderr)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	refs, _ := got["secretReferences"].(map[string]any)
	value, _ := refs["value"].(map[string]any)

	if value["reference"] != "********" || got["name"] != name {
		t.Fatal("secretReferences is not masked, or the name differs")
	}

	change := w1File(t, []byte(`{"configuration":{"headerName":"X-Other"}}`))

	upd, ru := w1CLIJSON(t, "W1b.5", "gctl", []int{0}, "ai", "credential", "update", id, "-f", change)
	if upd["status"] != "updated" {
		t.Fatalf("update status %v", upd["status"])
	}

	outputs = append(outputs, ru.Stdout+ru.Stderr)

	puts := w1Count(t, http.MethodPut, "/credentials/"+id)

	if out, _ := w1CLIJSON(t, "W1b.5", "gctl", []int{0}, "ai", "credential", "update", id, "-f", change); out["status"] != "unchanged" {
		t.Fatalf("second identical update status %v", out["status"])
	}

	if w1Count(t, http.MethodPut, "/credentials/"+id) != puts {
		t.Fatal("the second identical update sent a PUT")
	}

	values := w1File(t, []byte(`{"values":{"value":"`+rotated+`"}}`))

	out, streams := w1Confirm(t, "W1b.5", "ai", "credential", "rotate", id, "-f", values)
	if out["status"] != "rotated" {
		t.Fatalf("rotate status %v", out["status"])
	}

	outputs = append(outputs, streams)

	cons, r := w1CLIJSON(t, "W1b.5", "gctl-ro", []int{0}, "ai", "credential", "consumers", id)
	outputs = append(outputs, r.Stdout+r.Stderr)

	if data, _ := cons["data"].([]any); len(data) != 0 {
		t.Fatal("a fresh credential has consumers")
	}

	if out, _ := w1Confirm(t, "W1b.5", "ai", "credential", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete status %v", out["status"])
	}

	deleted = true

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("read after delete: %d, want 404", status)
	}

	for _, o := range outputs {
		if strings.Contains(o, secret) || strings.Contains(o, rotated) {
			t.Fatal("a synthetic secret value reached the CLI output")
		}
	}

	w1NoBlocked(t)
}
