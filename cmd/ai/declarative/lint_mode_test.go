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

package declarative

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// failOpenAPI holds a deny flow whose condition the gateway reads as text.
const failOpenAPI = `kind: ApiV4Definition
hrid: api-1
name: api-1
type: PROXY
flows: [{name: deny, selectors: [{type: CONDITION, condition: "{!(#request.headers['x'] != null)}"}]}]
`

// diff plans every item, even when one fails the client lint, then exits
// 7; nothing is written.
func TestDiffKeepsGoingPastLintErrors(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc, "b.yaml": failOpenAPI})

	r := runCmd(t, newStore().client(), "json", nil, "diff", "-f", dir)
	if r.code() != clierr.CodeInvalid || len(r.mutating()) != 0 {
		t.Fatalf("diff: %v writes %v", r.err, r.mutating())
	}

	res := decodeResult(t, r.stdout())
	sum, _ := res["summary"].(map[string]any)
	items, _ := res["items"].([]any)

	if sum["blocked"] != 1.0 || sum["create"] != 2.0 || len(items) != 2 {
		t.Fatalf("summary %v, %d items", sum, len(items))
	}

	if !strings.Contains(r.stdout(), `"rule": "APPLY-010"`) || !strings.Contains(clierr.Classify(r.err).Hint, "every item was planned") {
		t.Fatalf("stdout %s\nerr %v", r.stdout(), r.err)
	}

	// --lint=warn: the same set is a plain diff.
	w := runCmd(t, newStore().client(), "json", nil, "diff", "-f", dir, "--lint=warn")
	if w.err != nil || !strings.Contains(w.stdout(), `"accepted": true`) || !strings.Contains(w.stdout(), `"blocked": 0`) {
		t.Fatalf("diff --lint=warn: %v\n%s", w.err, w.stdout())
	}
}

// apply stops before any request on a lint error; --lint=warn lets the item
// through as dangerous, and a literal secret stays an error.
func TestApplyLintWarn(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.yaml": failOpenAPI})

	r := runCmd(t, newStore().client(), "json", nil, "apply", "-f", dir, "--dry-run")
	if r.code() != clierr.CodeInvalid || len(r.rec.Calls()) != 0 {
		t.Fatalf("apply: %v calls %v", r.err, r.rec.Calls())
	}

	w := runCmd(t, newStore().client(), "json", nil, "apply", "-f", dir, "--dry-run", "--lint=warn")
	if w.err != nil || len(w.mutating()) != 1 {
		t.Fatalf("apply --lint=warn: %v writes %v", w.err, w.mutating())
	}

	res := decodeResult(t, w.stdout())
	if res["tier"] != "dangerous" || !strings.Contains(w.stdout(), "--lint=warn accepts APPLY-010") {
		t.Fatalf("tier %v\n%s", res["tier"], w.stdout())
	}

	secret := writeFiles(t, map[string]string{"c.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: c\n" +
		"strategy: BEARER\ncredentials: {type: bearer, token: synthetic-literal-value}\n"})

	s := runCmd(t, newStore().client(), "json", nil, "apply", "-f", secret, "--dry-run", "--lint=warn")
	if s.code() != clierr.CodeInvalid || !strings.Contains(s.stdout(), `"rule": "APPLY-005"`) || len(s.rec.Calls()) != 0 {
		t.Fatalf("literal secret under --lint=warn: %v %s", s.err, s.stdout())
	}

	bad := runCmd(t, newStore().client(), "json", nil, "diff", "-f", dir, "--lint=off")
	if bad.code() != clierr.CodeUsage || len(bad.rec.Calls()) != 0 {
		t.Fatalf("--lint=off: %v", bad.err)
	}
}
