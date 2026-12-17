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

package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

func appManifest(hrid string) string {
	return "kind: Application\nhrid: " + hrid + "\nname: " + hrid + "\n"
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()

	root := t.TempDir()

	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

func sources(set *Set) string {
	var out []string
	for _, d := range set.Docs {
		out = append(out, d.Source)
	}

	return strings.Join(out, ",")
}

// a directory is read with its sub-directories, sorted by path, each
// source named by its path below the directory; dot-directories and
// symlinked directories are skipped; --no-recursive reads the top only.
func TestLoadReadsSubDirectories(t *testing.T) {
	root := writeTree(t, map[string]string{
		"b.yaml":            appManifest("app-b"),
		"10-apps/a.yaml":    appManifest("app-a"),
		"10-apps/x/c.json":  `{"kind": "Application", "hrid": "app-c", "name": "app-c"}`,
		"20-more/d.yml":     appManifest("app-d"),
		"20-more/notes.txt": "not a manifest",
		".git/e.yaml":       appManifest("app-e"),
	})

	other := writeTree(t, map[string]string{"f.yaml": appManifest("app-f")})
	if err := os.Symlink(other, filepath.Join(root, "30-link")); err != nil {
		t.Fatal(err)
	}

	set, err := LoadWith([]string{root}, nil, LoadOptions{Recursive: true})
	if err != nil {
		t.Fatal(err)
	}

	if got := sources(set); got != "10-apps/a.yaml#1,10-apps/x/c.json#1,20-more/d.yml#1,b.yaml#1" {
		t.Fatalf("sources = %s", got)
	}

	top, err := Load([]string{root}, nil)
	if err != nil || sources(top) != "b.yaml#1" {
		t.Fatalf("non-recursive: %v %v", err, top)
	}

	// Only sub-directories and no recursion: the refusal says why.
	nested := writeTree(t, map[string]string{"sub/a.yaml": appManifest("app-a")})

	_, err = Load([]string{nested}, nil)
	if err == nil || clierr.Classify(err).Code != clierr.CodeUsage || !strings.Contains(clierr.Classify(err).Hint, "--no-recursive") {
		t.Fatalf("nested only: %v", err)
	}
}

// a valueFrom.file in a sub-directory is read relative to its own manifest.
func TestLoadSubDirectoryFileRefs(t *testing.T) {
	root := writeTree(t, map[string]string{
		"sub/p.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: c\nstrategy: BEARER\n" +
			"credentials: {type: bearer, token: {valueFrom: {file: token.txt}}}\n",
		"sub/token.txt": "synthetic-file-value-000\n",
	})

	set, err := LoadWith([]string{root}, nil, LoadOptions{Recursive: true})
	if err != nil {
		t.Fatal(err)
	}

	if d := set.Docs[0]; d.Source != "sub/p.yaml#1" || filepath.Base(d.Dir) != "sub" {
		t.Fatalf("doc %s in %s", d.Source, d.Dir)
	}
}
