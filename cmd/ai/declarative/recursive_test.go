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

package declarative

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// diff and apply read sub-directories unless --no-recursive.
func TestDiffAndApplyReadSubDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "05-apps"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "05-apps", "a.yaml"), []byte(appDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	r := runCmd(t, newStore().client(), "json", nil, "diff", "-f", dir)
	if r.err != nil || !strings.Contains(r.stdout(), `"source": "05-apps/a.yaml#1"`) {
		t.Fatalf("diff: %v\n%s", r.err, r.stdout())
	}

	a := runCmd(t, newStore().client(), "json", nil, "apply", "-f", dir, "--dry-run")
	if a.err != nil || !strings.Contains(a.stdout(), `"source": "05-apps/a.yaml#1"`) {
		t.Fatalf("apply: %v\n%s", a.err, a.stdout())
	}

	for _, leaf := range []string{"diff", "apply"} {
		n := runCmd(t, newStore().client(), "json", nil, leaf, "-f", dir, "--no-recursive")
		if n.code() != clierr.CodeUsage || len(n.rec.Calls()) != 0 {
			t.Fatalf("%s --no-recursive: %v", leaf, n.err)
		}
	}
}
