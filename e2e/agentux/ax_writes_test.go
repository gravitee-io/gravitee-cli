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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// noop reports a successful run that changed nothing (already in the
// wanted state).
func noop(stdout string) bool {
	for _, s := range []string{`"unchanged"`, `"exists"`, `"changed": false`} {
		if strings.Contains(stdout, s) {
			return true
		}
	}

	return false
}

// hasFlag reports whether the leaf declares the flag.
func hasFlag(l leafInfo, name string) bool {
	for _, f := range l.Flags {
		if f.Name == name {
			return true
		}
	}

	return false
}

// AX-10 (rewritten, 06 §2.3): every D leaf run without --yes or --confirm
// sends no mutating request. When it reaches the confirmation gate it exits
// 2 with the plan and its confirm token in the envelope details. A non-TTY
// --yes is refused too (exit 2, nothing sent).
func TestAX10DangerousWithoutConfirmationSendsNothing(t *testing.T) {
	gated := 0

	for _, l := range aiLeaves(t) {
		if l.Tier != "dangerous" {
			continue
		}

		fake := gammafake.New(t)
		dir := workDir(t)
		argv := without(exampleArgv(l), "--yes", "--confirm", "--dry-run")

		r := Run(t, fake, "gctl", Opts{Dir: dir}, append(argv, "-o", "json")...)
		if m := mutating(fake); len(m) != 0 || r.Code == 0 && !noop(r.Stdout) {
			t.Errorf("%s: exit %d, mutating %v", l.Path, r.Code, m)
		}

		if r.Code == 2 {
			if env := Envelope(t, r.Stderr); strings.Contains(r.Stderr, "confirmation required") {
				gated++

				details, _ := env["details"].(map[string]any)
				if plan, _ := details["plan"].(map[string]any); plan == nil || plan["confirmToken"] == "" {
					t.Errorf("%s: refused without a plan and token in the envelope", l.Path)
				}
			}
		}

		if hasFlag(l, "yes") {
			if r := Run(t, fake, "gctl", Opts{Dir: dir}, append(argv, "--yes", "-o", "json")...); len(mutating(fake)) != 0 || r.Code == 0 && !noop(r.Stdout) {
				t.Errorf("%s --yes without a terminal: exit %d, mutating %v", l.Path, r.Code, mutating(fake))
			}
		}
	}

	if gated < 10 {
		t.Fatalf("only %d dangerous leaves reached the confirmation gate against the fake; the test lost its bite", gated)
	}
}

// Contract (06 §7.9, WP8R1-F3): on a protected context every W and D leaf
// run without a confirm token sends no mutating request.
func TestEveryWriteLeafOnAProtectedContextSendsNothingUnconfirmed(t *testing.T) {
	for _, l := range aiLeaves(t) {
		if l.Tier == "read" {
			continue
		}

		t.Run(l.Path, func(t *testing.T) {
			t.Parallel()

			fake := gammafake.New(t)
			argv := without(exampleArgv(l), "--yes", "--confirm", "--dry-run")

			r := Run(t, fake, "gctl", Opts{Dir: workDir(t), Env: map[string]string{"GCTL_PROTECTED": "1"}}, append(argv, "-o", "json")...)
			if m := mutating(fake); len(m) != 0 {
				t.Errorf("exit %d, mutating %v", r.Code, m)
			}

			if r.Code == 0 && !noop(r.Stdout) {
				t.Errorf("exit 0 without a confirm token: %.200s", r.Stdout)
			}
		})
	}
}

// AX-11: --dry-run on every W/D leaf that has it sends no mutating request
// except a server dry run (dryRun=true in the URL).
func TestAX11DryRunSendsNoMutation(t *testing.T) {
	tokens := 0

	for _, l := range aiLeaves(t) {
		if l.Tier == "read" || !hasFlag(l, "dry-run") {
			continue
		}

		fake := gammafake.New(t)
		argv := append(without(exampleArgv(l), "--yes", "--confirm", "--dry-run"), "--dry-run", "-o", "json")

		r := Run(t, fake, "gctl", Opts{Dir: workDir(t)}, argv...)
		if m := mutating(fake); len(m) != 0 {
			t.Errorf("%s --dry-run: exit %d, mutating %v", l.Path, r.Code, m)
		}

		if r.Code == 0 && strings.Contains(r.Stdout, `"confirmToken"`) {
			tokens++
		}
	}

	if tokens < 20 {
		t.Fatalf("only %d dry runs printed a plan against the fake; the test lost its bite", tokens)
	}
}

// AX-15: a leaf that declares idempotent: true, run twice with the same argv
// against the same fake, gives the same exit code and sends no more
// mutating requests the second time than the first (the stateful fake
// routes answer the second run from the state the first one left). D
// leaves are confirmed with the token of their own dry run.
func TestAX15IdempotentClaims(t *testing.T) {
	checked := 0

	for _, l := range aiLeaves(t) {
		if l.Tier == "read" || !l.Idempotent {
			continue
		}

		fake := gammafake.New(t)
		dir := workDir(t)
		argv := append(without(exampleArgv(l), "--yes", "--confirm", "--dry-run"), "-o", "json")

		run := func() (Result, int) {
			args := argv

			if l.Tier == "dangerous" && hasFlag(l, "dry-run") {
				dry := Run(t, fake, "gctl", Opts{Dir: dir}, append(append([]string{}, argv...), "--dry-run")...)

				var plan struct {
					ConfirmToken string `json:"confirmToken"`
				}

				if json.Unmarshal([]byte(dry.Stdout), &plan) == nil && plan.ConfirmToken != "" {
					args = append(append([]string{}, argv...), "--confirm", plan.ConfirmToken)
				}
			}

			before := len(mutating(fake))
			r := Run(t, fake, "gctl", Opts{Dir: dir}, args...)

			return r, len(mutating(fake)) - before
		}

		r1, m1 := run()
		r2, m2 := run()

		// A leaf that writes a new local file (key reveal) refuses to
		// overwrite it on the second run: same final state, nothing sent.
		fileKept := r2.Code == 2 && m2 == 0 && strings.Contains(r2.Stderr, "exists")

		if (r1.Code != r2.Code && !fileKept) || m2 > m1 {
			t.Errorf("%s: exits %d then %d, mutating %d then %d", l.Path, r1.Code, r2.Code, m1, m2)
		}

		if r1.Code == 0 {
			checked++
		}
	}

	if checked < 5 {
		t.Fatalf("only %d idempotent leaves succeeded against the fake; the test lost its bite", checked)
	}
}
