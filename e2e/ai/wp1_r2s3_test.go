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

// W1b.6d (read-only): `provider delete` of a provider that agents still use
// (agentCount > 0, a raw GET is the control) exits 6 naming the count and
// the unlink, in a dry run and a plain run, and sends no DELETE. The
// provider is pre-existing: it is only read (GET), never written.
func TestW1b6d_ProviderDeleteOfAProviderInUse(t *testing.T) {
	requireLive(t)

	list, _ := w1CLIJSON(t, "W1b.6d", "gctl-ro", []int{0}, "ai", "identity", "provider", "list", "--all")
	data, _ := list["data"].([]any)

	id := ""

	for _, it := range data {
		m, _ := it.(map[string]any)
		if n, _ := m["agentCount"].(float64); n > 0 {
			id, _ = m["id"].(string)

			break
		}
	}

	if id == "" {
		t.Skip("pending S#: no agent identity provider on this stack has an agent")
	}

	var raw map[string]any

	w1RawJSON(t, gammaBase+"/modules/aim/catalog/agent-identity-providers/"+url.PathEscape(id), &raw)

	if n, _ := raw["agentCount"].(float64); n <= 0 {
		t.Fatalf("control: the raw GET agentCount is %v", raw["agentCount"])
	}

	dels := w1Count(t, http.MethodDelete, "/agent-identity-providers/"+id)

	for _, extra := range [][]string{{"--dry-run"}, nil} {
		r := runCLI(t, "W1b.6d", CLIOpts{}, "gctl", append([]string{"ai", "identity", "provider", "delete", id, "-o", "json"}, extra...)...)
		if r.Code != 6 || strings.TrimSpace(r.Stdout) != "" || !strings.Contains(r.Stderr, "agent identity unlink") {
			t.Fatalf("delete %v of a provider in use: exit %d, want 6 with the unlink hint and empty stdout", extra, r.Code)
		}
	}

	if w1Count(t, http.MethodDelete, "/agent-identity-providers/"+id) != dels {
		t.Fatal("a refused provider delete sent a DELETE")
	}
}
