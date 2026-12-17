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

//go:build agentux

package agentux

import (
	"os"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// maxStdinLeaves bounds how many leaves may be skipped for reading stdin,
// so a broken exclusion cannot quietly skip the whole suite.
const maxStdinLeaves = 20

// readsStdin reports whether an argv asks for stdin: a --*-stdin flag, or
// "-" as a file argument (-f -).
func readsStdin(argv []string) bool {
	for _, a := range argv {
		name, _, _ := strings.Cut(a, "=")
		if a == "-" || strings.HasPrefix(a, "--") && strings.HasSuffix(name, "-stdin") {
			return true
		}
	}

	return false
}

// AX-02 over every ai leaf (R2-F4): stdin is a pipe whose write end stays
// open for the whole run. A leaf whose example does not ask for stdin must
// finish (any exit code) instead of waiting for input; Run fails the test
// on its timeout.
func TestAX02NoLeafWaitsOnAnOpenStdin(t *testing.T) {
	skipped := 0

	for _, l := range aiLeaves(t) {
		argv := append(without(exampleArgv(l), "--yes", "--confirm"), "-o", "json")
		if readsStdin(argv) {
			skipped++

			continue
		}

		t.Run(l.Path, func(t *testing.T) {
			t.Parallel()

			pr, pw, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}

			defer pr.Close()
			defer pw.Close()

			Run(t, gammafake.New(t), "gctl", Opts{Dir: workDir(t), Stdin: pr, Timeout: 10 * time.Second}, argv...)
		})
	}

	if skipped > maxStdinLeaves {
		t.Fatalf("%d leaves skipped as stdin readers, more than %d: check readsStdin", skipped, maxStdinLeaves)
	}

	t.Logf("%d leaves skipped: their example reads stdin", skipped)
}

func TestReadsStdin(t *testing.T) {
	for argv, want := range map[string]bool{
		"ai credential create --name n --secret-stdin": true,
		"ai x apply -f -":          true,
		"ai x --token-stdin=true":  true,
		"ai x get 1":               false,
		"ai x create -f body.json": false,
		"ai x list --stdin-hint":   false,
	} {
		if got := readsStdin(strings.Fields(argv)); got != want {
			t.Errorf("%q: %v, want %v", argv, got, want)
		}
	}
}
