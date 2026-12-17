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
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// s6Leaves are the catalog source leaves of completion r1 session 6.
var s6Leaves = []string{
	"source templates", "source settings", "source test", "source update", "source add-models", "source azure-deployments",
	"source discover-agents", "source discovered-agents", "source import-agents", "source import-candidates",
	"source import-models", "source resync-models",
}

// TestCatalogS6LeavesAgainstGammafake drives the session-6 leaves over a
// real HTTP client against gammafake, whose connection tests, agent jobs
// and Azure listing keep the live rules (WP5-R6): every example of the
// twelve leaves (an agent-provider or template LLM source is seeded where
// the example needs one), then the server's refusals of source test and
// azure-deployments (exit 7), a discovery and an import on an agent-provider
// source (jobId) with its discovered agents read back, the same on an MCP
// source (400, exit 7) and on a deleted source (exit 5).
func TestCatalogS6LeavesAgainstGammafake(t *testing.T) { //nolint:cyclop,funlen // one scenario, step by step
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	const sourceID = "9a1c7e52-0000-4000-8000-0000000000aa"

	files := map[string]string{
		"provider-test.yaml": writeFile(t, "provider-test.yaml", "providerId: google-agent\nconfiguration: '{\"projectId\":\"p\"}'\n"),
		"azure.yaml":         writeFile(t, "azure.yaml", "subscriptionId: s\nresourceGroup: rg\naccountName: a\nazureToken: synthetic-token\n"),
		"models.yaml":        writeFile(t, "models.yaml", "models:\n- name: m1\n  queryName: m1\n  provider: custom\n"),
		"patch.yaml":         writeFile(t, "patch.yaml", "definition:\n  description: d\n"),
	}

	seed := func(kind, typ, name string) string {
		return confirmed(t, c, "created", "catalog", "source", "create", "--kind", kind,
			"--definition-file", writeFile(t, name+".yaml", "type: "+typ+"\nname: "+name+"\nproviderId: google-agent\n"))
	}

	examplesAgainstGammafake(t, c, s6Leaves, files, sourceID, func(leaf string, n int) string {
		switch leaf {
		case "source discover-agents", "source discovered-agents", "source import-agents":
			return seed("agent.provider.google-agent", "agent-provider", fmt.Sprintf("fake-s6-gp-%d", n))
		case "source import-candidates", "source import-models":
			return seed("llm.provider.openai", "llm-provider", fmt.Sprintf("fake-s6-oai-%d", n))
		case "source add-models":
			return seed("llm.provider.custom", "llm-provider", fmt.Sprintf("fake-s6-custom-%d", n))
		}

		return ""
	})

	writes := func() int { return len(srv.MutatingRequests()) }

	for name, doc := range map[string]string{
		"source.input.invalid":                 "configuration: '{}'\n",
		"agent-provider.not-found":             "providerId: nope\nconfiguration: '{}'\n",
		"agent-provider.configuration.invalid": "providerId: google-agent\n",
	} {
		args := []string{"catalog", "source", "test", "-f", writeFile(t, "t.yaml", doc)}

		before := writes()
		if res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...); res.Code != 7 ||
			!strings.Contains(res.Stderr, name) || writes() != before+1 {
			t.Fatalf("source test (%s): exit %d, writes %d", name, res.Code, writes()-before)
		}
	}

	for name, doc := range map[string]string{
		"source.input.invalid":              "subscriptionId: s\n",
		"llm-provider.azure-token-required": "subscriptionId: s\nresourceGroup: rg\naccountName: a\n",
		"llm-provider.credential.not-found": "subscriptionId: s\nresourceGroup: rg\naccountName: a\ndiscoveryCredentialId: c-1\n",
	} {
		args := []string{"catalog", "source", "azure-deployments", "-f", writeFile(t, "az.yaml", doc)}
		if res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...); res.Code != 7 ||
			!strings.Contains(res.Stderr, name) {
			t.Fatalf("azure-deployments (%s): exit %d", name, res.Code)
		}
	}

	gp := seed("agent.provider.google-agent", "agent-provider", "fake-s6-own")

	job := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "discover-agents", gp, "--confirm",
		kt.TokenClient(t, c, kt.Opts{}, "catalog", "source", "discover-agents", gp), "-o", "json").Out)["jobId"]
	if job == nil || job == "" {
		t.Fatal("discover-agents printed no jobId")
	}

	found := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "discovered-agents", gp, "--job", fmt.Sprint(job), "-o", "json")
	if pg, _ := kt.Doc(t, found.Out)["pagination"].(map[string]any); found.Err != nil || pg["totalCount"] != float64(0) {
		t.Fatalf("discovered-agents --job: %v %s", found.Err, found.Out)
	}

	imp := []string{"catalog", "source", "import-agents", gp, "--agent", "provider-agent-1"}
	if doc := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, append(imp, "--confirm", kt.TokenClient(t, c, kt.Opts{}, imp...))...).Out); doc["jobId"] == nil {
		t.Fatalf("import-agents: %v", doc)
	}

	mcp := confirmed(t, c, "created", "catalog", "source", "create", "--kind", "mcp.server",
		"--definition-file", writeFile(t, "mcp.yaml", "type: mcp-gateway\nname: fake-s6-mcp\n"))

	for _, args := range [][]string{
		{"catalog", "source", "discover-agents", mcp}, {"catalog", "source", "import-agents", mcp, "--agent", "x"},
	} {
		if res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...); res.Code != 7 ||
			!strings.Contains(res.Stderr, "source.not-agent-provider") {
			t.Fatalf("%v on an MCP source: exit %d", args, res.Code)
		}
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "discovered-agents", mcp); res.Code != 7 {
		t.Fatalf("discovered-agents of an MCP source: exit %d", res.Code)
	}

	confirmed(t, c, "deleted", "catalog", "source", "delete", gp)

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "discover-agents", gp, "--confirm",
		kt.TokenClient(t, c, kt.Opts{}, "catalog", "source", "discover-agents", gp)); res.Code != 5 {
		t.Fatalf("discover-agents of a deleted source: exit %d", res.Code)
	}

	for _, r := range srv.Requests() {
		if !r.HasAuth {
			t.Fatalf("%s was sent without the bearer", r)
		}
	}
}
