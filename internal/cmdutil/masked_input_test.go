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

package cmdutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// TestReadJSONInputRefusesMaskedValues: printed output is redacted, so an
// input that still holds the mask is refused (exit 2) with its paths.
func TestReadJSONInputRefusesMaskedValues(t *testing.T) {
	cases := map[string]struct {
		doc   string
		paths string
		ok    bool
	}{
		"clean":              {doc: `{"name":"a","clientSecret":"real"}`, ok: true},
		"mask in a key only": {doc: `{"` + redact.Mask + `":"a"}`, ok: true},
		"nested":             {doc: `{"a":[{"token":"` + redact.Mask + `"}]}`, paths: "/a/0/token"},
		"partly masked":      {doc: `{"h":"Bearer ` + redact.Mask + `"}`, paths: "/h"},
		"many":               {doc: `[1,"` + strings.Repeat(redact.Mask+`","`, 6) + `x"]`, paths: "/1, /2, /3, /4, /5)"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "in.json")
			if err := os.WriteFile(path, []byte(tc.doc), 0o600); err != nil {
				t.Fatal(err)
			}

			_, err := ReadJSONInput(path, nil)
			if tc.ok {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				return
			}

			ce, ok := clierr.As(err)
			if !ok || ce.Code != clierr.CodeUsage || !strings.Contains(ce.Message, tc.paths) {
				t.Fatalf("want a usage error naming %q, got %v", tc.paths, err)
			}

			if _, err := ReadJSONInput("", strings.NewReader(tc.doc)); err == nil {
				t.Error("stdin input must be refused too")
			}
		})
	}
}
