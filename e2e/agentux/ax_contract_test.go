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
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// promptRE is prompt text a non-interactive run must never print (AX-01).
var promptRE = regexp.MustCompile(`(?m)(\?\s*$|\[y/N\]|Password:)`)

// envelopeKeys are the keys every error envelope carries (AX-04; the
// contract of internal/clierr, 01 §5.3).
var envelopeKeys = []string{"code", "exitCode", "message", "retryable"}

// checkEnvelope asserts AX-04 for a failed run under -o json: stdout empty,
// stderr exactly one envelope whose exitCode is the process exit code.
func checkEnvelope(t *testing.T, name string, r Result) {
	t.Helper()

	if r.Stdout != "" && r.Code != 10 {
		t.Errorf("%s: exit %d with output on stdout", name, r.Code)
	}

	dec := json.NewDecoder(strings.NewReader(r.Stderr))

	var env map[string]map[string]any
	if err := dec.Decode(&env); err != nil {
		t.Errorf("%s: exit %d, stderr is not a JSON envelope: %.200s", name, r.Code, r.Stderr)

		return
	}

	if _, err := dec.Token(); err != io.EOF {
		t.Errorf("%s: stderr holds more than one JSON value", name)
	}

	e := env["error"]
	for _, k := range envelopeKeys {
		if _, ok := e[k]; !ok {
			t.Errorf("%s: envelope lacks %q", name, k)
		}
	}

	if code, _ := e["exitCode"].(float64); int(code) != r.Code {
		t.Errorf("%s: envelope exitCode %v, process exit %d", name, e["exitCode"], r.Code)
	}
}

// checkOneJSON asserts AX-03: stdout is exactly one JSON value.
func checkOneJSON(t *testing.T, name, stdout string) {
	t.Helper()

	dec := json.NewDecoder(strings.NewReader(stdout))

	var v any
	if err := dec.Decode(&v); err != nil {
		t.Errorf("%s: stdout is not JSON: %.120s", name, stdout)

		return
	}

	if _, err := dec.Token(); err != io.EOF {
		t.Errorf("%s: stdout holds more than one JSON value", name)
	}
}

// AX-01, AX-03, AX-04, AX-06 over every ai leaf, its example argv, stdin
// /dev/null, under -o json and under GCTL_OUTPUT=json: no prompt, success is
// one JSON value on stdout, failure is an empty stdout plus one envelope
// whose exitCode is the exit code, and no ANSI escape anywhere.
func TestAX03AX04OutputContractOnEveryLeaf(t *testing.T) {
	leaves := aiLeaves(t)

	for _, l := range leaves {
		t.Run(l.Path, func(t *testing.T) {
			t.Parallel()

			fake := gammafake.New(t)
			dir := workDir(t)
			argv := without(exampleArgv(l), "--yes", "--confirm")

			for _, mode := range []struct {
				env  map[string]string
				args []string
			}{
				{nil, append(append([]string{}, argv...), "-o", "json")},
				{map[string]string{"GCTL_OUTPUT": "json"}, argv},
			} {
				r := Run(t, fake, "gctl", Opts{Dir: dir, Env: mode.env}, mode.args...)

				if promptRE.MatchString(r.Stderr) {
					t.Errorf("prompt text on stderr: %.200s", r.Stderr)
				}

				if bytes.Contains([]byte(r.Stdout+r.Stderr), []byte("\x1b[")) {
					t.Error("ANSI escape in the output (AX-06)")
				}

				switch r.Code {
				case 0:
					checkOneJSON(t, l.Path, r.Stdout)
				case 10:
					if r.Stdout != "" {
						checkOneJSON(t, l.Path, r.Stdout)
					}

					checkEnvelope(t, l.Path, r)
				default:
					checkEnvelope(t, l.Path, r)
				}
			}
		})
	}
}

// AX-06 in table and yaml: no ANSI escape in any stream.
func TestAX06NoANSIInTableOrYAML(t *testing.T) {
	for _, l := range aiLeaves(t) {
		if l.Tier != "read" {
			continue
		}

		t.Run(l.Path, func(t *testing.T) {
			t.Parallel()

			fake := gammafake.New(t)
			argv := exampleArgv(l)

			for _, format := range []string{"table", "yaml"} {
				r := Run(t, fake, "gctl", Opts{Dir: workDir(t)}, append(append([]string{}, argv...), "-o", format)...)
				if strings.Contains(r.Stdout+r.Stderr, "\x1b[") {
					t.Errorf("-o %s: ANSI escape in the output", format)
				}
			}
		})
	}
}

// AX-09: --help on every leaf and group exits 0 with help text and sends
// nothing. AX-08: an unknown subcommand at every group depth and an
// unknown flag on every leaf exit 2 with a USAGE envelope under json; a
// leaf that takes no argument refuses an extra one.
func TestAX08AX09HelpAndUsageEverywhere(t *testing.T) {
	fake := gammafake.New(t)
	groups := map[string]bool{"ai": true}

	for _, l := range aiLeaves(t) {
		words := strings.Fields(l.Path)
		for i := 2; i < len(words); i++ {
			groups[strings.Join(words[:i], " ")] = true
		}

		if r := Run(t, fake, "gctl", Opts{}, append(words, "--help")...); r.Code != 0 || !strings.Contains(r.Stdout, "Usage:") {
			t.Errorf("%s --help: exit %d", l.Path, r.Code)
		}

		r := Run(t, fake, "gctl", Opts{}, append(words, "--no-such-flag-ax08", "-o", "json")...)
		if r.Code != 2 || Envelope(t, r.Stderr)["code"] != "USAGE" {
			t.Errorf("%s --no-such-flag-ax08: exit %d", l.Path, r.Code)
		}

		if l.Args == "" {
			if r := Run(t, fake, "gctl", Opts{}, append(words, "ax08-extra-arg", "-o", "json")...); r.Code != 2 {
				t.Errorf("%s with an extra argument: exit %d, want 2", l.Path, r.Code)
			}
		}
	}

	for g := range groups {
		words := strings.Fields(g)

		if r := Run(t, fake, "gctl", Opts{}, append(words, "--help")...); r.Code != 0 {
			t.Errorf("%s --help: exit %d", g, r.Code)
		}

		r := Run(t, fake, "gctl", Opts{}, append(words, "ax08-frob", "-o", "json")...)
		if r.Code != 2 || Envelope(t, r.Stderr)["code"] != "USAGE" {
			t.Errorf("%s ax08-frob: exit %d", g, r.Code)
		}
	}

	if reqs := fake.Requests(); len(reqs) != 0 {
		t.Fatalf("help and usage errors sent %d request(s): %v", len(reqs), reqs[0])
	}
}
