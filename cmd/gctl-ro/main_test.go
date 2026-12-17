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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runMain runs main in-process with args, stdout and stderr sent to files,
// and returns what it printed and the code it exited with. The tests in this
// file do not run in parallel: they swap os.Args, os.Stdout, os.Stderr and
// exit.
func runMain(t *testing.T, args ...string) result {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GCTL_APIM_URL", "")
	t.Setenv("GCTL_APIM_TOKEN", "")

	outF, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}

	errF, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}

	oldArgs, oldOut, oldErr, oldExit := os.Args, os.Stdout, os.Stderr, exit
	defer func() { os.Args, os.Stdout, os.Stderr, exit = oldArgs, oldOut, oldErr, oldExit }()

	code := -1
	os.Args = append([]string{"gctl-ro"}, args...)
	os.Stdout, os.Stderr = outF, errF
	exit = func(c int) { code = c }

	main()

	os.Stdout, os.Stderr = oldOut, oldErr
	_ = outF.Close()
	_ = errF.Close()

	stdout, err := os.ReadFile(outF.Name())
	if err != nil {
		t.Fatal(err)
	}

	stderr, err := os.ReadFile(errF.Name())
	if err != nil {
		t.Fatal(err)
	}

	if code == -1 {
		t.Fatalf("gctl-ro %s: main returned without calling exit", strings.Join(args, " "))
	}

	return result{stdout: string(stdout), stderr: string(stderr), code: code}
}

// TestMainInProcessMatchesTheBinary: main, run in-process, builds the same
// read-only tree as the gctl-ro binary that TestMain builds (so the black-box
// audit in ro_tree_test.go audits what main ships), lists no ExcludeFromRO
// leaf and exits 0.
func TestMainInProcessMatchesTheBinary(t *testing.T) {
	in := runMain(t, "commands", "--json", "--include-hidden")
	if in.code != 0 {
		t.Fatalf("in-process gctl-ro commands: exit %d, stderr %q", in.code, in.stderr)
	}

	bin := runRO(t, nil, "commands", "--json", "--include-hidden")
	if bin.code != 0 {
		t.Fatalf("binary gctl-ro commands: exit %d", bin.code)
	}

	if in.stdout != bin.stdout {
		t.Fatal("gctl-ro commands --json --include-hidden differs between main in-process and the built binary")
	}

	var leaves []leafInfo
	if err := json.Unmarshal([]byte(in.stdout), &leaves); err != nil {
		t.Fatal(err)
	}

	listed := map[string]bool{}
	for _, l := range leaves {
		listed[l.Path] = true
	}

	for _, p := range excludedFromRO() {
		if listed[p] {
			t.Errorf("%s is ExcludeFromRO but main's tree lists it", p)
		}
	}

	if v := runMain(t, "--version"); v.code != 0 || v.stdout != "gctl-ro version dev\n" {
		t.Errorf("gctl-ro --version: exit %d, stdout %q", v.code, v.stdout)
	}
}

// TestMainInProcessRefusesPrunedAndMintingCommands: the proxy and catalog
// exports (AIM _export routes, 07 §11; amendments N-7) are not in gctl-ro, so
// main exits 2 (USAGE) on them; gctl-ro login never mints a token (exit 2).
func TestMainInProcessRefusesPrunedAndMintingCommands(t *testing.T) {
	for _, group := range proxyExportGroups {
		res := runMain(t, "ai", group, "export", "x", "-o", "json")
		if res.code != 2 {
			t.Errorf("gctl-ro ai %s export: exit %d, want 2", group, res.code)
		}

		if !strings.Contains(res.stdout+res.stderr, `unknown command \"export\"`) {
			t.Errorf("gctl-ro ai %s export: no USAGE envelope naming the pruned leaf: %q", group, res.stdout+res.stderr)
		}
	}

	res := runMain(t, "login", "am", "--url", "http://localhost:1", "--user", "admin", "--password-stdin")
	if res.code != 2 {
		t.Errorf("gctl-ro login am --user: exit %d, want 2", res.code)
	}
}
