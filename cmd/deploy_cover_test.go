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
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil"
)

// runArgsStdin is runArgs with stdin (deploy check|diff -f -).
func runArgsStdin(t *testing.T, stdin []byte, args ...string) result {
	t.Helper()

	var stdout, stderr bytes.Buffer

	cmd, f := newRootCmd("test")
	f.IOStreams = factory.IOStreams{Out: &stdout, Err: &stderr, In: bytes.NewReader(stdin)}
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)

	code := run(cmd, f, args)

	return result{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

type checkDoc struct {
	Findings []struct{ Rule, Severity string } `json:"findings"`
	Errors   int                               `json:"errors"`
	Warnings int                               `json:"warnings"`
	Infos    int                               `json:"infos"`
}

func decodeCheck(t *testing.T, s string) checkDoc {
	t.Helper()

	var d checkDoc
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatalf("not a check report: %v: %s", err, s)
	}

	return d
}

// WP8R1-F5: --rules keeps only the named rules and recounts the severities.
func TestDeployCheckRulesFilterGolden(t *testing.T) {
	isolate(t)

	all := decodeCheck(t, runArgs(t, false, "deploy", "check", "--template", mainCompose, "-o", "json").stdout)
	if len(all.Findings) < 2 {
		t.Fatalf("the fixture template needs at least two findings, got %d", len(all.Findings))
	}

	keep := all.Findings[0].Rule

	r := runArgs(t, false, "deploy", "check", "--template", mainCompose, "--rules", keep, "-o", "json")
	testutil.Golden(t, filepath.Join("testdata", "deploy", "check-rules-filter.golden.json"), []byte(r.stdout))

	got := decodeCheck(t, r.stdout)
	if len(got.Findings) == 0 || got.Errors+got.Warnings+got.Infos != len(got.Findings) {
		t.Fatalf("filtered report: %+v", got)
	}

	for _, fd := range got.Findings {
		if fd.Rule != keep {
			t.Fatalf("--rules %s kept %s", keep, fd.Rule)
		}
	}
}

// WP8R1-F5: the table diff lists each change, and a file equal to its
// template reports a match.
func TestDeployDiffTableGolden(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "deploy", "diff", "-f", filepath.Join("testdata", "deploy", "stack.yaml"), "--template", mainCompose)
	if r.code != 0 || strings.Contains(r.stdout, "fixture-inline-value") {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	testutil.Golden(t, filepath.Join("testdata", "deploy", "diff-stack.golden.txt"), []byte(r.stdout))

	if !strings.Contains(r.stderr, "added") || !strings.Contains(r.stderr, "changed against "+mainCompose) {
		t.Fatalf("summary hint: %q", r.stderr)
	}

	same := filepath.Join(t.TempDir(), "same.yaml")
	if g := runArgs(t, false, "deploy", "template", "get", mainCompose, "--out", same); g.code != 0 {
		t.Fatalf("template get --out: exit %d %s", g.code, g.stderr)
	}

	m := runArgs(t, false, "deploy", "diff", "-f", same, "--template", mainCompose)
	if m.code != 0 || !strings.Contains(m.stdout, "matches "+mainCompose) {
		t.Fatalf("self diff: exit %d stdout %q", m.code, m.stdout)
	}

	if q := runArgs(t, false, "deploy", "diff", "-f", same, "--template", mainCompose, "-q"); q.code != 0 || q.stdout != "" {
		t.Fatalf("-q: exit %d stdout %q", q.code, q.stdout)
	}

	for _, sub := range [][]string{{"diff", "-f", same, "--template", mainCompose}, {"check", "--template", mainCompose}} {
		if r := runArgs(t, false, append(append([]string{"deploy"}, sub...), "-o", "id")...); r.code != 2 {
			t.Fatalf("%v -o id: exit %d", sub, r.code)
		}
	}
}

// WP8R1-F5: -f - reads stdin and gives the same findings as the file.
func TestDeployCheckAndDiffFromStdin(t *testing.T) {
	isolate(t)

	path := filepath.Join("testdata", "deploy", "stack.yaml")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	fromFile := decodeCheck(t, runArgs(t, false, "deploy", "check", "-f", path, "--version", "4.14", "-o", "json").stdout)

	r := runArgsStdin(t, data, "deploy", "check", "-f", "-", "--version", "4.14", "-o", "json")
	if r.code != 10 {
		t.Fatalf("stdin check: exit %d %s", r.code, r.stderr)
	}

	if got := decodeCheck(t, r.stdout); len(got.Findings) != len(fromFile.Findings) || got.Errors != fromFile.Errors {
		t.Fatalf("stdin findings %+v, file findings %+v", got, fromFile)
	}

	if d := runArgsStdin(t, data, "deploy", "diff", "-f", "-", "--template", mainCompose, "-o", "json"); d.code != 0 || !strings.Contains(d.stdout, `"changes"`) {
		t.Fatalf("stdin diff: exit %d %s", d.code, d.stderr)
	}

	big := bytes.Repeat([]byte("#"), 4<<20+1)
	if r := runArgsStdin(t, big, "deploy", "check", "-f", "-"); r.code != 2 {
		t.Fatalf("oversized stdin: exit %d", r.code)
	}

	if r := runArgs(t, false, "deploy", "check", "-f", t.TempDir()); r.code != 2 {
		t.Fatalf("a directory: exit %d", r.code)
	}
}

// WP8R1-F5: --list-rules prints every rule in each format.
func TestDeployListRulesFormats(t *testing.T) {
	isolate(t)

	tbl := runArgs(t, false, "deploy", "check", "--list-rules")
	if tbl.code != 0 || !strings.HasPrefix(tbl.stdout, "RULE") || !strings.Contains(tbl.stdout, "DEP-P009") {
		t.Fatalf("table: exit %d %q", tbl.code, tbl.stdout)
	}

	var doc struct {
		Rules []struct{ ID string } `json:"rules"`
	}

	j := runArgs(t, false, "deploy", "check", "--list-rules", "-o", "json")
	if err := json.Unmarshal([]byte(j.stdout), &doc); err != nil || len(doc.Rules) != strings.Count(tbl.stdout, "\nDEP-") {
		t.Fatalf("json: %v rules %d", err, len(doc.Rules))
	}
}
