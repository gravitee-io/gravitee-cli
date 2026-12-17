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
	"net/url"
	"strings"
	"testing"
	"time"
)

// AF.2 API Score on run-owned AI APIs. An MCP proxy: --dry-run plans with a
// confirm token and sends nothing; --confirm sends the request, which
// succeeds or fails cleanly (exit 9 scoring_unavailable when the
// installation cannot reach the API Score service); the scoring section is
// read until a report or the server's error shows (2 min at most). LLM and
// A2A proxies have no scoring routes (404 on both): score refuses them
// (exit 2), the dry run before any write. No output carries a secret.
func TestAF2_DeployableScore(t *testing.T) {
	requireWrite(t)

	var settings struct {
		APIScore struct {
			Enabled bool `json:"enabled"`
		} `json:"apiScore"`
	}

	wp11RawJSON(t, v1Base()+"/settings", &settings)

	if !settings.APIScore.Enabled {
		t.Skip("apiScore.enabled=false on this environment: score is refused with exit 7 (covered by P11.8)")
	}

	name := runPrefix() + "af2-mcp"
	mcp := wp3Str(wp3OK(t, "AF.2", m3bProxyBody(name)...), "id")
	deleted := false

	wp3Cleanup(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(mcp), &deleted)

	af2ScoreMCP(t, mcp)

	for kind, id := range map[string]string{"LLM_PROXY": p119LLM(t), "A2A_PROXY": p119A2A(t)} {
		before := len(mutating(t))

		dry := ai(t, "AF.2", "deployable", "score", id, "--dry-run")
		if dry.Code != 2 || len(mutating(t)) != before || !strings.Contains(dry.Stderr, "MCP proxies only") {
			t.Fatalf("%s score --dry-run: exit %d, %d write(s), %.200s", kind, dry.Code, len(mutating(t))-before, dry.Stderr)
		}

		r := ai(t, "AF.2", "deployable", "score", id)
		if r.Code != 2 || !strings.Contains(r.Stderr, kind) {
			t.Fatalf("%s score: exit %d (%s)", kind, r.Code, errorCode(r.Stderr))
		}

		assertNoSecrets(t, "{}", dry.Stderr+r.Stderr)
		t.Logf("%s: refused (exit 2), the scoring routes answer 404 for this type", kind)
	}
}

func af2ScoreMCP(t *testing.T, id string) {
	t.Helper()

	before := len(mutating(t))

	dry := ai(t, "AF.2", "deployable", "score", id, "--dry-run")

	var plan map[string]any
	if dry.Code != 0 || json.Unmarshal([]byte(dry.Stdout), &plan) != nil || len(mutating(t)) != before {
		t.Fatalf("MCP score --dry-run: exit %d, %d write(s)", dry.Code, len(mutating(t))-before)
	}

	token, _ := plan["confirmToken"].(string)
	if token == "" {
		t.Fatal("MCP score --dry-run: no confirm token in the plan")
	}

	assertNoSecrets(t, dry.Stdout, dry.Stderr)

	r := ai(t, "AF.2", "deployable", "score", id, "--confirm", token)

	switch {
	case r.Code == 0:
		assertNoSecrets(t, r.Stdout, r.Stderr)
	case scoringUnavailable(r):
		t.Logf("MCP score: exit 9 scoring_unavailable (external: this installation does not reach the API Score service)")
	default:
		t.Fatalf("MCP score --confirm: exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	start := time.Now()

	for time.Since(start) < 2*time.Minute {
		g := ai(t, "AF.2", "deployable", "get", id, "--section", "scoring")
		if g.Code != 0 {
			t.Fatalf("get --section scoring: exit %d (%s)", g.Code, errorCode(g.Stderr))
		}

		assertNoSecrets(t, g.Stdout, g.Stderr)

		var section map[string]any
		if json.Unmarshal([]byte(g.Stdout), &section) != nil {
			t.Fatalf("scoring section is not a JSON object")
		}

		if strings.Contains(g.Stdout, `"errorMessage"`) {
			t.Logf("MCP scoring section after %s: the server's error, top-level keys %v", time.Since(start).Round(time.Second), keysOf(section))

			return
		}

		if len(section) > 0 && r.Code == 0 && !strings.Contains(g.Stdout, "PENDING") {
			t.Logf("MCP scoring report after %s: keys %v", time.Since(start).Round(time.Second), keysOf(section))

			return
		}

		time.Sleep(5 * time.Second)
	}

	t.Fatalf("no scoring report or error within 2 min")
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	return out
}

// scoringUnavailable: score exited 9 scoring_unavailable, i.e. the
// installation cannot reach the API Score service (a stack condition, not a
// gctl failure).
func scoringUnavailable(r Result) bool {
	return r.Code == 9 && strings.Contains(r.Stderr, "scoring_unavailable")
}
