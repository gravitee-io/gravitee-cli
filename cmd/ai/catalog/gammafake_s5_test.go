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

package catalog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/cmd/ai/catalog"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// s5Leaves are the catalog leaves of completion r1 session 5.
var s5Leaves = []string{
	"model delete", "model update", "price-list list", "skill delete", "skill get", "skill list",
	"source create", "source delete", "source get", "source list", "source discover", "source sync",
}

// TestCatalogS5LeavesAgainstGammafake drives the session-5 leaves over a
// real HTTP client against gammafake, whose sources, sync runs and skills
// keep the live rules (WP5-R5): every example of the twelve leaves (a skill
// or agent-provider source is seeded where the example needs one), then
// source create → rerun "exists" (no write) → another definition exit 6
// (no write) → get / list → delete cycle; sync of an agent-provider source
// --wait → failed outcome, sync of an MCP source exit 2 (no write); a
// seeded skill → list --q / get / item get → delete cycle; model delete
// cycle.
func TestCatalogS5LeavesAgainstGammafake(t *testing.T) { //nolint:cyclop,funlen // one scenario, step by step
	defer catalog.SetPollInterval(time.Millisecond)()

	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})
	catURL := srv.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	const sourceID = "9a1c7e52-0000-4000-8000-0000000000aa"

	files := map[string]string{
		"def.yaml":      writeFile(t, "def.yaml", "type: mcp-gateway\nname: fake-s5-example\n"),
		"source.yaml":   writeFile(t, "source.yaml", "sourceKind: mcp.server\ndefinition:\n  type: mcp-gateway\n  name: fake-s5-file\n"),
		"patch.yaml":    writeFile(t, "patch.yaml", "definition:\n  contextWindow: 4000\n"),
		"discover.yaml": writeFile(t, "discover.yaml", "endpoint: http://localhost:1/mcp\ntransport: http\n"),
	}

	agentSource := func(name string) string {
		return confirmed(t, c, "created", "catalog", "source", "create", "--kind", "agent.provider.google-agent",
			"--definition-file", writeFile(t, name+".yaml", "type: agent-provider\nname: "+name+"\nproviderId: google-agent\n"))
	}

	examplesAgainstGammafake(t, c, s5Leaves, files, sourceID, func(leaf string, n int) string {
		switch leaf {
		case "skill get", "skill delete":
			return seedSkill(t, catURL, fmt.Sprintf("fake-skill-%d", n))
		case "source sync":
			return agentSource(fmt.Sprintf("fake-gp-%d", n))
		}

		return ""
	})

	writes := func() int { return len(srv.MutatingRequests()) }

	def := writeFile(t, "own.yaml", "type: mcp-gateway\nname: fake-s5-own\n")
	create := []string{"catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def}
	srcID := confirmed(t, c, "created", create...)

	before := writes()
	if again := kt.RunClient(t, c, kt.Opts{}, create...); again.Err != nil || kt.Doc(t, again.Out)["status"] != "exists" ||
		kt.Doc(t, again.Out)["id"] != srcID || writes() != before {
		t.Fatalf("source create rerun: %v %s, writes %d", again.Err, again.Out, writes()-before)
	}

	other := writeFile(t, "other.yaml", "type: mcp-gateway\nname: fake-s5-own\ndescription: another\n")
	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", other); res.Code != 6 || writes() != before {
		t.Fatalf("source create with another definition: exit %d, writes %d", res.Code, writes()-before)
	}

	for _, args := range [][]string{
		{"catalog", "source", "get", srcID}, {"catalog", "source", "list", "--q", "FAKE-S5-OWN", "--kind", "mcp."},
	} {
		if res := kt.RunClient(t, c, kt.Opts{}, args...); res.Err != nil || !strings.Contains(res.Out, srcID) {
			t.Fatalf("%v: %v, the source is not in the answer", args, res.Err)
		}
	}

	before = writes()
	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "sync", srcID); res.Code != 2 || writes() != before {
		t.Fatalf("sync of an MCP source: exit %d, writes %d", res.Code, writes()-before)
	}

	deleteCycle(t, c, writes, []string{"catalog", "source", "delete", srcID}, []string{"catalog", "source", "get", srcID})

	gp := agentSource("fake-gp-own")
	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "sync", gp, "--wait", "--timeout", "5s"); res.Err != nil ||
		kt.Doc(t, res.Out)["status"] != "failed" || kt.Doc(t, res.Out)["runStatus"] != "FAILED" {
		t.Fatalf("sync --wait: %v %s", res.Err, res.Out)
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "sync-run", "list", "--source", gp); res.Err != nil || !strings.Contains(res.Out, "FAILED") {
		t.Fatalf("sync-run list --source: %v %s", res.Err, res.Out)
	}

	skill := seedSkill(t, catURL, "fake-skill-own")
	for _, args := range [][]string{
		{"catalog", "skill", "list", "--q", "SKILL-OWN"}, {"catalog", "skill", "get", skill}, {"catalog", "item", "get", skill},
	} {
		if res := kt.RunClient(t, c, kt.Opts{}, args...); res.Err != nil || !strings.Contains(res.Out, skill) {
			t.Fatalf("%v: %v, the skill is not in the answer", args, res.Err)
		}
	}

	deleteCycle(t, c, writes, []string{"catalog", "skill", "delete", skill}, []string{"catalog", "skill", "get", skill})

	model := confirmed(t, c, "created", "catalog", "model", "create", "--source", sourceID, "--definition-file",
		writeFile(t, "m.yaml", "name: fake-s5-model\nqueryName: fake-s5-q\nprovider: example\n"))
	deleteCycle(t, c, writes, []string{"catalog", "model", "delete", model}, []string{"catalog", "model", "get", model})

	for _, r := range srv.Requests() {
		if !r.HasAuth {
			t.Fatalf("%s was sent without the bearer", r)
		}
	}
}

// seedSkill uploads a skill to the fake (gctl ships no skill upload) and
// returns its id.
func seedSkill(t *testing.T, catURL, name string) string {
	t.Helper()

	ct, payload := gammafake.SkillUpload(name, "synthetic", "Do the synthetic thing.")

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, catURL+"/skills", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+gammafake.DefaultToken)
	req.Header.Set("Content-Type", ct)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	var m map[string]any
	if json.NewDecoder(resp.Body).Decode(&m) != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("skill upload: %d", resp.StatusCode)
	}

	id, _ := m["id"].(string)

	return id
}
