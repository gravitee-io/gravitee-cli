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

package testutil

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// update rewrites golden files: `go test ./pkg/... -update`, or set
// GCTL_UPDATE_GOLDEN=1 when running packages that do not import testutil.
var update = flag.Bool("update", false, "rewrite golden files")

var normalisers = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`), "<TS>"},
	{regexp.MustCompile(`gct1\.\d+\.[0-9a-f]{16}`), "<CONFIRM-TOKEN>"},
	{regexp.MustCompile(`"invocationId":\s*"[0-9a-f-]{36}"`), `"invocationId": "<INVOCATION>"`},
	{regexp.MustCompile(`dr-e2e-[0-9a-f]{8}-`), "dr-e2e-<RUNID>-"},
}

// Normalise replaces volatile values (timestamps, confirm tokens, invocation
// and run ids) with stable placeholders (05 §5.2). Nothing else is touched.
func Normalise(b []byte) []byte {
	for _, n := range normalisers {
		b = n.re.ReplaceAll(b, []byte(n.repl))
	}

	return b
}

// yamlLicence is the header addlicense requires on YAML files. YAML goldens
// carry it; it is stripped before comparison.
const yamlLicence = `# Copyright (C) 2015 The Gravitee team (http://gravitee.io)
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#         http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
`

func isYAML(path string) bool {
	return strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
}

// stripLeadingComments removes the leading "#" comment block of a YAML golden.
func stripLeadingComments(b []byte) []byte {
	lines := strings.SplitAfter(string(b), "\n")

	i := 0
	for i < len(lines) && strings.HasPrefix(lines[i], "#") {
		i++
	}

	if i > 0 && i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}

	return []byte(strings.Join(lines[i:], ""))
}

// Golden compares got (normalised) with the file at path, or rewrites it when
// -update or GCTL_UPDATE_GOLDEN=1 is set.
func Golden(t *testing.T, path string, got []byte) {
	t.Helper()

	got = Normalise(got)

	if *update || os.Getenv("GCTL_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("golden: %v", err)
		}

		content := got
		if isYAML(path) {
			content = append([]byte(yamlLicence+"\n"), got...)
		}

		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatalf("golden: %v", err)
		}

		return
	}

	want, err := os.ReadFile(path) //nolint:gosec // test helper reading a repo golden file
	if err != nil {
		t.Fatalf("golden %s missing (run with -update): %v", path, err)
	}

	if isYAML(path) {
		want = stripLeadingComments(want)
	}

	if !bytes.Equal(want, got) {
		t.Errorf("golden mismatch for %s\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}
