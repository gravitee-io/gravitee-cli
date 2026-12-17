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

package gammafake

import (
	"net/http"
	"testing"
)

// The fake AM agent PATCH follows aim 6.0.0: name and description are
// applied, any other key is dropped with a 200, and a body with neither
// answers 400 (spikes.md WP1-FIX, WP1-R2S3).
func TestAgentPatchAppliesOnlyNameAndDescription(t *testing.T) {
	s := New(t)

	const agent = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/identity/environments/DEFAULT/domains/d1/agents/agent-1"

	code, out := daemonCall(t, s, http.MethodPatch, agent, map[string]any{
		"description": "d2", "enabled": false, "redirectUris": []string{"https://app.example.com/cb"},
	})
	if code != http.StatusOK || out["description"] != "d2" || out["enabled"] != true || out["redirectUris"] != nil {
		t.Fatalf("mixed PATCH: %d %v", code, out)
	}

	for _, body := range []map[string]any{{"enabled": false}, {"redirectUris": []string{}}, {}} {
		if code, out := daemonCall(t, s, http.MethodPatch, agent, body); code != http.StatusBadRequest || out["message"] == nil {
			t.Fatalf("PATCH %v: %d %v, want 400", body, code, out)
		}
	}
}
