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
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// leafInfo is the part of `gctl commands --json` the AX tests use.
type leafInfo struct {
	Path     string   `json:"path"`
	Args     string   `json:"args"`
	Tier     string   `json:"tier"`
	MaxTier  string   `json:"maxTier"`
	DryRun   string   `json:"dryRun"`
	Examples []string `json:"examples"`
	Flags    []struct {
		Name string `json:"name"`
	} `json:"flags"`
	Idempotent          bool `json:"idempotent"`
	AvailableInReadOnly bool `json:"availableInReadOnly"`
	Hidden              bool `json:"hidden"`
	Stub                bool `json:"stub"`
}

var (
	leavesOnce sync.Once
	leavesAll  []leafInfo
	leavesErr  string
)

// aiLeaves returns every visible, implemented `ai` leaf (the AX tests run
// over all of them, 05 §7.2).
func aiLeaves(t *testing.T) []leafInfo {
	t.Helper()

	leavesOnce.Do(func() {
		r := Run(t, nil, "gctl", Opts{NoFake: true}, "commands", "--json", "--prefix", "ai")
		if r.Code != 0 {
			leavesErr = r.Stderr

			return
		}

		var all []leafInfo
		if err := json.Unmarshal([]byte(r.Stdout), &all); err != nil {
			leavesErr = err.Error()

			return
		}

		for _, l := range all {
			if !l.Hidden && !l.Stub {
				leavesAll = append(leavesAll, l)
			}
		}
	})

	if leavesErr != "" || len(leavesAll) < 400 {
		t.Fatalf("commands --json: %d leaves, error %q", len(leavesAll), leavesErr)
	}

	return leavesAll
}

// shellSplit splits a documented example the way a POSIX shell would for
// plain words, single and double quotes and backslashes (no expansion).
func shellSplit(s string) []string {
	var (
		out   []string
		cur   strings.Builder
		in    rune
		word  bool
		runes = []rune(s)
	)

	for i := 0; i < len(runes); i++ {
		c := runes[i]

		switch {
		case in != 0 && c == in:
			in = 0
		case in == '\'':
			cur.WriteRune(c)
		case c == '\\' && i+1 < len(runes):
			i++
			cur.WriteRune(runes[i])

			word = true
		case in == 0 && (c == '\'' || c == '"'):
			in, word = c, true
		case in == 0 && (c == ' ' || c == '\t' || c == '\n'):
			if word {
				out = append(out, cur.String())
				cur.Reset()

				word = false
			}
		default:
			cur.WriteRune(c)

			word = true
		}
	}

	if word {
		out = append(out, cur.String())
	}

	return out
}

var shellOps = map[string]bool{"|": true, "<": true, ">": true, ">>": true, "2>": true, "&&": true, ";": true, "||": true}

// exampleArgv is the argv of the leaf's first runnable example, without the
// binary name and without any -o/--output (tests add their own format). A
// piped or redirected example keeps only its gctl command. A leaf with no
// example runs its path with a dummy id per positional argument.
func exampleArgv(l leafInfo) []string {
	for _, ex := range l.Examples {
		toks := shellSplit(ex)

		start := -1

		for i, tk := range toks {
			if tk == "gctl" {
				start = i

				break
			}
		}

		if start < 0 {
			continue
		}

		var argv []string

		for i := start + 1; i < len(toks); i++ {
			tk := toks[i]
			if shellOps[tk] {
				break
			}

			if strings.Contains(tk, "$") || strings.Contains(tk, "`") {
				argv = nil

				break
			}

			if tk == "-o" || tk == "--output" {
				i++

				continue
			}

			if strings.HasPrefix(tk, "-o=") || strings.HasPrefix(tk, "--output=") {
				continue
			}

			argv = append(argv, tk)
		}

		if len(argv) > 0 && strings.Join(argv[:min(len(argv), len(strings.Fields(l.Path)))], " ") == l.Path {
			return argv
		}
	}

	argv := strings.Fields(l.Path)
	for range strings.Fields(l.Args) {
		argv = append(argv, "00000000-0000-4000-8000-0000000000aa")
	}

	return argv
}

// without returns argv without the given flags (and their values when
// they take one).
func without(argv []string, flags ...string) []string {
	out := make([]string, 0, len(argv))

	for i := 0; i < len(argv); i++ {
		drop := false

		for _, f := range flags {
			if argv[i] == f {
				drop = true

				if f == "--confirm" && i+1 < len(argv) {
					i++
				}
			}
		}

		if !drop {
			out = append(out, argv[i])
		}
	}

	return out
}

// workDir is a scratch directory every leaf runs in, holding empty input
// files the examples name (the commands refuse them; nothing is sent).
func workDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	for _, name := range []string{"token.txt", "new.txt"} {
		_ = os.WriteFile(filepath.Join(dir, name), nil, 0o600)
	}

	return dir
}

// nonPersisting are the POST checks a plan may run before its gate: path
// and slug availability, import previews, parsers, validators and searches.
// Each has SEC-S2 evidence that it stores nothing (the e2e fence registers
// the same routes as non-persisting).
var nonPersisting = regexp.MustCompile(`/(_verify/[a-z-]+|_import/preview|_parse|_parseCard|validate|impact|_search|search|filters/resolve)$|/analytics/(measures|facets|time-series)$`)

// mutating returns the fake's non-GET requests, except server dry runs and
// the non-persisting checks.
func mutating(fake *gammafake.Server) []string {
	var out []string

	for _, r := range fake.Requests() {
		check := r.Method == "POST" && nonPersisting.MatchString(r.Path)
		if r.Method != "GET" && !strings.Contains(r.Query, "dryRun=true") && !check {
			out = append(out, r.Method+" "+r.Path)
		}
	}

	return out
}

func mustRE(s string) *regexp.Regexp { return regexp.MustCompile(s) }
