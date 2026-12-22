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

package gapl

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// expectRE reads "// expect: GAPL-00N line:col" lines in a fixture.
var expectRE = regexp.MustCompile(`//\s*expect:\s*(GAPL-\d{3})\s+(\d+):(\d+)`)

func readFixture(t *testing.T, name string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func expectations(text string) []string {
	var out []string
	for _, m := range expectRE.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1]+" "+m[2]+":"+m[3])
	}

	sort.Strings(out)

	return out
}

func got(findings []Finding, rule string) []string {
	var out []string

	for _, f := range findings {
		if rule == "" || f.Rule == rule {
			out = append(out, fmt.Sprintf("%s %d:%d", f.Rule, f.Line, f.Col))
		}
	}

	sort.Strings(out)

	return out
}

// Every rule has a positive fixture (each expected finding at its exact line
// and column, and no other finding) and a negative fixture (no finding of
// the rule at all).
func TestRuleFixtures(t *testing.T) {
	for _, r := range Rules() {
		t.Run(r.ID, func(t *testing.T) {
			pos := readFixture(t, r.ID+".pos.gapl")
			want := expectations(pos)

			if len(want) == 0 {
				t.Fatal("the positive fixture declares no expectation")
			}

			if g := got(Lint(pos), ""); strings.Join(g, ",") != strings.Join(want, ",") {
				t.Fatalf("positive fixture: findings %v, want %v", g, want)
			}

			neg := readFixture(t, r.ID+".neg.gapl")
			if g := got(Lint(neg), r.ID); len(g) > 0 {
				t.Fatalf("negative fixture: unexpected %v", g)
			}
		})
	}
}

func TestEveryRuleHasFixturesAndMetadata(t *testing.T) {
	seen := map[string]bool{}

	for _, r := range Rules() {
		if seen[r.ID] {
			t.Errorf("duplicate rule %s", r.ID)
		}

		seen[r.ID] = true

		if r.Severity != SeverityError && r.Severity != SeverityWarning {
			t.Errorf("%s: severity %q", r.ID, r.Severity)
		}

		if r.Summary == "" || r.VerifiedOn == "" {
			t.Errorf("%s: summary and verifiedOn are required", r.ID)
		}
	}

	for i := 1; i <= 10; i++ {
		if id := fmt.Sprintf("GAPL-%03d", i); !seen[id] {
			t.Errorf("rule %s is missing", id)
		}
	}
}

func TestHarmlessPolicyIsClean(t *testing.T) {
	if f := Lint(readFixture(t, "harmless.gapl")); len(f) > 0 {
		t.Fatalf("harmless.gapl: %v", f)
	}
}

func TestHasErrorsHonoursExceptions(t *testing.T) {
	f := Lint("permit(principal, action, resource);")
	if !HasErrors(f) || HasErrors(f, RuleUnscopedPermit) || !Has(f, RuleUnscopedPermit) {
		t.Fatalf("findings %v", f)
	}

	if HasErrors(nil) || Has(nil, RuleUnless) {
		t.Fatal("no findings must mean no errors")
	}
}

func TestLexerPositionsAndEdgeCases(t *testing.T) {
	toks := lex("permit(\n  principal == User::\"a\\\"b\", // c\n  action, résource);")

	var b strings.Builder
	for _, tk := range toks {
		fmt.Fprintf(&b, "%d:%d:%s ", tk.Line, tk.Col, tk.Text)
	}

	want := `1:1:permit 1:7:( 2:3:principal 2:13:== 2:16:User 2:20::: 2:22:a"b 2:28:, 3:3:action 3:9:, 3:11:r 3:12:é 3:13:source 3:19:) 3:20:; `
	if b.String() != want {
		t.Fatalf("tokens:\n%s\nwant:\n%s", b.String(), want)
	}

	// An unterminated string and an unbalanced statement never panic.
	for _, src := range []string{`permit(principal == User::"x`, `forbid(`, `@id(`, `)))`, "", `permit(principal, action, resource) when {`} {
		_ = Lint(src)
	}
}

func TestFindingsAreSorted(t *testing.T) {
	text := "permit(principal in Group::\"eng\", action == Action::\"invoke\", resource) unless { true };"
	g := got(Lint(text), "")

	if strings.Join(g, ",") != "GAPL-001 1:28,GAPL-002 1:53,GAPL-004 1:73" {
		t.Fatalf("findings %v", g)
	}
}

// a block comment is skipped (its text is no policy and the
// position of what follows is kept), and an always-true condition does not
// hide an unconditional permit.
func TestBlockCommentsAndAlwaysTrueConditions(t *testing.T) {
	toks := lex("/* a\n * permit(principal, action, resource); */ forbid")
	if len(toks) != 1 || toks[0].Text != "forbid" || toks[0].Line != 2 || toks[0].Col != 44 {
		t.Fatalf("tokens after a block comment: %+v", toks)
	}

	if toks := lex("permit /* never closed permit(principal, action, resource);"); len(toks) != 1 {
		t.Fatalf("an unterminated block comment runs to the end: %+v", toks)
	}

	unconditional := []string{
		"permit(principal, action, resource) when { true };",
		"permit(principal, action, resource) when { 1 == 1 };",
		"/* c */ permit(principal, action, resource);",
		"permit(principal, action, resource) when { -1 < 0 };",
		"permit(principal, action, resource) when { false || ((true)) };",
		"permit(principal, action, resource) when { context == context };",
		"permit(principal, action, resource) when { true } unless { false };",
	}

	for _, src := range unconditional {
		if !Has(Lint(src), RuleUnscopedPermit) {
			t.Errorf("%s: no GAPL-010", src)
		}
	}

	conditional := []string{
		"permit(principal, action, resource) when { principal.team == \"eng\" };",
		"permit(principal, action, resource) when { true && principal.team == \"eng\" };",
		"permit(principal, action, resource) when { \"1\" == 1 };",
		"permit(principal, action, resource) when { principal == resource };",
		"permit(principal, action, resource) when { true } unless { principal.blocked };",
		"permit(principal, action, resource) when { () };",
		"permit(principal, action, resource) when { ! };",
		"permit(principal, action, resource) when { 99999999999999999999 == 99999999999999999999 };",
	}

	for _, src := range conditional {
		if Has(Lint(src), RuleUnscopedPermit) {
			t.Errorf("%s: unexpected GAPL-010", src)
		}
	}
}

// N-2 (safest default until decided): GAPL-005 is an error, so a deployed
// guarded forbid fails lint and doctor AI-AUTHZ-003 (exit 10); GAPL-006
// stays a warning. The fix text points at the PEP, not at the guard.
func TestGuardedForbidIsAnError(t *testing.T) {
	findings := Lint(readFixture(t, "GAPL-005.pos.gapl"))

	if !Has(findings, RuleForbidHasGuard) || !Has(findings, RuleNumericContext) {
		t.Fatalf("the fixture must report GAPL-005 and GAPL-006: %+v", findings)
	}

	for _, f := range findings {
		want := SeverityWarning
		if f.Rule == RuleForbidHasGuard {
			want = SeverityError

			if !strings.Contains(f.Fix, "PEP") || strings.Contains(f.Fix, "and drop the has guard") {
				t.Errorf("GAPL-005 fix must point at the PEP: %q", f.Fix)
			}
		}

		if f.Severity != want {
			t.Errorf("%s is %s, want %s", f.Rule, f.Severity, want)
		}
	}

	if !HasErrors(findings) {
		t.Fatal("a guarded forbid fails open: it must be an error")
	}
}

// A readable group id is a finding offline, and none once the server says a
// group has that id.
func TestDropKnownGroups(t *testing.T) {
	fs := Lint(`permit(principal in Group::"support", action, resource == MCPTool::"a.b");
permit(principal in Group::"Suport", action, resource == MCPTool::"a.b");`)

	got := DropKnownGroups(fs, map[string]bool{"support": true})
	if len(fs) != 2 || len(got) != 1 || got[0].Entity != "Suport" || got[0].Line != 2 {
		t.Fatalf("lint %v, kept %v", fs, got)
	}

	if len(DropKnownGroups(fs, nil)) != 2 {
		t.Fatal("without a group list every finding stays")
	}
}
