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

package deployable_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/deployable"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/factory"
)

// The API Score routes exist for MCP proxies only: LLM and A2A proxies
// answer 404 on both. --dry-run refuses them before planning; a run that
// meets the 404 names the type instead of "not found".
func TestScoreRefusesNonMCPProxies(t *testing.T) {
	notFound := `{"message":"Proxy not found","http_status":404}`

	for _, typ := range []string{"LLM_PROXY", "A2A_PROXY"} {
		srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"`+typ+`"}`).Status("POST", depP+"/scoring/_evaluate", 404, notFound)

		r := aioptest.Run(t, srv, "deployable", "score", api, "--dry-run", "-o", "json")
		if r.Code != 2 || len(srv.Mutating()) != 0 || !strings.Contains(r.Stderr, "MCP proxies only") || !strings.Contains(r.Stderr, typ) {
			t.Errorf("%s dry run: exit %d, writes %v, stderr %s", typ, r.Code, srv.Mutating(), r.Stderr)
		}

		r = aioptest.Run(t, srv, "deployable", "score", api, "-o", "json")
		if r.Code != 2 || !strings.Contains(r.Stderr, "nothing was scored") {
			t.Errorf("%s run: exit %d, stderr %s", typ, r.Code, r.Stderr)
		}
	}

	// An MCP proxy plans; an unreadable type does not block the dry run.
	for _, srv := range []*aioptest.Server{
		aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`),
		aioptest.New().Status("GET", apiP, 500, `{"message":"x","http_status":500}`),
	} {
		if r := aioptest.Run(t, srv, "deployable", "score", api, "--dry-run", "-o", "json"); r.Code != 0 || len(srv.Mutating()) != 0 {
			t.Errorf("dry run: exit %d, stderr %s", r.Code, r.Stderr)
		}
	}

	// A 404 on an MCP proxy (or an unknown API) stays not found.
	srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`).Status("POST", depP+"/scoring/_evaluate", 404, notFound)
	if r := aioptest.Run(t, srv, "deployable", "score", api, "-o", "json"); r.Code != 5 {
		t.Errorf("MCP 404: exit %d", r.Code)
	}

	score, _, err := deployable.NewDeployableCmd(&factory.Factory{}).Find([]string{"score"})
	if err != nil {
		t.Fatal(err)
	}

	long := score.Long
	for _, want := range []string{"Only MCP proxies", "scoring_unavailable", "exit 7"} {
		if !strings.Contains(long, want) {
			t.Errorf("score --help lacks %q", want)
		}
	}
}
