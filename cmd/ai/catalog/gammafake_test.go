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
	"fmt"
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/cmd/ai/catalog"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// s4Leaves are the catalog leaves of completion r1 session 4.
var s4Leaves = []string{
	"item get", "item list", "item delete", "knowledge create", "knowledge delete", "knowledge fetch-remote",
	"knowledge get", "knowledge list", "knowledge update", "model create", "model get", "model list",
}

// TestCatalogLeavesAgainstGammafake drives the session-4 catalog leaves over
// a real HTTP client against gammafake, whose models and knowledge entries
// are stateful with the live rules (WP5-R4): every example of the twelve
// leaves, then model and knowledge create → read → rerun "exists" (no
// write) → conflicting create exit 6 (no write) → update (rerun unchanged)
// → delete (no token exit 2, confirmed, read 5, again 5).
func TestCatalogLeavesAgainstGammafake(t *testing.T) {
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	const sourceID = "9a1c7e52-0000-4000-8000-0000000000aa"

	files := map[string]string{
		"model.yaml":         writeFile(t, "model.yaml", "name: fake-model\nqueryName: fake-q\nprovider: example\ncontextWindow: 1000\n"),
		"model-request.yaml": writeFile(t, "model-request.yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: fake-model-2\n  queryName: fake-q2\n  provider: example\n"),
		"knowledge.yaml":     writeFile(t, "knowledge.yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: runbook\n  type: text\n  content: synthetic\n"),
		"patch.yaml":         writeFile(t, "patch.yaml", "definition:\n  content: synthetic v2\n"),
	}

	examplesAgainstGammafake(t, c, s4Leaves, files, sourceID, nil)

	writes := func() int { return len(srv.MutatingRequests()) }
	model := []string{"catalog", "model", "create", "--source", sourceID, "--definition-file", files["model.yaml"]}

	modelID := confirmed(t, c, "created", model...)

	before := writes()
	if again := kt.RunClient(t, c, kt.Opts{}, model...); again.Err != nil || kt.Doc(t, again.Out)["status"] != "exists" ||
		kt.Doc(t, again.Out)["id"] != modelID || writes() != before {
		t.Fatalf("model create rerun: %v %s, writes %d", again.Err, again.Out, writes()-before)
	}

	other := writeFile(t, "other.yaml", "name: other\nqueryName: FAKE-Q\nprovider: example\n")
	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "model", "create", "--source", sourceID, "--definition-file", other); res.Code != 6 || writes() != before {
		t.Fatalf("model create on a taken queryName: exit %d, writes %d", res.Code, writes()-before)
	}

	for _, args := range [][]string{
		{"catalog", "model", "get", modelID}, {"catalog", "item", "get", modelID},
		{"catalog", "model", "list", "--q", "fake-q"}, {"catalog", "item", "list", "--source", sourceID, "--kind", "model"},
	} {
		res := kt.RunClient(t, c, kt.Opts{}, args...)
		if res.Err != nil || !strings.Contains(res.Out, modelID) {
			t.Fatalf("%v: %v, the model is not in the answer", args, res.Err)
		}
	}

	cwPatch := writeFile(t, "cw.yaml", "definition:\n  contextWindow: 2000\n")
	upd := []string{"catalog", "model", "update", modelID, "-f", cwPatch}
	confirmed(t, c, "updated", upd...)

	before = writes()
	if res := kt.RunClient(t, c, kt.Opts{}, upd...); kt.Doc(t, res.Out)["status"] != "unchanged" || writes() != before {
		t.Fatalf("model update rerun: %s, writes %d", res.Out, writes()-before)
	}

	deleteCycle(t, c, writes, []string{"catalog", "item", "delete", modelID}, []string{"catalog", "model", "get", modelID})

	knowledgeCycleAgainstGammafake(t, c, writes, files)

	for _, r := range srv.Requests() {
		if !r.HasAuth {
			t.Fatalf("%s was sent without the bearer", r)
		}
	}
}

// knowledgeCycleAgainstGammafake: the knowledge create example created
// "runbook", so the same request is "exists"; the name in other case on
// another source exits 6; list --q --type finds it; update, rerun unchanged;
// the delete cycle.
func knowledgeCycleAgainstGammafake(t *testing.T, c client.GraviteeClient, writes func() int, files map[string]string) {
	t.Helper()

	knowledge := []string{"catalog", "knowledge", "create", "-f", files["knowledge.yaml"]}

	before := writes()
	k := kt.RunClient(t, c, kt.Opts{}, knowledge...)
	kID, _ := kt.Doc(t, k.Out)["id"].(string)

	if k.Err != nil || kt.Doc(t, k.Out)["status"] != "exists" || writes() != before {
		t.Fatalf("knowledge create rerun: %v %s", k.Err, k.Out)
	}

	clash := writeFile(t, "clash.yaml", "sourceId: other\ndefinition:\n  name: RUNBOOK\n  type: text\n  content: x\n")
	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "knowledge", "create", "-f", clash); res.Code != 6 || writes() != before {
		t.Fatalf("knowledge create on a taken name: exit %d, writes %d", res.Code, writes()-before)
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "knowledge", "list", "--q", "RUN", "--type", "text"); res.Err != nil || !strings.Contains(res.Out, kID) {
		t.Fatalf("knowledge list --q: %v %s", res.Err, res.Out)
	}

	kUpd := []string{"catalog", "knowledge", "update", kID, "-f", files["patch.yaml"]}
	confirmed(t, c, "updated", kUpd...)

	before = writes()
	if res := kt.RunClient(t, c, kt.Opts{}, kUpd...); kt.Doc(t, res.Out)["status"] != "unchanged" || writes() != before {
		t.Fatalf("knowledge update rerun: %s", res.Out)
	}

	deleteCycle(t, c, writes, []string{"catalog", "knowledge", "delete", kID}, []string{"catalog", "knowledge", "get", kID})
}

// examplesAgainstGammafake runs every example of the session-4 leaves:
// <id> is a fresh id per line (the fake answers its synthetic envelope until
// it is deleted), "--confirm <token>" takes the token of the same command's
// dry run, and each file name is a test file.
func examplesAgainstGammafake(t *testing.T, c client.GraviteeClient, leaves []string, files map[string]string, sourceID string,
	idFor func(leaf string, n int) string,
) {
	t.Helper()

	tree := catalog.NewCatalogCmd(&factory.Factory{})

	n := 0

	for _, leaf := range leaves {
		cmd, _, err := tree.Find(strings.Fields(leaf))
		if err != nil || cmd.Example == "" {
			t.Fatalf("catalog %s has no example", leaf)
		}

		for _, line := range strings.Split(cmd.Example, "\n") {
			n++

			id := fmt.Sprintf("9a1c7e52-0000-4000-8000-00000000e%03d", n)
			if idFor != nil {
				if own := idFor(leaf, n); own != "" {
					id = own
				}
			}

			args, confirm := exampleArgs(t, line, files, sourceID, id)

			if confirm {
				args = append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))
			}

			if res := kt.RunClient(t, c, kt.Opts{}, args...); res.Err != nil {
				t.Fatalf("example %q: exit %d: %v", line, res.Code, res.Err)
			}
		}
	}

	if n < len(leaves) {
		t.Fatalf("%d examples for %d leaves", n, len(leaves))
	}
}

// examplePlaceholders are the ids an example names that no seeded object
// stands for (the fake answers them as the live server would).
var examplePlaceholders = map[string]string{
	"<jobId>": "9a1c7e52-0000-4000-8000-00000000j001", "<agentId>": "provider-agent-1", "<candidateId>": "gpt-4o",
	"<runId>": gammafake.WP5SyntheticRunID,
}

func exampleArgs(t *testing.T, line string, files map[string]string, sourceID, id string) ([]string, bool) {
	t.Helper()

	fields := strings.Fields(line)
	if len(fields) < 3 || fields[0] != "gctl" || fields[1] != "ai" {
		t.Fatalf("example %q does not start with 'gctl ai'", line)
	}

	var (
		args    []string
		confirm bool
	)

	for i := 2; i < len(fields); i++ {
		f := fields[i]

		switch {
		case f == "--confirm" && i+1 < len(fields) && fields[i+1] == "<token>":
			confirm = true
			i++
		case f == "--timeout" && i+1 < len(fields):
			// A poll that never ends fails in seconds, not after the
			// example's own --timeout (V-WP5R1-04).
			args = append(args, f, "5s")
			i++
		case f == "<id>":
			args = append(args, id)
		case f == "<sourceId>":
			args = append(args, sourceID)
		case examplePlaceholders[f] != "":
			args = append(args, examplePlaceholders[f])
		case files[f] != "":
			args = append(args, files[f])
		default:
			if strings.HasPrefix(f, "<") {
				t.Fatalf("example %q: unknown placeholder %s", line, f)
			}

			args = append(args, f)
		}
	}

	return args, confirm
}

// confirmed runs a write with the token of its dry run, checks the status
// and returns the id.
func confirmed(t *testing.T, c client.GraviteeClient, status string, args ...string) string {
	t.Helper()

	res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...)
	if res.Err != nil || kt.Doc(t, res.Out)["status"] != status {
		t.Fatalf("%v: %v %s", args, res.Err, res.Out)
	}

	id, _ := kt.Doc(t, res.Out)["id"].(string)

	return id
}

// deleteCycle: no token exit 2 with no write, confirmed "deleted", the read
// exit 5, the delete again exit 5 with no write.
func deleteCycle(t *testing.T, c client.GraviteeClient, writes func() int, del, read []string) {
	t.Helper()

	before := writes()
	if res := kt.RunClient(t, c, kt.Opts{}, del...); res.Code != 2 || writes() != before {
		t.Fatalf("%v without a token: exit %d, writes %d", del, res.Code, writes()-before)
	}

	confirmed(t, c, "deleted", del...)

	if res := kt.RunClient(t, c, kt.Opts{}, read...); res.Code != 5 {
		t.Fatalf("%v after the delete: exit %d, want 5", read, res.Code)
	}

	before = writes()
	if res := kt.RunClient(t, c, kt.Opts{}, append(del, "--dry-run")...); res.Code != 5 || writes() != before {
		t.Fatalf("%v again: exit %d, writes %d", del, res.Code, writes()-before)
	}
}
