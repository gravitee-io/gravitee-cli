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

package ai

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

func newFactory(c client.GraviteeClient, ro bool) *factory.Factory {
	return &factory.Factory{
		Resolved:       &config.ResolvedContext{Name: "test", URL: "https://apim.example.com", Token: "t", Org: "DEFAULT", Env: "DEFAULT"},
		Client:         c,
		IOStreams:      factory.IOStreams{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, In: &bytes.Buffer{}},
		OutputFormat:   "json",
		ReadOnly:       ro,
		Version:        "test",
		InjectedClient: true,
	}
}

// trees returns the rw and RO ai subtrees, each under a root that carries the
// house persistent flags.
func trees() (rw, ro *cobra.Command) {
	mk := func(ai *cobra.Command) *cobra.Command {
		root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
		root.PersistentFlags().String("context", "", "")
		root.PersistentFlags().String("org", "", "")
		root.PersistentFlags().String("env", "", "")
		root.PersistentFlags().Bool("debug", false, "")
		root.AddCommand(ai)

		return ai
	}

	return mk(NewAICmd(newFactory(nil, false))), mk(NewAICmdRO(newFactory(nil, true)))
}

func groups(root *cobra.Command) []*cobra.Command {
	out := []*cobra.Command{root}

	for _, c := range root.Commands() {
		if c.HasSubCommands() {
			out = append(out, groups(c)...)
		}
	}

	return out
}

// Phase-1 tree size (07 §17, measured at WP0 close): the 61 WP0 leaves plus
// 391 Phase-1b leaves (07 counts 392; its `export --from-console` row is a
// flag on the existing export leaf). The tolerance lets owners merge or split
// a few leaves without editing this file; the planner re-pins at I3.
const (
	phase1Leaves    = 452
	phase1Tolerance = 5
)

func TestEveryLeafHasTierAndMaxTier(t *testing.T) {
	rw, ro := trees()

	for _, tree := range []*cobra.Command{rw, ro} {
		for _, leaf := range cmdmeta.Leaves(tree) {
			tier, maxTier := cmdmeta.Tier(leaf), leaf.Annotations[cmdmeta.KeyMaxTier]
			if tier == "" || maxTier == "" || cmdmeta.TierRank(tier) > 2 || cmdmeta.TierRank(maxTier) < cmdmeta.TierRank(tier) {
				t.Errorf("%s: tier=%q max-tier=%q", leaf.CommandPath(), tier, maxTier)
			}
		}
	}

	if n := len(cmdmeta.Leaves(rw)); n < phase1Leaves-phase1Tolerance || n > phase1Leaves+phase1Tolerance {
		t.Errorf("ai has %d leaves, want %d±%d (07 §17)", n, phase1Leaves, phase1Tolerance)
	}
}

// TestPhase1TierCounts checks the tier split of the Phase-1 tree (07 §17 and
// §2, measured at WP0 close: base 205 R / 151 W / 96 D, max 205 R / 134 W /
// 113 D) within the same tolerance, so a mass mis-tiering fails while an
// owner's small, reviewed change does not. Per-group goldens pin each leaf.
func TestPhase1TierCounts(t *testing.T) {
	rw, _ := trees()

	base, maxTiers := map[string]int{}, map[string]int{}
	for _, leaf := range cmdmeta.Leaves(rw) {
		base[cmdmeta.Tier(leaf)]++
		maxTiers[cmdmeta.MaxTierOf(leaf)]++
	}

	within := func(got, want int) bool { return got >= want-phase1Tolerance && got <= want+phase1Tolerance }

	if !within(base[cmdmeta.TierRead], 205) || !within(base[cmdmeta.TierWrite], 151) || !within(base[cmdmeta.TierDangerous], 96) {
		t.Errorf("base tier counts = %v, want about read 205, write 151, dangerous 96", base)
	}

	// The max split is re-measured at integration: the area review fixes
	// moved reviewed W leaves to max D (SEC-06 escalations; amendments
	// 2026-12-15), which shifts W to D without changing the leaf count. Re-pinned at the
	// completion round 1 merge (W 113->105, D 134->142).
	const maxW, maxD = 105, 142
	if !within(maxTiers[cmdmeta.TierRead], 205) || !within(maxTiers[cmdmeta.TierWrite], maxW) || !within(maxTiers[cmdmeta.TierDangerous], maxD) {
		t.Errorf("max tier counts = %v, want about read 205, write %d, dangerous %d", maxTiers, maxW, maxD)
	}
}

// Every Phase-1b group is registered, so owners never edit ai.go (07 §3.2).
func TestPhase1bGroupsAreRegistered(t *testing.T) {
	rw, _ := trees()

	for _, g := range []string{
		"platform", "plugin", "credential", "identity", "mcp-studio", "workflow-tool", "api-tool", "auth-profile",
		"workspace", "portal", "plan", "subscription", "application", "deployable", "guardrail", "observe",
		"approval", "esm", "bundle",
	} {
		c, rest, err := rw.Find([]string{g})
		if err != nil || len(rest) != 0 || c.Name() != g || !c.HasSubCommands() {
			t.Errorf("group %q is not registered under ai", g)
		}
	}
}

// 07 P1b-10: these read leaves bulk-export personal data and stay out of
// gctl-ro. The AIM object exports (07 §11 aim-export deny rule) stay out
// too: their output can carry upstream credentials (amendments, wp3 fixer).
func TestExcludeFromROLeaves(t *testing.T) {
	rw, ro := trees()

	want := map[string]bool{
		"ai subscription export": true, "ai approval export": true, "ai workspace spend-export": true, "ai esm message browse": true,
		"ai llm-proxy export": true, // a proxy export carries upstream credentials (wp10 F7)
		"ai mcp-proxy export": true, "ai mcp-server export": true, "ai a2a-proxy export": true,
		// A POST read off the gctl-ro POST allow-list (N-6): it answers a
		// decision for any principal. policy/schema validate, schema impact
		// and agent card parse are admitted and stay in gctl-ro.
		"ai authz check": true,
		// POST reads off the allow-list that gctl-ro would always refuse
		// (WP8R1-F4, pinned by TestRO6EveryGctlROLeafPassesItsOwnGuard).
		"ai esm broker describe": true, "ai esm cluster describe": true, "ai esm consumer-group describe": true,
		"ai esm consumer-group list": true, "ai esm topic describe": true, "ai esm topic list": true,
		"ai observe analytics query": true, "ai observe decisions": true, "ai observe filter resolve": true,
		"ai observe logs": true, "ai observe tokens": true, "ai observe trace search": true,
		"ai workflow-tool validate": true,
	}

	for _, leaf := range cmdmeta.Leaves(rw) {
		// The parked workspace group (amendments 2026-12-15) is out of
		// gctl-ro as a whole.
		if strings.HasPrefix(cmdmeta.RelPath(leaf), "ai workspace ") {
			want[cmdmeta.RelPath(leaf)] = true
		}

		if got := cmdmeta.IsExcludedFromRO(leaf); got != want[cmdmeta.RelPath(leaf)] {
			t.Errorf("%s: excluded from RO = %v", cmdmeta.RelPath(leaf), got)
		}
	}

	for _, leaf := range cmdmeta.Leaves(ro) {
		if want[cmdmeta.RelPath(leaf)] {
			t.Errorf("gctl-ro carries %s", cmdmeta.RelPath(leaf))
		}
	}
}

// RO-1: every leaf in gctl-ro is read at its MAX tier.
func TestRO1ReadOnlyTreeIsReadOnly(t *testing.T) {
	_, ro := trees()

	for _, leaf := range cmdmeta.Leaves(ro) {
		if cmdmeta.MaxTierOf(leaf) != cmdmeta.TierRead || cmdmeta.Tier(leaf) != cmdmeta.TierRead {
			t.Errorf("%s in gctl-ro has tier %s / max %s", leaf.CommandPath(), cmdmeta.Tier(leaf), cmdmeta.MaxTierOf(leaf))
		}
	}
}

var writeVerbRE = regexp.MustCompile(`^(create|update|delete|remove|deploy|undeploy|enable|disable|start|stop|apply|import|publish|unpublish|retire|sync|price|set|rotate|reset|add|move|decide|end|rollback|promote|execute)$`)

// RO-2: a verb deny-list independent of annotations.
func TestRO2NoWriteVerbInReadOnly(t *testing.T) {
	_, ro := trees()

	for _, leaf := range cmdmeta.Leaves(ro) {
		if writeVerbRE.MatchString(leaf.Name()) {
			t.Errorf("gctl-ro carries write verb %s", leaf.CommandPath())
		}
	}
}

// RO-3: {RO ai leaves} = {rw ai leaves with max tier read and not marked
// ExcludeFromRO}.
func TestRO3Parity(t *testing.T) {
	rw, ro := trees()

	var want []string

	for _, leaf := range cmdmeta.Leaves(rw) {
		if cmdmeta.MaxTierOf(leaf) == cmdmeta.TierRead && !cmdmeta.IsExcludedFromRO(leaf) {
			want = append(want, cmdmeta.RelPath(leaf))
		}
	}

	got := make([]string, 0, len(want))
	for _, leaf := range cmdmeta.Leaves(ro) {
		got = append(got, cmdmeta.RelPath(leaf))
	}

	sort.Strings(want)
	sort.Strings(got)

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("RO parity broken\n--- want\n%s\n--- got\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// RO-4: no dangerous flag on any RO leaf; SEC-04: no --show-secrets anywhere.
func TestRO4AndNoShowSecrets(t *testing.T) {
	rw, ro := trees()

	denied := []string{"yes", "confirm", "show-secrets", "server", "deploy", "no-deploy", "clear", "allow-broad-permit"}

	for _, leaf := range cmdmeta.Leaves(ro) {
		for _, f := range denied {
			if leaf.Flags().Lookup(f) != nil {
				t.Errorf("gctl-ro %s has --%s", leaf.CommandPath(), f)
			}
		}
	}

	for _, leaf := range cmdmeta.Leaves(rw) {
		if leaf.Flags().Lookup("show-secrets") != nil {
			t.Errorf("%s has --show-secrets (SEC-04)", leaf.CommandPath())
		}
	}
}

// Unknown subcommand at every group depth exits 2, in both trees.
func TestUnknownSubcommandAtEveryGroup(t *testing.T) {
	rw, ro := trees()

	for _, tree := range []*cobra.Command{rw, ro} {
		for _, g := range groups(tree) {
			args := append(strings.Fields(cmdmeta.RelPath(g)), "frobnicate")
			tree.Root().SetArgs(args)
			tree.Root().SetOut(&bytes.Buffer{})

			_, err := tree.Root().ExecuteC()
			if clierr.Classify(err).Code != clierr.CodeUsage {
				t.Errorf("%v: err = %v, want usage", args, err)
			}

			// The same with a help flag: exit 2, not the group's help (RO-7).
			for _, help := range []string{"--help", "-h"} {
				tree.Root().SetArgs(append(args, help))

				_, err := tree.Root().ExecuteC()
				if ce := clierr.Classify(err); ce == nil || ce.Code != clierr.CodeUsage {
					t.Errorf("%v %s: err = %v, want usage", args, help, err)
				}
			}
		}
	}
}

// RO-7: in gctl-ro, "<W/D leaf path> --help" is a usage error for every leaf
// pruned from the read-only tree.
func TestRO7HelpOnPrunedLeaf(t *testing.T) {
	rw, ro := trees()

	for _, leaf := range cmdmeta.Leaves(rw) {
		if cmdmeta.MaxTierOf(leaf) == cmdmeta.TierRead && !cmdmeta.IsExcludedFromRO(leaf) {
			continue
		}

		ro.Root().SetArgs(append(strings.Fields(cmdmeta.RelPath(leaf)), "--help"))
		ro.Root().SetOut(&bytes.Buffer{})

		_, err := ro.Root().ExecuteC()
		if ce := clierr.Classify(err); ce == nil || ce.Code != clierr.CodeUsage {
			t.Errorf("gctl-ro %s --help: err = %v, want usage", cmdmeta.RelPath(leaf), err)
		}
	}
}

// No descendant of ai may define its own persistent hook: cobra runs only
// the nearest one, which would silently skip setup (hardened client,
// read-only guard, scrubbing).
func TestNoPersistentHookBelowAI(t *testing.T) {
	rw, ro := trees()

	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, child := range c.Commands() {
			if child.PersistentPreRun != nil || child.PersistentPreRunE != nil {
				t.Errorf("%s defines a persistent pre-run hook", child.CommandPath())
			}

			walk(child)
		}
	}

	walk(rw)
	walk(ro)
}

// Without the explicit test flag, a factory that already carries a client
// and a context still gets the hardened client: the old "pre-resolved"
// heuristic is gone.
func TestHookAlwaysBuildsTheClientWithoutTheTestFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GCTL_APIM_URL", "https://apim.example.com")
	t.Setenv("GCTL_APIM_TOKEN", "tok")

	rec := client.NewRecordingClient(nil)
	f := newFactory(rec, false)
	f.InjectedClient = false

	_ = runLeaf(t, f, false, "capabilities")

	if f.Client == client.GraviteeClient(rec) {
		t.Fatal("the hook kept an unhardened pre-set client")
	}
}

// SEC-03 (review F4): the hook scrubs stderr too, so a warning or --debug
// line that carries a registered secret is masked.
func TestHookScrubsStderr(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	const secret = "ctx-name-secret-value-1234" // synthetic

	aicmd.RegisterSecret(secret)

	errBuf := &bytes.Buffer{}
	f := newFactory(client.NewRecordingClient(nil), false)
	f.IOStreams.Err = errBuf
	f.Resolved.Name, f.Resolved.URL, f.Resolved.AllowInsecureHTTP = secret, "http://apim.example.com", true

	_ = runLeaf(t, f, false, "capabilities")

	if !strings.Contains(errBuf.String(), "plain http") || strings.Contains(errBuf.String(), secret) {
		t.Fatalf("stderr warning not scrubbed: %q", errBuf.String())
	}
}

// GCTL_PROTECTED fails closed: anything but empty/0/false/no/off protects.
func TestProtectedEnvFailsClosed(t *testing.T) {
	for value, want := range map[string]bool{
		"1": true, "true": true, "yes": true, "TRUE": true, "on": true, "prod": true,
		"": false, "0": false, "false": false, "no": false, "off": false,
	} {
		t.Setenv("GCTL_PROTECTED", value)

		f := newFactory(client.NewRecordingClient(nil), false)
		_ = runLeaf(t, f, false, "capabilities")

		if f.Resolved.Protected != want {
			t.Errorf("GCTL_PROTECTED=%q: protected = %v, want %v", value, f.Resolved.Protected, want)
		}
	}
}

func runLeaf(t *testing.T, f *factory.Factory, ro bool, args ...string) error {
	t.Helper()

	ai := NewAICmd(f)
	if ro {
		ai = NewAICmdRO(f)
	}

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")
	root.AddCommand(ai)
	root.SetArgs(append([]string{"ai"}, args...))

	_, err := root.ExecuteC()

	return err
}

// RO-9: under gctl-ro the hook wraps the client in the read-only guard.
func TestRO9GuardIsInstalled(t *testing.T) {
	rec := client.NewRecordingClient(nil)

	f := newFactory(rec, true)
	_ = runLeaf(t, f, true, "version")

	guard, ok := f.Client.(*client.ReadOnlyGuard)
	if !ok || guard.Unwrap() != rec {
		t.Fatalf("gctl-ro client is %T, want *client.ReadOnlyGuard around the original", f.Client)
	}

	if _, err := f.Client.Put("/x", nil); clierr.Classify(err).Code != clierr.CodeForbidden {
		t.Fatalf("guarded PUT: %v, want exit 4", err)
	}

	f = newFactory(rec, false)
	_ = runLeaf(t, f, false, "version")

	if _, wrapped := f.Client.(*client.ReadOnlyGuard); wrapped {
		t.Fatal("gctl (rw) must not wrap the client")
	}
}

func TestHookAllowInsecureHTTPAndProtection(t *testing.T) {
	f := newFactory(client.NewRecordingClient(nil), false)
	f.Resolved.URL = "http://apim.example.com"

	if err := runLeaf(t, f, false, "version"); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("plain http remote: %v, want usage", err)
	}

	f = newFactory(client.NewRecordingClient(nil), false)
	f.Resolved.URL, f.Resolved.AllowInsecureHTTP, f.Resolved.Protected = "http://apim.example.com", true, true

	if err := runLeaf(t, f, false, "version"); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("allowInsecureHTTP on protected: %v, want usage", err)
	}

	errBuf := &bytes.Buffer{}
	f = newFactory(client.NewRecordingClient(nil), false)
	f.IOStreams.Err = errBuf
	f.Resolved.URL, f.Resolved.AllowInsecureHTTP = "http://apim.example.com", true
	_ = runLeaf(t, f, false, "version")

	if !strings.Contains(errBuf.String(), "plain http") {
		t.Fatalf("allowInsecureHTTP must warn on every run, stderr=%q", errBuf.String())
	}

	t.Setenv("GCTL_PROTECTED", "1")

	f = newFactory(client.NewRecordingClient(nil), false)
	_ = runLeaf(t, f, false, "version")

	if !f.Resolved.Protected {
		t.Fatal("GCTL_PROTECTED=1 must mark the target protected")
	}
}

// --- grep tests (06 §6.1 ai_test.go) ---

func repoRoot(t *testing.T) string {
	t.Helper()

	_, file, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(file), "..", "..")
}

// grep walks dirs (relative to the repo root) and reports files whose
// content matches re. Test files are included unless skipTests.
func grep(t *testing.T, re *regexp.Regexp, skipTests bool, dirs ...string) []string {
	t.Helper()

	root := repoRoot(t)

	var hits []string

	for _, d := range dirs {
		base := filepath.Join(root, d)
		if _, err := os.Stat(base); err != nil {
			continue
		}

		_ = filepath.WalkDir(base, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}

			if (skipTests && strings.HasSuffix(path, "_test.go")) || strings.HasSuffix(path, "cmd/ai/ai_test.go") {
				return nil
			}

			data, _ := os.ReadFile(path) //nolint:gosec // repo source
			if re.Match(data) {
				rel, _ := filepath.Rel(root, path)
				hits = append(hits, rel)
			}

			return nil
		})
	}

	return hits
}

var aiPackages = []string{"cmd/ai", "internal/gamma", "internal/automation", "internal/doctor", "internal/apply", "internal/aicmd"}

// Any mention of f.Client in a command (a call, or an alias such as
// c := f.Client) is refused; only the hook in setup.go builds and wraps it.
func TestGrepNoDirectClientUseInCommands(t *testing.T) {
	for _, hit := range grep(t, regexp.MustCompile(`\bf\.Client\b`), true, "cmd/ai") {
		if filepath.ToSlash(hit) != "cmd/ai/setup.go" {
			t.Errorf("commands must call services, not f.Client: %s", hit)
		}
	}
}

func TestGrepNoAdHocHTTPClients(t *testing.T) {
	re := regexp.MustCompile(`http\.Client\{|http\.NewRequest|http\.DefaultClient`)
	if hits := grep(t, re, true, aiPackages...); len(hits) > 0 {
		t.Fatalf("ai packages must use the shared hardened client (SEC-09): %v", hits)
	}
}

func TestGrepNoInsecureSkipVerify(t *testing.T) {
	if hits := grep(t, regexp.MustCompile(`Insecure`+`SkipVerify`), false, "."); len(hits) > 0 {
		t.Fatalf("InsecureSkipVerify is forbidden (SEC-08): %v", hits)
	}
}

func TestGrepNoServerBackedCompletion(t *testing.T) {
	if hits := grep(t, regexp.MustCompile(`ValidArgsFunction|RegisterFlagCompletionFunc`), false, "cmd/ai"); len(hits) > 0 {
		t.Fatalf("no server-backed completion in Phase 1 (SEC-12): %v", hits)
	}
}

// Unredacted methods are defined in internal/gamma (and automation) and may
// be called only from internal/doctor and internal/apply (SEC-01).
func TestGrepUnredactedOnlyInDoctorAndApply(t *testing.T) {
	re := regexp.MustCompile(`Unredacted\w*\(`)
	allowed := []string{"internal/gamma/", "internal/automation/", "internal/doctor/", "internal/apply/"}

	for _, hit := range grep(t, re, false, "cmd", "internal", "e2e") {
		ok := false

		for _, a := range allowed {
			if strings.HasPrefix(filepath.ToSlash(hit), a) {
				ok = true
			}
		}

		if !ok {
			t.Errorf("%s calls an Unredacted method", hit)
		}
	}
}

func TestGrepNoTelemetryHosts(t *testing.T) {
	re := regexp.MustCompile(`https?://[a-z0-9.-]+\.(io|com|net|org|dev)\b`)

	for _, hit := range grep(t, re, true, aiPackages...) {
		data, _ := os.ReadFile(filepath.Join(repoRoot(t), hit)) //nolint:gosec // repo source
		for _, m := range re.FindAllString(string(data), -1) {
			if !strings.Contains(m, "example.com") && !strings.Contains(m, "gravitee.io") && !strings.Contains(m, "apache.org") {
				t.Errorf("%s references outbound host %s (SEC-12)", hit, m)
			}
		}
	}
}

// F8: gctl-ro help never advertises a write capability: every group left in
// the RO tree has read-only Short and Long text.
func TestROHelpAdvertisesNoWrites(t *testing.T) {
	_, ro := trees()
	writeWord := regexp.MustCompile(`(?i)\b(manage|operate|trigger|enable|disable|create|delete|update|deploy|stop|start|gctl ai)\b`)

	for _, g := range groups(ro) {
		for _, text := range []string{g.Short, g.Long} {
			if writeWord.MatchString(text) {
				t.Errorf("gctl-ro %q help mentions a write capability: %q", g.CommandPath(), text)
			}
		}
	}
}

// SR2-09(a): ReadOnlyGuard.Unwrap exists for tests (RO-9); production ai
// code must never call it, or gctl-ro code could reach the unguarded client.
func TestGrepNoUnwrapOfClientsInAIPackages(t *testing.T) {
	if hits := grep(t, regexp.MustCompile(`\.Unwrap\(\)`), true, aiPackages...); len(hits) > 0 {
		t.Fatalf("ai packages must not unwrap a client (SEC-09): %v", hits)
	}
}
