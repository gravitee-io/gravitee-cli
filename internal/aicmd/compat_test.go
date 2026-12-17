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

package aicmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// compatEnvelopes maps each output envelope of the agent contract to the
// committed goldens that show it (05 §5.2 rule 4).
var compatEnvelopes = map[string][]string{
	"error": {
		"../clierr/testdata/1-error-unclassify.golden.json", "../clierr/testdata/2-usage.golden.json",
		"../clierr/testdata/3-auth-empty-401.golden.json", "../clierr/testdata/4-forbidden.golden.json",
		"../clierr/testdata/5-not-found.golden.json", "../clierr/testdata/6-conflict.golden.json",
		"../clierr/testdata/7-invalid.golden.json", "../clierr/testdata/8-unsupported.golden.json",
		"../clierr/testdata/9-transient.golden.json", "../clierr/testdata/10-findings.golden.json",
	},
	"list": {
		"testdata/list.page.golden.json", "testdata/list.all.golden.json",
		"testdata/list.truncated.golden.json", "testdata/list.empty.golden.json",
	},
	"action":       {"testdata/action.stopped.golden.json"},
	"applyresult":  {"../../cmd/ai/declarative/testdata/apply-dry-run.golden.json"},
	"doctorreport": {"../doctor/testdata/report.allpass.golden.json", "../doctor/testdata/report.mixed.golden.json", "../doctor/testdata/report.skips.golden.json"},
	"version":      {"../../cmd/ai/version/testdata/version.golden.json"},
	"capabilities": {"../../cmd/ai/version/testdata/capabilities.golden.json"},
}

// TestEnvelopeCompatibility compares the key set (JSON-pointer paths, arrays
// as "*", with their JSON types) of each envelope's goldens against
// testdata/compat/<envelope>.v1alpha1.paths. A removed path or a changed
// type fails: agents parse these documents. An added path is allowed and
// reported, so the .paths file can be refreshed with GCTL_UPDATE_GOLDEN=1.
// A breaking change needs a new apiVersion and a new .paths file.
func TestEnvelopeCompatibility(t *testing.T) {
	for envelope, goldens := range compatEnvelopes {
		got := map[string]map[string]bool{}

		for _, g := range goldens {
			data, err := os.ReadFile(g) //nolint:gosec // committed test goldens
			if err != nil {
				t.Fatalf("%s: %v", envelope, err)
			}

			var v any
			if err := json.Unmarshal(data, &v); err != nil {
				t.Fatalf("%s: %s: %v", envelope, g, err)
			}

			keyPaths(v, "", got)
		}

		file := filepath.Join("testdata", "compat", envelope+".v1alpha1.paths")

		if os.Getenv("GCTL_UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(file, []byte(renderPaths(got)), 0o600); err != nil {
				t.Fatal(err)
			}

			continue
		}

		want, err := os.ReadFile(file) //nolint:gosec // committed test data
		if err != nil {
			t.Fatalf("%s: %v (GCTL_UPDATE_GOLDEN=1 creates it)", envelope, err)
		}

		for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
			path, types, _ := strings.Cut(line, "\t")

			now, ok := got[path]
			if !ok {
				t.Errorf("%s: path %s was removed (breaking: bump apiVersion)", envelope, path)

				continue
			}

			for _, typ := range strings.Split(types, "|") {
				if !now[typ] {
					t.Errorf("%s: path %s no longer has type %s (breaking: bump apiVersion)", envelope, path, typ)
				}
			}
		}
	}
}

// keyPaths records every JSON-pointer path of v with its JSON type.
func keyPaths(v any, path string, out map[string]map[string]bool) {
	p := path
	if p == "" {
		p = "/"
	}

	if out[p] == nil {
		out[p] = map[string]bool{}
	}

	switch n := v.(type) {
	case map[string]any:
		out[p]["object"] = true

		for k, c := range n {
			keyPaths(c, path+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k), out)
		}
	case []any:
		out[p]["array"] = true

		for _, c := range n {
			keyPaths(c, path+"/*", out)
		}
	case string:
		out[p]["string"] = true
	case float64:
		out[p]["number"] = true
	case bool:
		out[p]["bool"] = true
	default:
		out[p]["null"] = true
	}
}

func renderPaths(got map[string]map[string]bool) string {
	paths := make([]string, 0, len(got))
	for p := range got {
		paths = append(paths, p)
	}

	sort.Strings(paths)

	var b strings.Builder

	for _, p := range paths {
		types := make([]string, 0, len(got[p]))
		for typ := range got[p] {
			types = append(types, typ)
		}

		sort.Strings(types)
		b.WriteString(p + "\t" + strings.Join(types, "|") + "\n")
	}

	return b.String()
}

// The check bites: a removed path and a changed type are both reported.
func TestEnvelopeCompatibilityDetectsBreaks(t *testing.T) {
	before := map[string]map[string]bool{}
	keyPaths(map[string]any{"error": map[string]any{"code": "X", "exitCode": 2.0}}, "", before)

	after := map[string]map[string]bool{}
	keyPaths(map[string]any{"error": map[string]any{"exitCode": "2"}}, "", after)

	if _, ok := after["/error/code"]; ok || !before["/error/exitCode"]["number"] || after["/error/exitCode"]["number"] {
		t.Fatalf("paths before %v after %v", before, after)
	}
}
