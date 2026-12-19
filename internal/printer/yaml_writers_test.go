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

package printer

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// yamlWriters are the non-test files allowed to encode YAML themselves, and
// why each is safe. YAML written straight to stdout only gets the
// line-by-line text pass, which misses secrets that depend on context (a
// {name,value} header pair, a list under a secret key): stdout YAML must go
// through the Printer, which redacts the value before it encodes it.
var yamlWriters = map[string]string{
	"internal/printer/printer.go":   "the Printer: redacts structurally first",
	"internal/printer/redact_ro.go": "the redaction itself",
	"internal/aicmd/output.go":      "the gctl ai printer: redacts structurally first",
	"internal/clierr/render.go":     "the error envelope: its details are redacted (redact.JSON) first",
	"internal/config/config.go":     "writes the config file, never stdout",
	"cmd/am/domain/export.go":       "YAML only for a -f file named .yaml/.yml; stdout is JSON",
}

// TestNoDirectYAMLWriters fails when a new file encodes YAML itself.
func TestNoDirectYAMLWriters(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")

	var found []string

	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}

			data, err := os.ReadFile(path) //nolint:gosec // the repository's own sources
			if err != nil {
				return err
			}

			if strings.Contains(string(data), "yaml.Marshal(") || strings.Contains(string(data), "yaml.NewEncoder(") {
				rel, _ := filepath.Rel(root, path)
				found = append(found, filepath.ToSlash(rel))
			}

			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	sort.Strings(found)

	for _, f := range found {
		if _, ok := yamlWriters[f]; !ok {
			t.Errorf("%s encodes YAML itself: print it through the Printer (stdout YAML needs structural redaction), "+
				"or add it to yamlWriters with why it never reaches stdout unredacted", f)
		}
	}

	if len(found) < len(yamlWriters) {
		t.Errorf("yamlWriters lists files that no longer encode YAML: found %v", found)
	}
}
