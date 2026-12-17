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
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// TestCatalogR2S5AgainstGammafake drives this session's rules over a real
// HTTP client against gammafake, which follows the live 4.14.3 answers
// (WP5-R12): the knowledge PUT would store a taken name and a type-less
// definition, so gctl refuses both before the PUT; a rename to a free name
// reads back; fetch-remote of a loopback host or a missing path is exit 7
// with a hint; a model an LLM proxy uses is exit 6 after one DELETE, on the
// model and on the item route, and stays readable.
func TestCatalogR2S5AgainstGammafake(t *testing.T) { //nolint:cyclop // one scenario, step by step
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})
	writes := func() int { return len(srv.MutatingRequests()) }

	const sourceID = "9a1c7e52-0000-4000-8000-0000000000aa"

	create := func(name string) string {
		return confirmed(t, c, "created", "catalog", "knowledge", "create", "-f",
			writeFile(t, name+".yaml", "sourceId: "+sourceID+"\ndefinition:\n  name: "+name+"\n  type: text\n  content: synthetic\n"))
	}

	k1, k2 := create("runbook"), create("oncall")

	before := writes()
	for patch, exit := range map[string]int{
		"definition:\n  name: ONCALL\n": 6, // the server would answer 200 and keep two "oncall"
		"definition:\n  type: null\n":   2, // the server would store an entry without a type
	} {
		args := []string{"catalog", "knowledge", "update", k1, "-f", writeFile(t, "p.yaml", patch)}
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			if res := kt.RunClient(t, c, kt.Opts{}, append(args, extra...)...); res.Code != exit || writes() != before {
				t.Fatalf("%q %v: exit %d, writes %d; want %d and none", patch, extra, res.Code, writes()-before, exit)
			}
		}
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "knowledge", "get", k2); !strings.Contains(res.Out, `"oncall"`) {
		t.Fatalf("the other entry changed: %s", res.Out)
	}

	rename := []string{"catalog", "knowledge", "update", k1, "-f", writeFile(t, "r.yaml", "definition:\n  name: runbook-v2\n  content: v2\n")}
	if res := kt.RunClient(t, c, kt.Opts{}, rename...); res.Err != nil || kt.Doc(t, res.Out)["name"] != "runbook-v2" || writes() != before+1 {
		t.Fatalf("rename to a free name: %v %s, writes %d", res.Err, res.Out, writes()-before)
	}

	before = writes()
	if res := kt.RunClient(t, c, kt.Opts{}, rename...); kt.Doc(t, res.Out)["status"] != "unchanged" || writes() != before {
		t.Fatalf("rename rerun: %s, writes %d", res.Out, writes()-before)
	}

	for uri, code := range map[string]string{
		"http://127.0.0.1:8083/x":     "remote.uri.disallowed-host",
		"http://localhost/x":          "remote.uri.disallowed-host",
		"https://example.com/missing": "remote.content.not-found",
	} {
		args := []string{"catalog", "knowledge", "fetch-remote", "--uri", uri}
		res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...)

		if ce := clierr.Classify(res.Err); res.Code != 7 || ce.TechnicalCode != code || ce.Hint == "" {
			t.Fatalf("fetch-remote %s: exit %d, code %s, hint %q", uri, res.Code, ce.TechnicalCode, ce.Hint)
		}
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "knowledge", "fetch-remote", "--uri", "https://example.com/", "--confirm",
		kt.TokenClient(t, c, kt.Opts{}, "catalog", "knowledge", "fetch-remote", "--uri", "https://example.com/")); res.Err != nil ||
		kt.Doc(t, res.Out)["uri"] != "https://example.com/" {
		t.Fatalf("fetch-remote of a public root: %v %s", res.Err, res.Out)
	}

	for _, leaf := range []string{"model", "item"} {
		args := []string{"catalog", leaf, "delete", gammafake.WP5InUseModel}
		tok := kt.TokenClient(t, c, kt.Opts{}, args...)

		before = writes()
		res := kt.RunClient(t, c, kt.Opts{}, append(args, "--confirm", tok)...)

		if ce := clierr.Classify(res.Err); res.Code != 6 || ce.TechnicalCode != "model.in_use" || ce.Retryable() ||
			!strings.Contains(ce.Hint, "llm-proxy set") || writes() != before+1 {
			t.Fatalf("%s delete of a used model: exit %d, code %s, hint %q, writes %d", leaf, res.Code, ce.TechnicalCode, ce.Hint, writes()-before)
		}

		if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "model", "get", gammafake.WP5InUseModel); res.Err != nil {
			t.Fatalf("the used model is gone after a refused %s delete: %v", leaf, res.Err)
		}
	}
}
