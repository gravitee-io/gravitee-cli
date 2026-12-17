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
	"regexp"
	"strings"

	"gravitee.io/gctl/internal/redact"
)

// Expression Language lint of flow/step conditions and plan selection
// rules (a lightweight lint, not an EL parser). The
// server dry run accepts any string there; at runtime a condition the
// gateway cannot evaluate to a boolean skips its flow or step, so a deny
// rule fails open (live 4.14: "Invalid boolean value '{!(...'").
//
//   - APPLY-010: not one EL template the gateway evaluates: the whole value
//     must be {#...}, {(...)} or {T(...)} (spaces after the brace allowed),
//     with balanced quotes, braces, parentheses and brackets. {!(...)} is
//     text to the gateway. Error on a condition (fails open), warning on a
//     selection rule (the plan is not selected).
//   - APPLY-011: an unknown root (#foo): the gateway has no such variable.
//   - APPLY-012: #request.method.name() fails on 4.14 (use toString()).
//     APPLY-011 and APPLY-012 make the evaluation fail: an error on a
//     condition (fails open, as APPLY-010), a warning on a selection rule.
//   - APPLY-014: a condition with no comparison, boolean operator or call
//     (a bare property access such as {#request.headers['x']}): the gateway
//     needs a boolean ("Invalid boolean value") and skips the flow or step
//     otherwise. A warning: a context attribute can hold a boolean.
//   - APPLY-013: a JWT plan's selectionRule that reads JWT claims: claims
//     are extracted after plan selection, so the rule fails (EL1012E) and
//     every call gets 401.

// elKinds hold gateway flows or plans.
var elKinds = map[string]bool{"ApiV4Definition": true, "McpProxy": true, "SharedPolicyGroup": true}

// conditionKeys hold a flow, selector or step condition.
var conditionKeys = map[string]bool{"condition": true, "messageCondition": true}

// elRoots are the variables and functions the gateway's EL context knows.
var elRoots = map[string]bool{
	"request": true, "response": true, "context": true, "api": true, "properties": true, "dictionaries": true,
	"endpoints": true, "node": true, "subscription": true, "message": true, "messages": true, "jwt": true,
	"this": true, "root": true, "jsonPath": true, "xpath": true, "parameters": true, "plan": true,
	"application": true, "env": true, "secrets": true,
}

var (
	elRootRE   = regexp.MustCompile(`#([A-Za-z_][A-Za-z0-9_]*)`)
	methodName = regexp.MustCompile(`#request\.method\.name\(\)`)
)

func lintEL(d *Doc) []Finding {
	if !elKinds[d.Kind] {
		return nil
	}

	var out []Finding

	walkConditions(d.Body, "", func(path, v string) {
		out = append(out, lintExpression(d, path, v, true)...)
	})

	plans, _ := d.Body["plans"].([]any)
	for i, p := range plans {
		pm, _ := p.(map[string]any)

		rule, _ := pm["selectionRule"].(string)
		if rule == "" {
			continue
		}

		path := "/plans/" + itoa(i) + "/selectionRule"
		out = append(out, lintExpression(d, path, rule, false)...)

		if securityType(pm) == "JWT" && readsClaims(rule) {
			out = append(out, Finding{Rule: "APPLY-013", Severity: SeverityWarning, Source: d.Source,
				Message: path + " reads JWT claims on a JWT plan: claims are extracted after plan selection, so the rule " +
					"fails (EL1012E) and every call gets 401; check iss/aud in a flow with a CONDITION selector and a deny step " +
					"(see 'gctl apim api update --help')"})
		}
	}

	return out
}

// walkConditions calls fn for each string under a condition key, outside
// policy configurations.
func walkConditions(v any, path string, fn func(path, value string)) {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			p := path + "/" + escapePointer(k)
			if s, ok := t[k].(string); ok && conditionKeys[k] && s != "" {
				fn(p, s)

				continue
			}

			// A policy's own configuration is the policy's schema, not a
			// flow or step condition.
			if k == "configuration" {
				continue
			}

			walkConditions(t[k], p, fn)
		}
	case []any:
		for i, c := range t {
			walkConditions(c, path+"/"+itoa(i), fn)
		}
	}
}

func readsClaims(rule string) bool {
	return strings.Contains(rule, "jwt.claims") || strings.Contains(rule, "#jwt")
}

// lintExpression checks one condition (failOpen) or selection rule.
func lintExpression(d *Doc, path, v string, failOpen bool) []Finding {
	if v == "true" || v == "false" {
		return nil
	}

	var out []Finding

	if why := templateProblem(v); why != "" {
		sev, effect := SeverityWarning, "the plan is never selected"
		if failOpen {
			sev, effect = SeverityError, "the gateway cannot evaluate it, skips the flow or step and logs only an EL error, so a deny rule fails open"
		}

		out = append(out, Finding{Rule: "APPLY-010", Severity: sev, Source: d.Source,
			Message: path + " is not one EL template (the whole value must be {#...}, {(...)} or {T(...)}): " + why + "; " +
				effect + "; value starts " + quoteStart(v)})

		return out
	}

	sev, effect := SeverityWarning, ""
	if failOpen {
		sev, effect = SeverityError, ": the evaluation fails, so the gateway skips the flow or step and a deny rule fails open"
	}

	for _, root := range unknownRoots(v) {
		out = append(out, Finding{Rule: "APPLY-011", Severity: sev, Source: d.Source,
			Message: path + " uses #" + redact.Sanitize(root) + ", which is not a gateway EL variable: it evaluates to nothing" + effect})
	}

	if methodName.MatchString(v) {
		out = append(out, Finding{Rule: "APPLY-012", Severity: sev, Source: d.Source,
			Message: path + " calls #request.method.name(), which fails on the gateway: use #request.method.toString()" + effect})
	}

	if failOpen && !looksBoolean(v) {
		out = append(out, Finding{Rule: "APPLY-014", Severity: SeverityWarning, Source: d.Source,
			Message: path + " has no comparison, boolean operator or call: a value that is not a boolean " +
				"(\"Invalid boolean value\") skips the flow or step, so a deny rule fails open; compare it, " +
				"e.g. {#request.headers['x'] != null}"})
	}

	return out
}

// boolHints are the operators and literals that make an EL expression
// (quoted strings removed) look like it yields a boolean.
var boolHints = []string{
	"==", "!=", "<", ">", "!", "&&", "||", "?", "(", " and ", " or ", " not ", " matches ", " instanceof ",
	" between ", " eq ", " ne ", " lt ", " gt ", " le ", " ge ", "true", "false",
}

// looksBoolean holds when the template has a comparison, a boolean
// operator, a call or a boolean literal outside quoted strings.
func looksBoolean(v string) bool {
	inner := " " + unquoted(strings.TrimSuffix(strings.TrimPrefix(v, "{"), "}")) + " "

	for _, h := range boolHints {
		if strings.Contains(inner, h) {
			return true
		}
	}

	return false
}

// templateStart is how the gateway's EL engine recognises a template: an
// opening brace, optional spaces, then #, ( or T( (it rewrites that start
// to its {# prefix). Anything else, {!(...)} included, stays literal text.
var templateStart = regexp.MustCompile(`^\{ *(#|\(|T\()`)

// templateProblem returns why v is not one EL template the gateway can
// evaluate, or "" when it is: v must start as templateStart says, the
// brace that opens it must close at the last character, and quotes,
// parentheses and brackets must balance (quoted EL strings do not count).
func templateProblem(v string) string {
	if !templateStart.MatchString(v) {
		return "it does not start with {#, {( or {T( (leading text or space, or {!...}), so the gateway reads it as text"
	}

	var (
		stack []rune
		quote rune
	)

	closing := map[rune]rune{'}': '{', ')': '(', ']': '['}

	for i, r := range v {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '{' || r == '(' || r == '[':
			stack = append(stack, r)
		case closing[r] != 0:
			if len(stack) == 0 || stack[len(stack)-1] != closing[r] {
				return "unbalanced " + string(r)
			}

			stack = stack[:len(stack)-1]
			if len(stack) == 0 && i != len(v)-1 {
				return "text follows the closing brace"
			}
		}
	}

	switch {
	case quote != 0:
		return "an unterminated quoted string"
	case len(stack) > 0:
		return "unbalanced " + string(stack[len(stack)-1])
	}

	return ""
}

// unknownRoots lists the #names outside quoted strings that the gateway's
// EL context does not know, once each.
func unknownRoots(v string) []string {
	clean := unquoted(v)

	var out []string

	seen := map[string]bool{}

	for _, m := range elRootRE.FindAllStringSubmatch(clean, -1) {
		if !elRoots[m[1]] && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}

	return out
}

// unquoted returns v without its single-quoted EL strings.
func unquoted(v string) string {
	var b strings.Builder

	quoted := false

	for _, r := range v {
		if r == '\'' {
			quoted = !quoted

			continue
		}

		if !quoted {
			b.WriteRune(r)
		}
	}

	return b.String()
}

// quoteStart shows the first characters of an expression, sanitised.
func quoteStart(v string) string {
	const n = 12

	r := []rune(v)
	if len(r) > n {
		r = r[:n]
	}

	return "'" + redact.Sanitize(string(r)) + "'"
}
