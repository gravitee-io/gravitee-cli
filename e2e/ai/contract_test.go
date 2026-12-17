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
//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// ctrLeaf is the part of `gctl commands --json` the contract test uses.
type ctrLeaf struct {
	Path     string   `json:"path"`
	Args     string   `json:"args"`
	Tier     string   `json:"tier"`
	Examples []string `json:"examples"`
	Hidden   bool     `json:"hidden"`
	Stub     bool     `json:"stub"`
}

// ctrPlaceholderRE is a documented placeholder (<apiId>, <id> …); the test
// swaps it for an id no object on the stack has, so the leaf reads the
// stack and stops at a 404 or at its confirmation gate.
var ctrPlaceholderRE = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9-]*>`)

// ctrArgv is the leaf's first example as argv (no binary, no -o, no
// --yes/--confirm/--dry-run), placeholders replaced.
func ctrArgv(l ctrLeaf) []string {
	for _, ex := range l.Examples {
		fields := strings.Fields(ex)

		start := -1

		for i, f := range fields {
			if f == "gctl" {
				start = i

				break
			}
		}

		if start < 0 || strings.ContainsAny(ex, "'\"$`") {
			continue
		}

		var argv []string

		for i := start + 1; i < len(fields); i++ {
			f := fields[i]

			switch f {
			case "|", "<", ">", ">>", "&&", ";", "\\":
				i = len(fields)

				continue
			case "-o", "--output", "--confirm":
				i++

				continue
			case "--yes", "--dry-run":
				continue
			}

			argv = append(argv, ctrPlaceholderRE.ReplaceAllString(f, "00000000-0000-4000-8000-0000000000aa"))
		}

		if strings.HasPrefix(strings.Join(argv, " "), l.Path) {
			return argv
		}
	}

	argv := strings.Fields(l.Path)
	for range strings.Fields(l.Args) {
		argv = append(argv, "00000000-0000-4000-8000-0000000000aa")
	}

	return argv
}

// ctrNonPersisting are the checks a plan may POST before its gate (the
// non-persisting routes the fence admits in nonpersist mode).
var ctrNonPersisting = regexp.MustCompile(`/(_verify/[a-z-]+|_import/preview|_parse|_parseCard|validate|impact|_search|search|filters/resolve)$|/analytics/(measures|facets|time-series)$`)

// TestContractEveryWriteLeafUnconfirmedSendsNothing (06 §7.9, WP8R1-F3):
// against the live stack, on a protected context, every visible W and D ai
// leaf run with its documented example and no confirm token sends no
// mutating request (blocked or forwarded). Only server dry runs and the
// non-persisting checks may be POSTed; a success must be a no-op.
func TestContractEveryWriteLeafUnconfirmedSendsNothing(t *testing.T) {
	requireLive(t)

	if proxy.mode != modeNonpersist && proxy.mode != modeWrite {
		t.Skip("pending G0-nonpersist: plans POST their non-persisting checks (path availability) before the gate")
	}

	r := runCLI(t, "CTR", CLIOpts{NoCreds: true}, "gctl", "commands", "--json", "--prefix", "ai")

	var leaves []ctrLeaf
	if err := json.Unmarshal([]byte(r.Stdout), &leaves); err != nil || len(leaves) < 400 {
		t.Fatalf("commands --json: %d leaves, %v", len(leaves), err)
	}

	dir := t.TempDir()
	checked, gated := 0, 0

	for _, l := range leaves {
		if l.Hidden || l.Stub || l.Tier == "read" {
			continue
		}

		checked++

		if ctrCheckLeaf(t, l, dir) {
			gated++
		}
	}

	t.Logf("CTR: %d W/D leaves run unconfirmed on a protected context, %d reached the confirmation gate, 0 mutating requests", checked, gated)

	if checked < 200 || gated < 10 {
		t.Fatalf("checked %d leaves, %d gated: the test lost its bite", checked, gated)
	}

	assertNoFenceBlocks(t)
}

// ctrCheckLeaf runs one W/D leaf unconfirmed on a protected context and
// reports whether it reached the confirmation gate.
func ctrCheckLeaf(t *testing.T, l ctrLeaf, dir string) bool {
	t.Helper()

	mark := len(requestsOf(t))
	res := runCLI(t, "CTR", CLIOpts{Dir: dir, Env: map[string]string{"GCTL_PROTECTED": "1"}}, "gctl",
		append(append([]string{"ai"}, ctrArgv(l)[1:]...), "-o", "json")...)

	for i, rec := range requestsOf(t) {
		if i < mark || rec.Method == http.MethodGet || strings.Contains(rec.Query, "dryRun=true") ||
			rec.Method == http.MethodPost && ctrNonPersisting.MatchString(rec.Path) {
			continue
		}

		t.Errorf("%s: sent %s %s unconfirmed (blocked %v)", l.Path, rec.Method, rec.Path, rec.Blocked)
	}

	noop := strings.Contains(res.Stdout, `"unchanged"`) || strings.Contains(res.Stdout, `"exists"`) ||
		strings.Contains(res.Stdout, `"changed": false`)
	if res.Code == 0 && !noop {
		t.Errorf("%s: exit 0 without a confirm token on a protected context", l.Path)
	}

	return res.Code == 2 && strings.Contains(res.Stderr, "confirmation required")
}
