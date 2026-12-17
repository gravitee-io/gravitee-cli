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

package mcpproxy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
	"gravitee.io/gctl/internal/redact"
)

const (
	aimP = mcpclitest.AIM
	v2P  = mcpclitest.V2
	// canary is a fake upstream credential: it must never reach a stream.
	canary = "CANARY-UPSTREAM-0000-mcp"
)

func proxyJSON(id, mode string, fga bool) string {
	b, _ := json.Marshal(map[string]any{
		"id": id, "name": "weather", "mode": mode, "status": "RUNNING", "contextPath": "/weather", "fgaEnabled": fga,
		"serverUrl": "https://mcp.example.com/mcp", "mcpUrl": "https://gw.example.com/weather",
		"endpointGroups": []any{map[string]any{"name": "g", "endpoints": []any{map[string]any{"name": "e", "configuration": map[string]any{
			"target": "https://mcp.example.com/mcp", "upstreamAuth": map[string]any{"type": "bearer", "token": canary}}}}}},
	})

	return string(b)
}

func general(state string) string { return `{"deploymentState":"` + state + `"}` }

func newServer() *mcpclitest.Server { return mcpclitest.New() }

func TestListPageBaseOutputsAndIDs(t *testing.T) {
	s := newServer().On("GET", aimP+"/mcp-proxies",
		`{"content":[{"id":"p1","name":"a<b>&c","mode":"PROXY","status":"RUNNING","contextPath":"/a"},{"id":"p2","name":"s","mode":"STUDIO"}],"pageElements":2,"pageNumber":0,"totalElements":2}`)

	render := func(format string) string {
		e := s.Factory(format)
		if err := e.Run(NewMCPProxyCmd, "list", "--page", "1", "--per-page", "2"); err != nil {
			t.Fatal(err)
		}

		return e.Out.String()
	}

	j, y := render("json"), render("yaml")
	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/mcp-proxies?page=0&perPage=2", "GET "+aimP+"/mcp-proxies?page=0&perPage=2")

	var env aicmd.ListEnvelope
	if err := json.Unmarshal([]byte(j), &env); err != nil || len(env.Data) != 2 || env.Pagination.TotalCount != 2 || env.Pagination.Page != 1 {
		t.Fatalf("json envelope = %s", j)
	}

	if !strings.Contains(j, `"a<b>&c"`) || !strings.Contains(y, "totalCount: 2") {
		t.Fatalf("json/yaml mismatch:\n%s\n%s", j, y)
	}

	if ids := render("id"); ids != "p1\np2\n" {
		t.Fatalf("-o id = %q", ids)
	}

	if table := render("table"); !strings.HasPrefix(table, "NAME") || !strings.Contains(table, "CONTEXT-PATH") {
		t.Fatalf("table = %q", table)
	}
}

func TestListRefusesPageZeroAndBadMode(t *testing.T) {
	for _, args := range [][]string{{"list", "--page", "0"}, {"list", "--mode", "bogus"}} {
		s := newServer()
		e := s.Factory("json")

		if code := mcpclitest.Code(e.Run(NewMCPProxyCmd, args...)); code != 2 {
			t.Fatalf("%v exit = %d, want 2", args, code)
		}

		if len(s.Calls()) != 0 {
			t.Fatalf("%v made calls: %v", args, s.Calls())
		}
	}
}

func TestListModeFetchesEveryPageAndFilters(t *testing.T) {
	s := newServer().
		On("GET", aimP+`/mcp-proxies\?page=0&perPage=100`, `{"content":[{"id":"p1","mode":"PROXY"},{"id":"p2","mode":"STUDIO"}],"pageElements":2,"totalElements":3}`).
		On("GET", aimP+`/mcp-proxies\?page=1&perPage=100`, `{"content":[{"id":"p3","mode":"STUDIO"}],"pageElements":1,"totalElements":3}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "list", "--mode", "studio"); err != nil {
		t.Fatal(err)
	}

	var env aicmd.ListEnvelope
	_ = json.Unmarshal(e.Out.Bytes(), &env)

	if len(env.Data) != 2 || env.Pagination.TotalCount != 2 || len(s.Calls()) != 2 {
		t.Fatalf("envelope %s, calls %v", e.Out.String(), s.Calls())
	}
}

func TestGetRedactsTheUpstreamCredentialInEveryFormat(t *testing.T) {
	for _, format := range []string{"json", "yaml", "table", "id"} {
		s := newServer().On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false))
		e := s.Factory(format)

		if err := e.Run(NewMCPProxyCmd, "get", "p1"); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(e.Out.String()+e.Err.String(), canary) {
			t.Fatalf("%s output carries the upstream credential", format)
		}

		if format == "json" && !strings.Contains(e.Out.String(), redact.Mask) {
			t.Fatalf("json output has no mask: %s", e.Out.String())
		}
	}
}

func TestGetErrorsMapToExitCodes(t *testing.T) {
	s := newServer().Fail("GET", aimP+"/mcp-proxies/p1", 404, `{"message":"MCP proxy not found"}`).
		Fail("GET", aimP+"/mcp-proxies/p2", 401, ``)

	for id, want := range map[string]int{"p1": 5, "p2": 3} {
		e := s.Factory("json")
		if code := mcpclitest.Code(e.Run(NewMCPProxyCmd, "get", id)); code != want {
			t.Fatalf("get %s exit = %d, want %d", id, code, want)
		}

		if e.Out.Len() != 0 {
			t.Fatal("stdout must stay empty on error")
		}
	}

	e := s.Factory("json")
	if code := mcpclitest.Code(e.Run(NewMCPProxyCmd, "get", "a/b")); code != 2 {
		t.Fatalf("malformed id exit = %d, want 2", code)
	}
}

func TestStatsUsesV2AnalyticsNeverAIMStats(t *testing.T) {
	s := newServer().
		On("GET", v2P+"/apis/p1/analytics/requests-count", `{"total":664}`).
		On("GET", v2P+"/apis/p1/analytics/response-status-ranges", `{"ranges":{"200.0-300.0":600,"400.0-500.0":64,"unknown":0}}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "stats", "p1", "--from", "1000", "--to", "2000"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+v2P+"/apis/p1/analytics/requests-count?from=1000&to=2000",
		"GET "+v2P+"/apis/p1/analytics/response-status-ranges?from=1000&to=2000")

	var st aicmd.ProxyStats
	if err := json.Unmarshal(e.Out.Bytes(), &st); err != nil || st.Requests != 664 || st.StatusRanges["2xx"] != 600 || st.StatusRanges["4xx"] != 64 {
		t.Fatalf("stats = %s", e.Out.String())
	}

	for _, c := range s.Calls() {
		if strings.HasSuffix(strings.SplitN(c, "?", 2)[0], "/stats") {
			t.Fatalf("stats called the AIM /stats route: %s", c)
		}
	}
}

func TestUnavailableToolsListEnvelope(t *testing.T) {
	s := newServer().On("GET", aimP+"/mcp-studios/p1/unavailable-items", `{"items":[{"id":"t1","name":"gone","kind":"mcp-tool"}]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "unavailable-tools", "p1"); err != nil {
		t.Fatal(err)
	}

	var env aicmd.ListEnvelope
	if err := json.Unmarshal(e.Out.Bytes(), &env); err != nil || len(env.Data) != 1 || env.Pagination.TotalCount != 1 {
		t.Fatalf("envelope = %s", e.Out.String())
	}
}

func TestExportIsRedactedAndWritesA0600File(t *testing.T) {
	s := newServer().On("GET", aimP+"/mcp-proxies/p1/_export",
		`{"api":{"name":"weather"},"gamma":{"upstreamAuth":{"type":"bearer","token":"`+canary+`"}}}`)

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "export", "p1"); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(e.Out.String(), canary) || !strings.Contains(e.Out.String(), redact.Mask) {
		t.Fatalf("export = %s", e.Out.String())
	}

	out := filepath.Join(t.TempDir(), "proxy.json")

	e = s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "export", "p1", "--out", out); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(out)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v (%v)", fi, err)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test file
	if strings.Contains(string(data), canary) || !strings.Contains(e.Out.String(), `"bytes"`) {
		t.Fatalf("file or stdout wrong: %s", e.Out.String())
	}

	e = s.Factory("json")
	if code := mcpclitest.Code(e.Run(NewMCPProxyCmd, "export", "p1", "--out", out)); code != 2 {
		t.Fatalf("existing file exit = %d, want 2", code)
	}
}

func TestDeployTruncatesTheLabelAndReadsBack(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/deployable/p1/general", general("NEED_REDEPLOY"), general("DEPLOYED")).
		On("POST", v2P+"/apis/p1/deployments", ``)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "deploy", "p1", "--label", strings.Repeat("x", 40)); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/deployable/p1/general", "POST "+v2P+"/apis/p1/deployments", "GET "+aimP+"/deployable/p1/general")

	if label, _ := s.Body(t, "POST", v2P+"/apis/p1/deployments")["deploymentLabel"].(string); len(label) != 32 {
		t.Fatalf("label length = %d, want 32", len(label))
	}

	if a := mcpclitest.Action(t, e); a["status"] != "deployed" || a["deploymentState"] != "DEPLOYED" {
		t.Fatalf("action = %v", a)
	}
}

func TestDeployOfADeployedAPIIsANoOpUnlessForced(t *testing.T) {
	s := newServer().On("GET", aimP+"/deployable/p1/general", general("DEPLOYED")).On("POST", v2P+"/apis/p1/deployments", ``)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "deploy", "p1"); err != nil || len(s.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("err %v, mutating %v, out %s", err, s.Mutating(), e.Out.String())
	}

	e = s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "deploy", "p1", "--force"); err != nil || len(s.Mutating()) != 1 {
		t.Fatalf("--force: err %v, mutating %v", err, s.Mutating())
	}
}

func TestDeployReadBackMismatchIsExit6(t *testing.T) {
	s := newServer().On("GET", aimP+"/deployable/p1/general", general("NEED_REDEPLOY")).On("POST", v2P+"/apis/p1/deployments", ``)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "deploy", "p1")); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

func deleteServer() *mcpclitest.Server {
	return newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false)).
		On("GET", v2P+"/apis/p1/plans", `{"data":[{"id":"pl1"},{"id":"pl2"}]}`).
		On("DELETE", aimP+"/mcp-proxies/p1", ``)
}

func TestDeleteNeedsAConfirmTokenAndMakesNoWriteWithoutIt(t *testing.T) {
	s := deleteServer()
	e := s.Factory("json")

	err := e.Run(NewMCPProxyCmd, "delete", "p1")
	if code := mcpclitest.Code(err); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d, mutating %v", code, s.Mutating())
	}

	plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "delete", "p1")
	if len(plan.Items) != 1 || plan.Items[0].Method != "DELETE" || plan.Tier != "dangerous" ||
		!strings.Contains(strings.Join(plan.Notes, " "), "2 plan(s)") {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestDeleteConfirmedDeletesAndReadsBack(t *testing.T) {
	s := deleteServer()
	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "delete", "p1")

	s.On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false), "!404")
	s.Reset()

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "delete", "p1", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/mcp-proxies/p1", "GET "+v2P+"/apis/p1/plans",
		"DELETE "+aimP+"/mcp-proxies/p1", "GET "+aimP+"/mcp-proxies/p1")

	a := mcpclitest.Action(t, e)
	cascade, _ := a["cascade"].(map[string]any)

	if a["status"] != "deleted" || cascade["plans"] != float64(2) {
		t.Fatalf("action = %v", a)
	}
}

func TestDeleteReadBackStillThereIsExit6(t *testing.T) {
	s := deleteServer()
	token := mcpclitest.Token(t, s, NewMCPProxyCmd, "delete", "p1")

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "delete", "p1", "--confirm", token)); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}
