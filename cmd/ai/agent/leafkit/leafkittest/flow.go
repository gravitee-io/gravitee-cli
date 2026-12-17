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

package leafkittest

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// Flow is one write or dangerous leaf scenario: Setup builds a fresh fake
// (sequenced answers restart), Args runs the leaf, WantMutating is the exact
// non-GET sequence of a confirmed run, WantStatus the action status.
type Flow struct {
	Setup        func() *Fake
	Name         string
	Stdin        string
	WantStatus   string
	Args         []string
	WantMutating []string
	// Preflight are non-persisting POSTs (a path check, an import preview)
	// the leaf makes while planning: the only non-GET calls a refusal or a
	// dry run may make.
	Preflight []string
	Dangerous bool
}

// CheckFlow proves the confirmation model (SEC-05) and the calls of one
// scenario:
//   - dangerous: no token → exit 2 with only reads; a non-TTY --yes → exit 2;
//   - write: runs unconfirmed, but a protected context → exit 2, only reads;
//   - --dry-run → a plan with a token, zero mutating calls;
//   - --confirm <token> → exactly WantMutating, then the action status;
//   - a forged token → exit 6, zero mutating calls.
func CheckFlow(t *testing.T, fl Flow) {
	t.Helper()

	opts := Opts{Stdin: fl.Stdin}

	if fl.Dangerous {
		fk := fl.Setup()

		res := Run(t, fk, opts, fl.Args...)
		if res.Code != 2 || !onlyPreflight(fk, fl.Preflight) {
			t.Fatalf("%s without confirmation: exit %d, mutating %v; want exit 2 and none", fl.Name, res.Code, fk.Mutating())
		}

		if d, _ := clierr.Classify(res.Err).Details.(map[string]any); d["reason"] != "confirmation-required" || d["confirmToken"] == "" {
			t.Fatalf("%s: the refusal carries no confirmation-required reason and token: %v", fl.Name, res.Err)
		}

		fk = fl.Setup()
		if res := Run(t, fk, opts, append(fl.Args, "--yes")...); res.Code != 2 || !onlyPreflight(fk, fl.Preflight) {
			t.Fatalf("%s --yes without a TTY: exit %d, mutating %v", fl.Name, res.Code, fk.Mutating())
		}
	} else {
		fk := fl.Setup()
		if res := Run(t, fk, Opts{Stdin: fl.Stdin, Protected: true}, fl.Args...); res.Code != 2 || !onlyPreflight(fk, fl.Preflight) {
			t.Fatalf("%s on a protected context: exit %d, mutating %v; want exit 2 and none", fl.Name, res.Code, fk.Mutating())
		}
	}

	fk := fl.Setup()
	token := Token(t, fk, opts, fl.Args...)

	if !onlyPreflight(fk, fl.Preflight) {
		t.Fatalf("%s --dry-run made mutating calls: %v", fl.Name, fk.Mutating())
	}

	fk = fl.Setup()

	res := Run(t, fk, opts, append(fl.Args, "--confirm", token)...)
	if res.Err != nil {
		t.Fatalf("%s confirmed: exit %d: %v\n%s", fl.Name, res.Code, res.Err, res.Stderr)
	}

	if got := fk.Mutating(); strings.Join(got, "\n") != strings.Join(fl.WantMutating, "\n") {
		t.Fatalf("%s mutating calls\n--- want\n%s\n--- got\n%s", fl.Name, strings.Join(fl.WantMutating, "\n"), strings.Join(got, "\n"))
	}

	if fl.WantStatus != "" {
		Want(t, fl.Name+" status", Doc(t, res.Out)["status"], any(fl.WantStatus))
	}

	fk = fl.Setup()
	forged := token[:len(token)-1] + flip(token[len(token)-1])

	if res := Run(t, fk, opts, append(fl.Args, "--confirm", forged)...); res.Code != 6 || !onlyPreflight(fk, fl.Preflight) {
		t.Fatalf("%s with a forged token: exit %d, mutating %v; want exit 6 and none", fl.Name, res.Code, fk.Mutating())
	}
}

// onlyPreflight reports whether the non-GET calls are the preflight ones.
func onlyPreflight(fk *Fake, preflight []string) bool {
	return strings.Join(fk.Mutating(), "\n") == strings.Join(preflight, "\n")
}

func flip(c byte) string {
	if c == '0' {
		return "1"
	}

	return "0"
}
