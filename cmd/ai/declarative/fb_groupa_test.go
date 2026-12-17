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
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

const severeAPIDoc = `kind: ApiV4Definition
hrid: api-1
name: Orders
plans: [{hrid: p, name: p, security: {type: NOT_A_SECURITY_TYPE}}]
`

// envelopeDetails renders err as the JSON error envelope and returns its
// details.
func envelopeDetails(t *testing.T, err error) map[string]any {
	t.Helper()

	ce, ok := clierr.As(err)
	if !ok {
		t.Fatalf("not a clierr: %v", err)
	}

	b, _ := json.Marshal(clierr.ToEnvelope(ce))

	var env struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}

	if json.Unmarshal(b, &env) != nil || env.Error.Details == nil {
		t.Fatalf("envelope without details: %s", b)
	}

	return env.Error.Details
}

// FB-21: a severe server finding is in error.details.findings (kind, hrid,
// name, message), not only in the stdout document.
func TestSevereFindingsAreInTheErrorEnvelope(t *testing.T) {
	st := newStore()
	c := st.client()
	c.PutFunc = func(p string, body any) ([]byte, error) {
		return []byte(`{"hrid":"api-1","errors":{"severe":["plans[0].security.type: Unexpected value 'NOT_A_SECURITY_TYPE'"],"warning":[]}}`), nil
	}

	r := runCmd(t, c, "json", nil, "apply", "-f", writeFiles(t, map[string]string{"a.yaml": severeAPIDoc}), "--dry-run")
	if r.code() != clierr.CodeInvalid {
		t.Fatalf("exit %v: %v", r.code(), r.err)
	}

	found, _ := envelopeDetails(t, r.err)["findings"].([]any)
	if len(found) != 1 {
		t.Fatalf("findings = %v", found)
	}

	f, _ := found[0].(map[string]any)
	if f["kind"] != "ApiV4Definition" || f["hrid"] != "api-1" || f["name"] != "Orders" || f["origin"] != "server" ||
		!strings.Contains(fmt.Sprint(f["message"]), "NOT_A_SECURITY_TYPE") {
		t.Fatalf("finding = %v", f)
	}
}

// FB-21: a client lint error carries its findings in the envelope too.
func TestLintErrorsAreInTheErrorEnvelope(t *testing.T) {
	st := newStore()
	doc := "kind: ApiV4Definition\nhrid: api-1\nname: x\nendpointGroups: [{name: g, endpoints: [{name: g}]}]\n"

	r := runCmd(t, st.client(), "json", nil, "diff", "-f", writeFiles(t, map[string]string{"a.yaml": doc}))
	if r.code() != clierr.CodeInvalid {
		t.Fatalf("exit %v: %v", r.code(), r.err)
	}

	found, _ := envelopeDetails(t, r.err)["findings"].([]any)
	f, _ := found[0].(map[string]any)

	if len(found) != 1 || f["rule"] != "APPLY-001" || f["origin"] != "lint" || f["severity"] != "error" {
		t.Fatalf("findings = %v", found)
	}
}

const keptRuleAPIDoc = `kind: ApiV4Definition
hrid: api-1
name: Orders
plans: [{hrid: p, name: p, security: {type: KEY_LESS}, validation: AUTO}]
`

// SEC-4: the server keeps a plan's selectionRule the manifest omits. The
// diff has no change, but the gateway still enforces the rule, so the CI
// drift gate (--exit-code) exits 10 and names the path; without
// --exit-code the diff exits 0.
func TestDiffExitCodeFailsOnSecurityRelevantUnmanagedFields(t *testing.T) {
	st := newStore()
	st.objects["apis/api-1"] = map[string]any{"hrid": "api-1", "name": "Orders", "plans": []any{map[string]any{
		"hrid": "p", "name": "p", "security": map[string]any{"type": "KEY_LESS"}, "validation": "AUTO",
		"selectionRule": "{#request.headers['x'] != null}",
	}}}
	dir := writeFiles(t, map[string]string{"a.yaml": keptRuleAPIDoc})

	if r := runCmd(t, st.client(), "json", nil, "diff", "-f", dir); r.err != nil {
		t.Fatalf("diff: %v", r.err)
	}

	r := runCmd(t, st.client(), "json", nil, "diff", "-f", dir, "--exit-code")
	if r.code() != clierr.CodeFindings || len(r.mutating()) != 0 || !strings.Contains(r.err.Error(), "security-relevant") {
		t.Fatalf("diff --exit-code: %v (%v) writes %v", r.code(), r.err, r.mutating())
	}

	if got := fmt.Sprint(envelopeDetails(t, r.err)["unmanaged"]); got != "[ApiV4Definition/api-1: /plans/0/selectionRule]" {
		t.Fatalf("details.unmanaged = %s", got)
	}

	// Declared: nothing is unmanaged, exit 0.
	declared := strings.Replace(keptRuleAPIDoc, "validation: AUTO}", "validation: AUTO, selectionRule: \"{#request.headers['x'] != null}\"}", 1)
	if r := runCmd(t, st.client(), "json", nil, "diff", "-f", writeFiles(t, map[string]string{"a.yaml": declared}), "--exit-code"); r.err != nil {
		t.Fatalf("declared rule: %v", r.err)
	}
}
