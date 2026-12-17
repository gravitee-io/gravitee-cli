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

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
)

// repo is the repository root seen from this package.
const repo = "../.."

// DOC-2: the committed reference is what the code generates.
func TestReferenceIsCurrent(t *testing.T) {
	files, err := Generate()
	if err != nil {
		t.Fatal(err)
	}

	if stale := Stale(filepath.Join(repo, DefaultOut), files); len(stale) > 0 {
		t.Fatalf("docs/ai/reference is stale (%s): run 'go run ./hack/gen-ai-docs' from the repository root", strings.Join(stale, ", "))
	}
}

// DOC-3 (reference half): every visible ai and deploy leaf has a section.
func TestReferenceCoversEveryLeaf(t *testing.T) {
	files, err := Generate()
	if err != nil {
		t.Fatal(err)
	}

	all := strings.Builder{}
	for _, c := range files {
		all.WriteString(c)
	}

	leaves := Leaves()
	for _, l := range leaves {
		if !strings.Contains(all.String(), "\n## gctl "+l.Info.Path+"\n") {
			t.Errorf("no reference section for %q", l.Info.Path)
		}
	}

	if len(leaves) < 100 {
		t.Fatalf("only %d leaves: the tree did not load", len(leaves))
	}
}

func TestReferenceEscapesPlaceholders(t *testing.T) {
	if got := text("gctl ai x <apiId>"); got != "gctl ai x &lt;apiId&gt;" {
		t.Fatalf("text: %q", got)
	}

	if got := cell("a|b\nc"); got != `a\|b c` {
		t.Fatalf("cell: %q", got)
	}
}

func TestExitCodesOfALeaf(t *testing.T) {
	read := Leaf{Info: cmdmeta.CommandInfo{Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead}}
	if got := fmt.Sprint(ExitCodes(read)); got != "[0 1 2 3 4 8 9]" {
		t.Fatalf("a read list: %s", got)
	}

	get := Leaf{Info: cmdmeta.CommandInfo{Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Args: "<id>"}}
	if got := fmt.Sprint(ExitCodes(get)); got != "[0 1 2 3 4 5 8 9]" {
		t.Fatalf("a read get: %s", got)
	}

	write := Leaf{Info: cmdmeta.CommandInfo{Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierDangerous}}
	if got := fmt.Sprint(ExitCodes(write)); got != "[0 1 2 3 4 5 6 7 8 9]" {
		t.Fatalf("a write: %s", got)
	}

	doctor := Leaf{Info: cmdmeta.CommandInfo{Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead},
		Cmd: &cobra.Command{Long: "Exit 10 when an error-severity check fails; a 401 exits 3."}}
	if got := fmt.Sprint(ExitCodes(doctor)); got != "[0 1 2 3 4 8 9 10]" {
		t.Fatalf("a check command: %s", got)
	}
}

// The generator never writes outside its folder and removes files it no
// longer generates.
func TestWriteReplacesTheFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "old.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{"README.md": "a"}
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "old.md")); !os.IsNotExist(err) {
		t.Fatal("old.md survived")
	}

	if stale := Stale(dir, files); len(stale) != 0 {
		t.Fatalf("stale after write: %v", stale)
	}

	files["README.md"] = "b"
	if stale := Stale(dir, files); len(stale) != 1 {
		t.Fatalf("a changed file is not stale: %v", stale)
	}
}
