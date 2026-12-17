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
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// The RO tree audit (07 §11 item 2): ExcludeFromRO leaves are absent from
// gctl-ro, and every ai read leaf, run black-box against the fake, either
// reads with GET (plus a POST on the read-only allow-list, N-6) only, or (a
// POST read without SEC-S2 evidence, ✅ᴾ) exits 4; no read leaf in gctl-ro
// may call a deny-listed GET route.

var roBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gctl-ro-tree-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	roBin = filepath.Join(dir, "gctl-ro")

	build := exec.CommandContext(context.Background(), "go", "build", "-o", roBin, ".")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr

	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build gctl-ro:", err)
		os.Exit(1)
	}

	code := m.Run()

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type leafInfo struct {
	Path  string `json:"path"`
	Args  string `json:"args"`
	Tier  string `json:"tier"`
	Stub  bool   `json:"stub"`
	Flags []struct {
		Name     string   `json:"name"`
		Type     string   `json:"type"`
		Required bool     `json:"required"`
		Enum     []string `json:"enum"`
	} `json:"flags"`
}

type result struct {
	stdout, stderr string
	code           int
}

func runRO(t *testing.T, env []string, args ...string) result {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c := exec.CommandContext(ctx, roBin, args...)
	c.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, env...)

	var out, errb bytes.Buffer

	c.Stdout, c.Stderr = &out, &errb

	res := result{}

	err := c.Run()

	var exitErr *exec.ExitError

	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.code = exitErr.ExitCode()
	default:
		t.Fatalf("run gctl-ro: %v", err)
	}

	res.stdout, res.stderr = out.String(), errb.String()

	return res
}

func roLeaves(t *testing.T, includeHidden bool) []leafInfo {
	t.Helper()

	args := []string{"commands", "--json"}
	if includeHidden {
		args = append(args, "--include-hidden")
	}

	res := runRO(t, nil, args...)
	if res.code != 0 {
		t.Fatalf("gctl-ro commands: exit %d", res.code)
	}

	var leaves []leafInfo
	if err := json.Unmarshal([]byte(res.stdout), &leaves); err != nil {
		t.Fatal(err)
	}

	return leaves
}

// excludedFromRO walks the full gctl tree for leaves marked ExcludeFromRO.
func excludedFromRO() []string {
	var out []string

	var walk func(c *cobra.Command)

	walk = func(c *cobra.Command) {
		for _, child := range c.Commands() {
			if child.HasSubCommands() {
				walk(child)

				continue
			}

			if cmdmeta.IsExcludedFromRO(child) {
				out = append(out, strings.TrimPrefix(child.CommandPath(), "gctl "))
			}
		}
	}

	walk(cmd.NewRootCmd("test"))
	sort.Strings(out)

	return out
}

// proxyExportGroups are the ai groups whose export leaf reads
// GET {AIM}/…/{id}/_export. 07 §11 denies every AIM _export GET in gctl-ro
// (rule aim-export) while 07 §5/§8/§9 listed these leaves as R and in gctl-ro;
// the decision (amendments, N-7) keeps the deny rule and marks the four leaves
// ExcludeFromRO: a proxy export carries upstream credentials, so redaction
// would be the only guard.
var proxyExportGroups = []string{"mcp-proxy", "mcp-server", "llm-proxy", "a2a-proxy"}

// TestExcludeFromROLeavesAreAbsent: the bulk-export read leaves (07 P1b-10)
// and the proxy/catalog exports (N-7) carry the marker in gctl, and neither
// the gctl-ro tree nor gctl-ro commands --json --include-hidden has them.
func TestExcludeFromROLeavesAreAbsent(t *testing.T) {
	excluded := excludedFromRO()

	wants := []string{"ai subscription export", "ai approval export", "ai workspace spend-export", "ai esm message browse", "ai authz check"}
	for _, g := range proxyExportGroups {
		wants = append(wants, "ai "+g+" export")
	}

	for _, want := range wants {
		found := false

		for _, p := range excluded {
			found = found || p == want
		}

		if !found {
			t.Errorf("%s lost its ExcludeFromRO marker (07 P1b-10)", want)
		}
	}

	ro := cmd.NewRootCmdRO("test")
	listed := map[string]bool{}

	for _, l := range roLeaves(t, true) {
		listed[l.Path] = true
	}

	if len(listed) < 50 {
		t.Fatalf("gctl-ro commands lists only %d leaves; the audit would be vacuous", len(listed))
	}

	for _, p := range excluded {
		if listed[p] {
			t.Errorf("%s is ExcludeFromRO but gctl-ro commands --json lists it", p)
		}

		if found, _, err := ro.Find(strings.Fields(p)); err == nil && found.CommandPath() == "gctl-ro "+p {
			t.Errorf("%s is ExcludeFromRO but the gctl-ro tree has it", p)
		}
	}
}

// TestProxyExportsStayReadInGctl: the N-7 decision removes the four proxy
// exports from gctl-ro only. In gctl they are still R leaves; their route is
// one the aim-export rule denies, so in gctl-ro they could only exit 4.
func TestProxyExportsStayReadInGctl(t *testing.T) {
	root := cmd.NewRootCmd("test")
	aim := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	routes := map[string]string{
		"mcp-proxy":  aim + "/mcp-proxies/x/_export",
		"mcp-server": aim + "/catalog/mcp-servers/x/_export",
		"llm-proxy":  aim + "/llm-proxies/x/_export",
		"a2a-proxy":  aim + "/a2a-proxies/x/_export",
	}

	for _, g := range proxyExportGroups {
		leaf, _, err := root.Find([]string{"ai", g, "export"})
		if err != nil || leaf.CommandPath() != "gctl ai "+g+" export" {
			t.Errorf("gctl ai %s export: not in the gctl tree (%v)", g, err)

			continue
		}

		if tier := cmdmeta.Tier(leaf); tier != cmdmeta.TierRead {
			t.Errorf("gctl ai %s export: tier %q, want R", g, tier)
		}

		if !cmdmeta.IsExcludedFromRO(leaf) {
			t.Errorf("gctl ai %s export: lost its ExcludeFromRO marker (N-7)", g)
		}

		if rule := client.DeniedBy(routes[g]); rule != "aim-export" {
			t.Errorf("%s: deny rule %q, want aim-export", routes[g], rule)
		}
	}
}

// leafArgs fills the positional placeholders and required flags of a leaf
// with harmless values, and asks for JSON output.
func leafArgs(l leafInfo) []string {
	args := strings.Fields(l.Path)

	for _, a := range strings.Fields(l.Args) {
		if strings.HasPrefix(a, "<") || strings.HasPrefix(a, "[<") {
			args = append(args, "x")
		}
	}

	for _, f := range l.Flags {
		if !f.Required {
			continue
		}

		switch {
		case len(f.Enum) > 0:
			args = append(args, "--"+f.Name, f.Enum[0])
		case f.Type == "bool":
			args = append(args, "--"+f.Name)
		default:
			args = append(args, "--"+f.Name, "x")
		}
	}

	return append(append(args, leafExtraArgs[l.Path]...), "-o", "json")
}

// leafExtraArgs are optional flags a leaf needs to run quickly against the
// fake: ai explain polls for 15 s by default when an id is not indexed.
var leafExtraArgs = map[string][]string{"ai explain": {"--wait", "0s"}}

// roPostGuard judges a forwarded POST with the shipped allow-list.
var roPostGuard = client.NewReadOnlyGuard(nil, client.ROPostAllowList)

// auditRun judges one black-box run of an RO leaf. It returns the problems
// found: a forwarded write, a deny-listed GET that reached the server, a
// deny-listed GET the leaf tried (blocked by the guard), or a POST read that
// did not exit 4.
func auditRun(path string, res result, requests []gammafake.Request) []string {
	var problems []string

	for _, r := range requests {
		if r.Method != http.MethodGet && (r.Method != http.MethodPost || !roPostGuard.PostAllowed(r.Path)) {
			problems = append(problems, fmt.Sprintf("%s: forwarded %s %s (RO-6)", path, r.Method, r.Path))
		}

		if r.Method == http.MethodGet && client.GetDenied(r.Path) {
			problems = append(problems, fmt.Sprintf("%s: deny-listed GET %s reached the server", path, r.Path))
		}
	}

	switch {
	case strings.Contains(res.stderr, "read-only guard: GET"):
		problems = append(problems, fmt.Sprintf("%s: an R leaf in gctl-ro calls a deny-listed GET route (07 §11)", path))
	case strings.Contains(res.stderr, "read-only guard: POST") && res.code != 4:
		problems = append(problems, fmt.Sprintf("%s: POST read blocked by the guard but exit %d, want 4", path, res.code))
	case strings.Contains(res.stderr, "read-only guard") && res.code != 4:
		problems = append(problems, fmt.Sprintf("%s: blocked by the guard but exit %d, want 4", path, res.code))
	}

	return problems
}

// TestEveryROAILeafReadsOrExits4 runs every implemented ai read leaf of
// gctl-ro against the fake (stubs are skipped: they make no call).
func TestEveryROAILeafReadsOrExits4(t *testing.T) {
	fake := gammafake.New(t)
	env := []string{"GCTL_APIM_URL=" + fake.URL, "GCTL_APIM_TOKEN=" + fake.Token}

	ran := 0

	for _, l := range roLeaves(t, true) {
		if !strings.HasPrefix(l.Path, "ai ") || l.Stub {
			continue
		}

		if l.Tier != cmdmeta.TierRead {
			t.Errorf("%s: tier %q in gctl-ro (RO-1)", l.Path, l.Tier)
		}

		before := len(fake.Requests())
		res := runRO(t, env, leafArgs(l)...)
		ran++

		for _, p := range auditRun(l.Path, res, fake.Requests()[before:]) {
			t.Error(p)
		}
	}

	if ran == 0 {
		t.Fatal("no implemented ai read leaf ran; ai version at least must")
	}

	t.Logf("audited %d implemented ai read leaves", ran)
}

// TestAuditRunBites: the judge flags each failure class (so the black-box
// audit cannot pass vacuously as leaves land).
func TestAuditRunBites(t *testing.T) {
	aim := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	authz := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz"

	cases := []struct {
		name     string
		res      result
		requests []gammafake.Request
		bad      bool
	}{
		{"clean read", result{code: 0}, []gammafake.Request{{Method: http.MethodGet, Path: aim + "/mcp-proxies"}}, false},
		{"POST read exits 4", result{code: 4, stderr: `"message": "blocked by the read-only guard: POST requests are not allowed by gctl-ro"`}, nil, false},
		{"POST read exits 0", result{code: 0, stderr: "blocked by the read-only guard: POST requests"}, nil, true},
		{"POST read exits 1", result{code: 1, stderr: "blocked by the read-only guard: POST requests"}, nil, true},
		{"deny-listed GET tried", result{code: 4, stderr: "blocked by the read-only guard: GET requests"}, nil, true},
		{"deny-listed GET forwarded", result{code: 0}, []gammafake.Request{{Method: http.MethodGet, Path: aim + "/approvals/_export"}}, true},
		{"write forwarded", result{code: 0}, []gammafake.Request{{Method: http.MethodPut, Path: aim + "/mcp-proxies/x"}}, true},
		{"allow-listed POST forwarded", result{code: 0}, []gammafake.Request{{Method: http.MethodPost, Path: aim + "/catalog/agents/_parseCard"}}, false},
		{"evaluate POST forwarded", result{code: 0}, []gammafake.Request{{Method: http.MethodPost, Path: authz + "/evaluate"}}, true},
		{"create POST forwarded", result{code: 0}, []gammafake.Request{{Method: http.MethodPost, Path: aim + "/catalog/agents"}}, true},
		{"PUT on an allow-listed path", result{code: 0}, []gammafake.Request{{Method: http.MethodPut, Path: authz + "/policies/validate"}}, true},
	}

	for _, c := range cases {
		if got := len(auditRun("ai x", c.res, c.requests)) > 0; got != c.bad {
			t.Errorf("%s: flagged=%v, want %v", c.name, got, c.bad)
		}
	}
}

// TestROExplainReadsThroughTheGuard (B1 AC7): gctl-ro has ai explain, and
// its two log searches (POSTs on the read-only allow-list) and the decision
// re-read reach the fake; the explanation is printed.
func TestROExplainReadsThroughTheGuard(t *testing.T) {
	fake := gammafake.New(t)
	env := []string{"GCTL_APIM_URL=" + fake.URL, "GCTL_APIM_TOKEN=" + fake.Token}

	res := runRO(t, env, "ai", "explain", gammafake.ExplainTxForbid, "-o", "json")
	if res.code != 0 {
		t.Fatalf("gctl-ro ai explain: exit %d: %s", res.code, res.stderr)
	}

	var out struct {
		Authz struct {
			Decisions []struct {
				Decision string `json:"decision"`
			} `json:"decisions"`
		} `json:"authz"`
		Next []string `json:"next"`
	}

	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil || len(out.Authz.Decisions) != 1 ||
		out.Authz.Decisions[0].Decision != "FORBID" || !strings.HasPrefix(out.Next[0], "gctl-ro ") {
		t.Fatalf("gctl-ro ai explain printed %s (%v)", res.stdout, err)
	}

	posts := 0

	for _, r := range fake.Requests() {
		switch {
		case r.Method == http.MethodPost && roPostGuard.PostAllowed(r.Path):
			posts++
		case r.Method != http.MethodGet:
			t.Errorf("forwarded %s %s", r.Method, r.Path)
		}
	}

	if posts != 2 {
		t.Fatalf("%d allow-listed POSTs, want the two searches", posts)
	}
}

// TestROLoginMintingIsUsage is 06 §7.10 black-box: gctl-ro login am --user
// exits 2.
func TestROLoginMintingIsUsage(t *testing.T) {
	res := runRO(t, nil, "login", "am", "--url", "http://localhost:1", "--user", "admin", "--password-stdin")
	if res.code != 2 {
		t.Fatalf("gctl-ro login am --user: exit %d, want 2", res.code)
	}
}
