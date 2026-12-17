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

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

const mainCompose = "apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1"

func TestDeployTemplateListGolden(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "deploy", "template", "list", "--version", "4.14", "--kind", "compose", "-o", "json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	testutil.Golden(t, filepath.Join("testdata", "deploy", "list-4.14-compose.golden.json"), []byte(r.stdout))
}

func TestDeployTemplateGetGolden(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "deploy", "template", "get", "am-4.14-compose-docker-compose-install")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	testutil.Golden(t, filepath.Join("testdata", "deploy", "get-am-compose.golden.txt"), []byte(r.stdout))

	j := runArgs(t, false, "deploy", "template", "get", "am-4.14-compose-docker-compose-install", "-o", "json")

	var doc struct {
		Template struct{ ID, DocsURL string }
		Content  string
	}

	if err := json.Unmarshal([]byte(j.stdout), &doc); err != nil || doc.Template.ID == "" || !strings.HasSuffix(r.stdout, doc.Content) {
		t.Fatalf("json get: %v %+v", err, doc)
	}
}

func TestDeployCheckTemplateGolden(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "deploy", "check", "--template", mainCompose, "-o", "json")
	if r.code != 10 {
		t.Fatalf("exit %d, want 10 (FINDINGS): %s", r.code, r.stderr)
	}

	testutil.Golden(t, filepath.Join("testdata", "deploy", "check-main-compose.golden.json"), []byte(r.stdout))

	if !strings.Contains(r.stderr, `"code": "FINDINGS"`) {
		t.Errorf("stderr envelope: %s", r.stderr)
	}

	tbl := runArgs(t, false, "deploy", "check", "--template", mainCompose)
	testutil.Golden(t, filepath.Join("testdata", "deploy", "check-main-compose.golden.txt"), []byte(tbl.stdout))
}

func TestDeployCheckFileGolden(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "deploy", "check", "-f", filepath.Join("testdata", "deploy", "stack.yaml"), "--version", "4.14", "-o", "json")
	if r.code != 10 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	if strings.Contains(r.stdout, "fixture-inline-value") {
		t.Fatal("check echoed an inline secret")
	}

	testutil.Golden(t, filepath.Join("testdata", "deploy", "check-stack.golden.json"), []byte(r.stdout))
}

func TestDeployDiffGolden(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "deploy", "diff", "-f", filepath.Join("testdata", "deploy", "stack.yaml"), "--template", mainCompose, "-o", "json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	if strings.Contains(r.stdout, "fixture-inline-value") {
		t.Fatal("diff echoed an inline secret")
	}

	testutil.Golden(t, filepath.Join("testdata", "deploy", "diff-stack.golden.json"), []byte(r.stdout))

	ec := runArgs(t, false, "deploy", "diff", "-f", filepath.Join("testdata", "deploy", "stack.yaml"), "--template", mainCompose, "--exit-code", "-q")
	if ec.code != 10 {
		t.Fatalf("--exit-code: exit %d", ec.code)
	}
}

func TestDeployExitCodes(t *testing.T) {
	isolate(t)

	existing := filepath.Join(t.TempDir(), "exists.yaml")
	if err := os.WriteFile(existing, []byte("x: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
		code int
	}{
		{"list without context", []string{"deploy", "template", "list", "-q"}, 0},
		{"rules", []string{"deploy", "check", "--list-rules", "-o", "id"}, 0},
		{"unknown id", []string{"deploy", "template", "get", "apim-9.9-compose-nothing", "-o", "json"}, 5},
		{"bad kind", []string{"deploy", "template", "list", "--kind", "kustomize"}, 2},
		{"bad version", []string{"deploy", "check", "-f", existing, "--version", "four"}, 2},
		{"check needs a source", []string{"deploy", "check"}, 2},
		{"check both sources", []string{"deploy", "check", "-f", existing, "--template", mainCompose}, 2},
		{"unknown rule", []string{"deploy", "check", "-f", existing, "--rules", "DEP-X999"}, 2},
		{"missing file", []string{"deploy", "check", "-f", filepath.Join(t.TempDir(), "nope.yaml")}, 2},
		{"unknown subcommand", []string{"deploy", "install"}, 2},
		{"get needs an id", []string{"deploy", "template", "get"}, 2},
		{"out exists", []string{"deploy", "template", "get", mainCompose, "--out", existing}, 6},
		{"diff needs both", []string{"deploy", "diff", "-f", existing}, 2},
		{"diff invalid file", []string{"deploy", "diff", "-f", writeTemp(t, "a: [\n"), "--template", mainCompose}, 7},
	}

	for _, c := range cases {
		if r := runArgs(t, false, c.args...); r.code != c.code {
			t.Errorf("%s: exit %d, want %d (stderr %s)", c.name, r.code, c.code, r.stderr)
		}
	}
}

func writeTemp(t *testing.T, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "f.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestDeployGetOutWritesANewFile(t *testing.T) {
	isolate(t)

	out := filepath.Join(t.TempDir(), "values.yaml")

	r := runArgs(t, false, "deploy", "template", "get", "apim-4.14-helm-getting-started-vanilla-kubernetes", "--out", out)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	data, err := os.ReadFile(out) //nolint:gosec // test temp file
	if err != nil || !strings.HasPrefix(string(data), "# gctl deploy template apim-4.14-helm-getting-started-vanilla-kubernetes\n") {
		t.Fatalf("file: %v %q", err, data)
	}

	again := runArgs(t, false, "deploy", "template", "get", "apim-4.14-helm-getting-started-vanilla-kubernetes", "--out", out, "--force")
	if again.code != 0 {
		t.Fatalf("--force: exit %d", again.code)
	}
}

// TestDeployIsReadOnlyEverywhere: every deploy leaf is tier read, is in
// gctl-ro, and runs there unchanged.
func TestDeployIsReadOnlyEverywhere(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "commands", "--json", "--prefix", "deploy")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	var leaves []struct {
		Path                string `json:"path"`
		Tier                string `json:"tier"`
		MaxTier             string `json:"maxTier"`
		AvailableInReadOnly bool   `json:"availableInReadOnly"`
	}

	if err := json.Unmarshal([]byte(r.stdout), &leaves); err != nil {
		t.Fatalf("%v: %s", err, r.stdout)
	}

	if len(leaves) != 4 {
		t.Fatalf("want 4 deploy leaves, got %+v", leaves)
	}

	for _, l := range leaves {
		if l.Tier != "read" || l.MaxTier != "read" || !l.AvailableInReadOnly {
			t.Errorf("%s: tier %s/%s ro=%v", l.Path, l.Tier, l.MaxTier, l.AvailableInReadOnly)
		}
	}

	ro := runArgs(t, true, "deploy", "check", "--template", mainCompose, "-o", "json")
	if ro.code != 10 || !strings.Contains(ro.stdout, `"DEP-P016"`) {
		t.Fatalf("gctl-ro deploy check: exit %d", ro.code)
	}
}
