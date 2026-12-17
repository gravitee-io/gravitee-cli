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

package apply

import (
	"strings"
	"testing"
)

func elDoc(kind string, body map[string]any) *Doc {
	return &Doc{Kind: kind, Source: "a.yaml#1", Body: body}
}

func rulesOf(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule+":"+f.Severity)
	}

	return strings.Join(out, ",")
}

// a flow condition that is not one EL template fails open, so it is
// a lint error (exit 7 before any request); a selection rule only warns.
func TestELLintFlagsConditionsThatFailOpen(t *testing.T) {
	cases := map[string]struct {
		cond, want string
	}{
		"valid":            {`{#request.headers['X-Tenant'] != null && #request.headers['X-Tenant'][0] == 'a}b'}`, ""},
		"literal true":     {"true", ""},
		"negation outside": {`{!(#context.attributes['jwt.claims']['aud'] == 'x')}`, "APPLY-010:error"},
		"leading space":    {` {#request.method.toString() == 'GET'}`, "APPLY-010:error"},
		"text after":       {`{#true} and more`, "APPLY-010:error"},
		"two templates":    {`{#true}{#false}`, "APPLY-010:error"},
		"unbalanced":       {`{#request.headers['a'] != null`, "APPLY-010:error"},
		"open quote":       {`{#request.headers['a] != null}`, "APPLY-010:error"},
		"stray close":      {`{#a}}`, "APPLY-010:error"},
		"unknown root":     {`{#requset.method.toString() == 'GET' && #requset != null}`, "APPLY-011:error"},
		"root in a string": {`{#request.path == '#nope'}`, ""},
		"method name":      {`{#request.method.name() == 'GET'}`, "APPLY-012:error"},
		"bare property":    {`{#request.headers['x']}`, "APPLY-014:warning"},
		"bare in a string": {`{#request.headers['a == b']}`, "APPLY-014:warning"},
		"call":             {`{#request.headers['x'][0].startsWith('a')}`, ""},
		"word operator":    {`{#request.headers['x'] != null and #request.path matches '/a'}`, ""},
		"secrets root":     {`{#secrets.get('/vault/x') != null}`, ""},
		// The gateway also starts a template at {( and {T( and allows spaces
		// after the brace; these forms come from a real exported environment.
		"paren start":          {`{(#request.pathInfo.startsWith('/orders/') && !#request.pathInfo.contains('/cancel'))}`, ""},
		"double paren":         {`{((#request.pathInfo == '/stock' || #request.pathInfo.startsWith('/stock?')))}`, ""},
		"negation in parens":   {`{(!(#context.attributes['jwt.claims']['roles'] != null && #context.attributes['jwt.claims']['roles'].contains('viewer')))}`, ""},
		"double negation":      {`{(!((#request.pathInfo == '/a' || #request.pathInfo.startsWith('/a?'))))}`, ""},
		"attribute in parens":  {`{(#context.attributes['gravitee.attribute.llm.kind'] == 'PROMPT')}`, ""},
		"multi-line":           {"{(#request.pathInfo.startsWith('/a') &&\n  !#request.pathInfo.contains('/b'))}", ""},
		"space after brace":    {`{ #request.method.toString() == 'GET'}`, ""},
		"type reference":       {`{T(java.lang.Boolean).parseBoolean(#request.headers['x'][0])}`, ""},
		"double-quoted string": {`{#request.path == "a'}b"}`, ""},
		"escaped quote":        {`{#request.path == 'it''s'}`, ""},
		"unbalanced paren":     {`{(#request.path == '/a'}`, "APPLY-010:error"},
		"stray paren":          {`{#request.path == '/a')}`, "APPLY-010:error"},
		"open bracket":         {`{#request.headers['a' != null}`, "APPLY-010:error"},
		"bang start":           {`{!#request.headers['x'].isEmpty()}`, "APPLY-010:error"},
		"no brace":             {`#request.headers['x'] != null`, "APPLY-010:error"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body := obj("flows", []any{obj("name", "f", "selectors", []any{obj("type", "CONDITION", "condition", tc.cond)})})

			if got := rulesOf(lintEL(elDoc("ApiV4Definition", body))); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestELLintScope(t *testing.T) {
	bad := `{!(x)}`

	// Steps, plan flows and message conditions are checked; a policy's own
	// configuration and a non-gateway kind (an Arazzo successCriteria) are not.
	body := obj("flows", []any{obj("request", []any{obj("policy", "p", "condition", bad, "configuration", obj("condition", bad))})},
		"plans", []any{obj("name", "p", "flows", []any{obj("publish", []any{obj("messageCondition", bad)})})})

	fs := lintEL(elDoc("McpProxy", body))
	if rulesOf(fs) != "APPLY-010:error,APPLY-010:error" || !strings.Contains(fs[0].Message, "/flows/0/request/0/condition") ||
		!strings.Contains(fs[0].Message, "fails open") || !strings.Contains(fs[0].Message, "value starts '{!(x)}'") {
		t.Fatalf("findings = %+v", fs)
	}

	if fs := lintEL(elDoc("WorkflowTool", obj("condition", "$statusCode == 200"))); fs != nil {
		t.Fatalf("a workflow tool was linted: %+v", fs)
	}
}

// a JWT plan's selectionRule that reads claims warns; an invalid
// selection rule warns (the plan is not selected: fail closed).
func TestELLintSelectionRules(t *testing.T) {
	body := obj("plans", []any{
		obj("name", "jwt", "security", obj("type", "JWT"), "selectionRule", `{#context.attributes['jwt.claims']['iss'] == 'x'}`),
		obj("name", "key", "security", obj("type", "API_KEY"), "selectionRule", `{#context.attributes['jwt.claims'] != null}`),
		obj("name", "bad", "security", obj("type", "API_KEY"), "selectionRule", `#request.headers['x'] != null`),
		obj("name", "none", "security", obj("type", "JWT")),
	})

	fs := lintEL(elDoc("ApiV4Definition", body))
	if rulesOf(fs) != "APPLY-013:warning,APPLY-010:warning" {
		t.Fatalf("findings = %+v", fs)
	}

	// On a selection rule an unknown root or name() only warns (the plan
	// is not selected: fail closed), and a bare value is not flagged.
	sel := obj("plans", []any{obj("name", "k", "selectionRule", `{#requset.x == 1 && #request.method.name() == 'GET'}`)})
	if got := rulesOf(lintEL(elDoc("ApiV4Definition", sel))); got != "APPLY-011:warning,APPLY-012:warning" {
		t.Fatalf("selection rule findings = %s", got)
	}

	if rulesOf(fs) != "APPLY-013:warning,APPLY-010:warning" {
		t.Fatalf("findings = %+v", fs)
	}

	if !strings.Contains(fs[0].Message, "/plans/0/selectionRule reads JWT claims") || !strings.Contains(fs[1].Message, "never selected") {
		t.Fatalf("messages = %+v", fs)
	}
}

// End to end: a manifest with a fail-open condition fails the client
// lint (exit 7) and sends nothing.
func TestFailOpenConditionStopsThePlan(t *testing.T) {
	e, rec := engineOn(newMemStack())

	set := loadYAML(t, map[string]string{"a.yaml": "kind: ApiV4Definition\nhrid: a-1\nname: a\n" +
		"flows: [{name: deny, selectors: [{type: CONDITION, condition: \"{!(#request.headers['x'] != null)}\"}]}]\n"})

	res := NewResult("ai diff", res0())
	if err := e.Plan(set, res); err == nil || len(rec.Calls()) != 0 {
		t.Fatalf("plan err %v, calls %v", err, rec.Calls())
	}

	if rulesOf(res.Items[0].Lint) != "APPLY-010:error" {
		t.Fatalf("lint = %+v", res.Items[0].Lint)
	}
}

// an unknown root or #request.method.name() on a condition makes the
// evaluation fail (the flow is skipped: fail open), so it stops the plan
// like APPLY-010.
func TestFailingConditionEvaluationStopsThePlan(t *testing.T) {
	for _, cond := range []string{`{#requests.headers['x'][0] == 'y'}`, `{#request.method.name() == 'GET'}`} {
		e, rec := engineOn(newMemStack())

		set := loadYAML(t, map[string]string{"a.yaml": "kind: ApiV4Definition\nhrid: a-1\nname: a\n" +
			"flows: [{name: deny, selectors: [{type: CONDITION, condition: \"" + cond + "\"}]}]\n"})

		res := NewResult("ai diff", res0())
		if err := e.Plan(set, res); err == nil || len(rec.Calls()) != 0 {
			t.Fatalf("%s: plan err %v, calls %v", cond, err, rec.Calls())
		}

		if l := res.Items[0].Lint; len(l) != 1 || l[0].Severity != SeverityError || !strings.Contains(l[0].Message, "fails open") {
			t.Fatalf("%s: lint = %+v", cond, l)
		}
	}
}
