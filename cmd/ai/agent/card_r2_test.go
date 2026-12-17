// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// The success path of card fetch over a real HTTP client against gammafake
// (the live rules of spikes WP5-R1 / WP5-R9): the dry run sends nothing and
// names the host; the confirmed fetch sends one POST and prints the
// prefilled definition; a re-run answers the same definition; the fetched
// card is what card set takes (the agent then has the card's endpoint and a
// second set sends nothing); a host that is not public and a host without a
// card exit 9 with fetch_failed and the cause in the hint.
func TestCardFetchSuccessPathOverHTTP(t *testing.T) { //nolint:cyclop,funlen // one scenario, step by step
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	const agentID = "9a1c7e52-0000-4000-8000-0000000000c6"

	fetch := []string{"agent", "card", "fetch", "--url", "https://agents.example.com/billing", "-o", "json"}

	before := len(srv.MutatingRequests())
	plan := kt.RunClient(t, c, kt.Opts{}, append(fetch, "--dry-run")...)

	if plan.Err != nil || len(srv.MutatingRequests()) != before || !strings.Contains(plan.Out, "agents.example.com") ||
		kt.Doc(t, plan.Out)["confirmToken"] == "" {
		t.Fatalf("dry run: exit %d, %d write(s): %s", plan.Code, len(srv.MutatingRequests())-before, plan.Out)
	}

	token := kt.TokenClient(t, c, kt.Opts{}, fetch...)
	before = len(srv.MutatingRequests())
	res := kt.RunClient(t, c, kt.Opts{}, append(fetch, "--confirm", token)...)

	if res.Err != nil || len(srv.MutatingRequests())-before != 1 {
		t.Fatalf("confirmed fetch: exit %d, %d write(s): %v", res.Code, len(srv.MutatingRequests())-before, res.Err)
	}

	first := kt.Doc(t, res.Out)
	endpoint := fetchedEndpoint(t, first)

	if first["name"] != "fetched" || endpoint != "https://agents.example.com/a2a/v1" {
		t.Fatalf("fetched definition: name %v, endpoint %q", first["name"], endpoint)
	}

	again := kt.RunClient(t, c, kt.Opts{}, fetch...)
	if again.Err != nil || fetchedEndpoint(t, kt.Doc(t, again.Out)) != endpoint {
		t.Fatalf("re-run: exit %d: %s", again.Code, again.Out)
	}

	if table := kt.RunClient(t, c, kt.Opts{}, "agent", "card", "fetch", "--url", "https://agents.example.com/billing"); table.Err != nil ||
		!strings.Contains(table.Out, "fetched") {
		t.Fatalf("table output: exit %d: %s", table.Code, table.Out)
	}

	// The fetched card is the input of card set.
	file := filepath.Join(t.TempDir(), "card.json")
	card, _ := first["a2aCard"].(string)
	if err := os.WriteFile(file, []byte(card), 0o600); err != nil {
		t.Fatal(err)
	}

	set := kt.RunClient(t, c, kt.Opts{}, "agent", "card", "set", agentID, "-f", file, "-o", "json")
	if set.Err != nil || kt.Doc(t, set.Out)["status"] != "card-set" {
		t.Fatalf("card set of the fetched card: exit %d: %s", set.Code, set.Out)
	}

	before = len(srv.MutatingRequests())
	if rerun := kt.RunClient(t, c, kt.Opts{}, "agent", "card", "set", agentID, "-f", file, "-o", "json"); rerun.Err != nil ||
		kt.Doc(t, rerun.Out)["status"] != "unchanged" || len(srv.MutatingRequests()) != before {
		t.Fatalf("card set re-run: exit %d, %d write(s): %s", rerun.Code, len(srv.MutatingRequests())-before, rerun.Out)
	}

	for _, u := range []string{"http://127.0.0.1:9/card.json", "http://localhost:8083/x.json", "https://example.com"} {
		res := kt.RunClient(t, c, kt.Opts{}, "agent", "card", "fetch", "--url", u)

		var env struct {
			Error struct {
				Hint      string `json:"hint"`
				Retryable bool   `json:"retryable"`
				Technical string `json:"technicalCode"`
			} `json:"error"`
		}

		if res.Code != 9 || json.Unmarshal([]byte(res.Stderr), &env) != nil || env.Error.Technical != "agent.card.fetch_failed" ||
			!env.Error.Retryable || !strings.Contains(env.Error.Hint, "not public") {
			t.Fatalf("%s: exit %d, envelope %s", u, res.Code, res.Stderr)
		}
	}
}

func fetchedEndpoint(t *testing.T, doc map[string]any) string {
	t.Helper()

	eps, _ := doc["entrypoints"].([]any)
	if len(eps) == 0 {
		t.Fatalf("the fetched definition has no entrypoint: %v", doc)
	}

	ep, _ := eps[0].(map[string]any)
	u, _ := ep["url"].(string)

	return u
}
