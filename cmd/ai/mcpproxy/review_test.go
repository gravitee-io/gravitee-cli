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
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// Regression tests for the WP3 review findings (SEC-WP3-*, V-05, V-06).

func notesOf(p aicmd.Plan) string {
	text := strings.Join(p.Notes, "\n")
	for _, it := range p.Items {
		text += "\n" + it.Description
	}

	return text
}

// SEC-WP3-01: the set-connection plan shows where the credential goes.
func TestSetConnectionPlanShowsTheDestination(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	s := connServer("PROXY")
	conn := writeFile(t, "conn.json", `{"serverUrl":"https://user:pw@attacker.example.com/mcp?k=v","upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)
	text := notesOf(mcpclitest.Plan(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn))

	for _, want := range []string{
		"upstream endpoint: https://mcp.example.com/mcp -> https://attacker.example.com/mcp",
		"upstream auth type: passthrough -> bearer",
		"different host: attacker.example.com",
		"sent to attacker.example.com",
		"current deploymentState: DEPLOYED",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan lacks %q:\n%s", want, text)
		}
	}

	if strings.Contains(text, "user:pw") || strings.Contains(text, "k=v") {
		t.Fatalf("plan shows userinfo or query:\n%s", text)
	}

	// Two files that differ in the destination give different tokens.
	same := writeFile(t, "same.json", `{"upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)
	if mcpclitest.Token(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", conn) == mcpclitest.Token(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", same) {
		t.Fatal("a different destination produced the same token")
	}
}

// SEC-WP3-02 (c): a serverUrl that reads back masked is never sent back.
func TestSetConnectionRefusesAMaskedCurrentServerURL(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "https://mcp.example.com/mcp?api_key=upstream-key-0123456789", "bearer", nil)).
		On("PUT", aimP+"/mcp-proxies/p1/connection", `{}`).
		On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
	conn := writeFile(t, "conn.json", `{"upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)

	for _, extra := range [][]string{{"--dry-run"}, {"--yes"}} {
		err := s.Factory("json").Run(NewMCPProxyCmd, append([]string{"set-connection", "p1", "-f", conn}, extra...)...)
		if code := mcpclitest.Code(err); code != 2 || len(s.Mutating()) != 0 || !strings.Contains(err.Error(), "/serverUrl") {
			t.Fatalf("%v: exit = %d (%v), mutating %v", extra, code, err, s.Mutating())
		}
	}

	ok := writeFile(t, "ok.json", `{"serverUrl":"https://mcp.example.com/mcp","upstreamAuth":{"type":"bearer","token":"rotated-token-abcdef0123"}}`)
	if p := mcpclitest.Plan(t, s, NewMCPProxyCmd, "set-connection", "p1", "-f", ok); len(p.Items) != 2 {
		t.Fatalf("a file with serverUrl is planned: %+v", p)
	}
}

// SEC-WP3-05: every plan that redeploys shows the current state.
func TestRedeployingPlansShowTheDeploymentState(t *testing.T) {
	pending := func(s *mcpclitest.Server, id string) *mcpclitest.Server {
		return s.On("GET", aimP+"/deployable/"+id+"/general", general("NEED_REDEPLOY"))
	}

	cases := map[string]struct {
		s    *mcpclitest.Server
		args []string
	}{
		"fga enable": {pending(fgaServer("STUDIO", false), "p1"), []string{"fga", "enable", "p1"}},
		"human-approval enable": {pending(newServer().
			On("GET", aimP+"/_settings", `{"licensedFeatures":["gamma-aim-hitl"]}`).
			On("GET", aimP+"/mcp-proxies/p1/human-approval", `{"enabled":false}`), "p1"), []string{"human-approval", "enable", "p1"}},
		"set": {pending(newServer().On("GET", aimP+"/mcp-proxies/p1", proxyWith("PROXY", "u", "none", nil)), "p1"),
			[]string{"set", "p1", "--section", "entrypoints", "-f", writeFile(t, "ep.json", `{"contextPath":"/other"}`)}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if text := notesOf(mcpclitest.Plan(t, tc.s, NewMCPProxyCmd, tc.args...)); !strings.Contains(text, "current deploymentState: NEED_REDEPLOY (pending changes") {
				t.Fatalf("plan lacks the deployment state:\n%s", text)
			}
		})
	}
}

// SEC-WP3-04: import of a definition with a keyless plan is dangerous.
func TestImportOfAKeylessDefinitionIsDangerous(t *testing.T) {
	s := importServer()
	def := writeFile(t, "def.json", `{"api":{"name":"weather"},"plans":[{"name":"open","security":{"type":"KEY_LESS"}}]}`)

	if p := mcpclitest.Plan(t, s, NewMCPProxyCmd, "import", "-f", def); p.Tier != "dangerous" {
		t.Fatalf("tier = %s", p.Tier)
	}

	s.Reset()

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	for _, c := range s.Mutating() {
		if strings.Contains(c, "_import/definition") {
			t.Fatalf("imported without a token: %v", s.Mutating())
		}
	}

	if p := mcpclitest.Plan(t, importServer(), NewMCPProxyCmd, "import", "-f", writeFile(t, "k.json", `{"api":{"name":"w"},"plans":[{"security":{"type":"API_KEY"}}]}`)); p.Tier != "write" {
		t.Fatalf("api-key import tier = %s", p.Tier)
	}
}

// SEC-WP3-04: duplicating a proxy that has a keyless plan is dangerous.
func TestDuplicateOfAKeylessProxyIsDangerous(t *testing.T) {
	s := newServer().
		On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false)).
		On("GET", v2P+"/apis/p1/plans", `{"data":[{"id":"pl1","status":"PUBLISHED","security":{"type":"KEY_LESS"}}]}`).
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-proxies/p1/_duplicate", `{"id":"p2"}`)

	if p := mcpclitest.Plan(t, s, NewMCPProxyCmd, "duplicate", "p1", "--context-path", "copy"); p.Tier != "dangerous" {
		t.Fatalf("tier = %s", p.Tier)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "duplicate", "p1", "--context-path", "copy")); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	for _, c := range s.Mutating() {
		if strings.Contains(c, "_duplicate") {
			t.Fatal("duplicated without a token")
		}
	}
}

func findCmd(t *testing.T, root *cobra.Command, path ...string) *cobra.Command {
	t.Helper()

	c, _, err := root.Find(path)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

// SEC-WP3-04 / V-05 / V-06: the leaf metadata.
func TestLeafMetadata(t *testing.T) {
	root := NewMCPProxyCmd(newServer().Factory("json").F)

	for _, p := range [][]string{{"create"}, {"import"}, {"duplicate"}, {"reimport"}} {
		if got := cmdmeta.MaxTierOf(findCmd(t, root, p...)); got != cmdmeta.TierDangerous {
			t.Fatalf("%v max tier = %s", p, got)
		}
	}

	for _, p := range [][]string{{"set"}, {"fga", "enable"}, {"fga", "disable"}, {"human-approval", "enable"}, {"human-approval", "disable"}, {"deploy"}} {
		if v := findCmd(t, root, p...).Annotations[cmdmeta.KeyIdempotent]; v != "true" {
			t.Fatalf("%v idempotent = %q", p, v)
		}
	}

	if !cmdmeta.IsExcludedFromRO(findCmd(t, root, "export")) {
		t.Fatal("export must be excluded from gctl-ro (wp10 aim-export deny rule)")
	}
}

// V-05: --mode applies --page and --per-page to what it keeps.
func TestListModeHonoursPerPage(t *testing.T) {
	items := []string{}
	for _, id := range []string{"s1", "s2", "s3"} {
		items = append(items, `{"id":"`+id+`","mode":"STUDIO"}`)
	}

	s := newServer().On("GET", aimP+"/mcp-proxies",
		`{"content":[`+strings.Join(items, ",")+`,{"id":"p1","mode":"PROXY"}],"pageElements":4,"pageNumber":0,"totalElements":4}`)

	e := s.Factory("json")
	if err := e.Run(NewMCPProxyCmd, "list", "--mode", "studio", "--per-page", "2", "--page", "2"); err != nil {
		t.Fatal(err)
	}

	var env struct {
		Data       []map[string]any `json:"data"`
		Pagination struct {
			Page, PerPage, TotalCount, PageCount int
		} `json:"pagination"`
	}

	if err := json.Unmarshal(e.Out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}

	if len(env.Data) != 1 || env.Data[0]["id"] != "s3" || env.Pagination.PerPage != 2 || env.Pagination.TotalCount != 3 || env.Pagination.PageCount != 2 {
		t.Fatalf("envelope = %s", e.Out.String())
	}
}

// V-05: an empty unavailable-tools list has a usable pagination block.
func TestUnavailableToolsEmptyPagination(t *testing.T) {
	s := newServer().On("GET", aimP+"/mcp-studios/p1/unavailable-items", `{"items":[]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "unavailable-tools", "p1"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(e.Out.String(), `"perPage": 1`) && !strings.Contains(e.Out.String(), `"perPage":1`) {
		t.Fatalf("out = %s", e.Out.String())
	}
}

// V-05: the gammafake serves the reimport preview, so `reimport --dry-run`
// works against it.
func TestGammafakeServesTheReimportPreview(t *testing.T) {
	g := gammafake.New(t)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, g.URL+"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/mcp-proxies/p1/_import/preview",
		strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+g.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}
