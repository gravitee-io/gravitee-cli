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

package deploy

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var checkHeaderRE = regexp.MustCompile(`(?m)^# check: (.*)$`)

// fixtureOpts reads the "# check: kind=… version=…" line of a fixture.
func fixtureOpts(t *testing.T, data []byte, dir string) CheckOptions {
	t.Helper()

	m := checkHeaderRE.FindSubmatch(data)
	if m == nil {
		t.Fatalf("fixture without a # check: line")
	}

	opts := CheckOptions{BaseDir: dir}

	for _, kv := range strings.Fields(string(m[1])) {
		k, v, _ := strings.Cut(kv, "=")

		switch k {
		case "kind":
			opts.Kind = v
		case "version":
			opts.Version = v
		case "product":
			opts.Product = v
		case "fragment":
			opts.Fragment = v == "true"
		default:
			t.Fatalf("unknown fixture option %q", k)
		}
	}

	return opts
}

func rulesIn(r Report, id string) []Finding {
	var out []Finding

	for _, f := range r.Findings {
		if f.Rule == id {
			out = append(out, f)
		}
	}

	return out
}

// TestEveryRuleHasPositiveAndNegativeFixtures: testdata/rules/<RULE>/bad.yaml
// must raise the rule and good.yaml must not, for every rule.
func TestEveryRuleHasPositiveAndNegativeFixtures(t *testing.T) {
	for _, r := range Rules() {
		dirs, _ := filepath.Glob(filepath.Join("testdata", "rules", r.ID+"*"))
		if len(dirs) == 0 {
			t.Errorf("%s: no fixture directory testdata/rules/%s", r.ID, r.ID)

			continue
		}

		for _, dir := range dirs {
			for _, c := range []struct {
				file string
				want bool
			}{{"bad.yaml", true}, {"good.yaml", false}} {
				path := filepath.Join(dir, c.file)

				data, err := os.ReadFile(path)
				if err != nil {
					t.Errorf("%s: %v", r.ID, err)

					continue
				}

				rep := Check(path, data, fixtureOpts(t, data, dir))
				if got := len(rulesIn(rep, r.ID)) > 0; got != c.want {
					t.Errorf("%s: %s raised=%v, want %v; findings=%+v", r.ID, path, got, c.want, rep.Findings)
				}
			}
		}
	}
}

func TestEveryFixtureDirectoryNamesARule(t *testing.T) {
	dirs, _ := filepath.Glob(filepath.Join("testdata", "rules", "*"))
	for _, d := range dirs {
		// DEP-P009 and DEP-P009-helm both name DEP-P009.
		parts := strings.SplitN(filepath.Base(d), "-", 3)
		base := strings.Join(parts[:min(2, len(parts))], "-")

		if _, ok := RuleByID(base); !ok {
			t.Errorf("fixture directory %s names no rule", d)
		}
	}
}

func TestRuleIDsAreUniqueAndComplete(t *testing.T) {
	seen := map[string]bool{}

	for _, r := range Rules() {
		if seen[r.ID] {
			t.Errorf("duplicate rule %s", r.ID)
		}

		seen[r.ID] = true

		if r.Fix == "" || r.Docs == "" || r.Title == "" {
			t.Errorf("%s: title, fix and docs are required", r.ID)
		}

		switch r.Severity {
		case SeverityError, SeverityWarning, SeverityInfo:
		default:
			t.Errorf("%s: bad severity %q", r.ID, r.Severity)
		}

		if !strings.HasPrefix(r.Docs, "https://documentation.gravitee.io/") && !strings.HasPrefix(r.Docs, guide) {
			t.Errorf("%s: docs link %q is neither the Gravitee docs nor the gctl guide", r.ID, r.Docs)
		}
	}
}

// TestGuideDocumentsEveryRule keeps docs/ai/guides/deploy.md in step with
// the rules: every rule id has an anchor there.
func TestGuideDocumentsEveryRule(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "ai", "guides", "deploy.md"))
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range Rules() {
		if !strings.Contains(string(data), "### "+r.ID) {
			t.Errorf("docs/ai/guides/deploy.md has no section for %s", r.ID)
		}
	}
}
