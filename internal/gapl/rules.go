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

package gapl

import (
	"fmt"
	"regexp"
	"strings"
)

// Severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Rule ids.
const (
	RuleDisplayNameGroup = "GAPL-001"
	RuleInventedAction   = "GAPL-002"
	RuleInMCPServer      = "GAPL-003"
	RuleUnless           = "GAPL-004"
	RuleForbidHasGuard   = "GAPL-005"
	RuleNumericContext   = "GAPL-006"
	RuleBroadGroupPermit = "GAPL-007"
	RuleCatalogToolID    = "GAPL-008"
	RuleTemplateSlot     = "GAPL-009"
	RuleUnscopedPermit   = "GAPL-010"
)

// Rule describes one lint rule. VerifiedOn names the server version the
// rule's premise was checked on.
type Rule struct {
	ID         string `json:"id"`
	Severity   string `json:"severity"`
	Summary    string `json:"summary"`
	VerifiedOn string `json:"verifiedOn"`
	check      func(s statement, emit emitFunc)
}

type emitFunc func(at token, message, fix string)

// rules is the rule table, in id order. A rule never names any policy
// language other than GAPL.
var rules = []Rule{
	{
		ID: RuleDisplayNameGroup, Severity: SeverityError, VerifiedOn: "authz 3.25.3",
		Summary: "Group reference that is not a group id (a display name matches nothing)",
		check:   checkDisplayNameGroup,
	},
	{
		ID: RuleInventedAction, Severity: SeverityError, VerifiedOn: "authz 1.2.0",
		Summary: "Invented action such as Action::\"invoke\" (the action is the server-prefixed tool name)",
		check:   checkInventedAction,
	},
	{
		ID: RuleInMCPServer, Severity: SeverityWarning, VerifiedOn: "authz 1.2.0",
		Summary: "resource in MCPServer::\"…\" does not match a tool call",
		check:   checkInMCPServer,
	},
	{
		ID: RuleUnless, Severity: SeverityError, VerifiedOn: "authz 1.2.0",
		Summary: "The unless keyword is not part of GAPL",
		check:   checkUnless,
	},
	{
		ID: RuleForbidHasGuard, Severity: SeverityError, VerifiedOn: "authz 3.25.3",
		Summary: "forbid guarded by `context has …`: omitting the attribute skips the forbid (fails open)",
		check:   checkForbidHasGuard,
	},
	{
		ID: RuleNumericContext, Severity: SeverityWarning, VerifiedOn: "authz 1.2.0",
		Summary: "Numeric comparison on a context value that may arrive as a string",
		check:   checkNumericContext,
	},
	{
		ID: RuleBroadGroupPermit, Severity: SeverityWarning, VerifiedOn: "authz 1.2.0",
		Summary: "Group-wide permit on every action and resource with no `resource is MCPTool` guard",
		check:   checkBroadGroupPermit,
	},
	{
		ID: RuleCatalogToolID, Severity: SeverityWarning, VerifiedOn: "aim 6.0.0",
		Summary: "MCPTool::\"mcp-tool.…\" is a catalog id, not the gateway's tool reference",
		check:   checkCatalogToolID,
	},
	{
		ID: RuleTemplateSlot, Severity: SeverityError, VerifiedOn: "authz 3.25.3",
		Summary: "Template slot (?principal, ?resource): the server refuses templates",
		check:   checkTemplateSlot,
	},
	{
		ID: RuleUnscopedPermit, Severity: SeverityError, VerifiedOn: "authz 3.25.3",
		Summary: "Unconditional permit(principal, action, resource), or one whose condition is always true: allows everything",
		check:   checkUnscopedPermit,
	},
}

// Rules returns the rule table (id, severity, summary, verified-on).
func Rules() []Rule {
	out := make([]Rule, len(rules))
	copy(out, rules)

	return out
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// entityRefs calls fn for every Type::"id" reference in toks; at is the
// string token.
func entityRefs(toks []token, fn func(typ token, id token, i int)) {
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].Kind == tokIdent && toks[i+1].is(tokPunct, "::") && toks[i+2].Kind == tokString {
			fn(toks[i], toks[i+2], i)
		}
	}
}

// GAPL-001. Group entities are keyed by id (a UUID on 3.25.3, verified
// live), so a display name silently matches nothing.
func checkDisplayNameGroup(s statement, emit emitFunc) {
	entityRefs(s.Tokens, func(typ, id token, _ int) {
		if typ.Text == "Group" && !uuidRE.MatchString(id.Text) {
			emit(id, fmt.Sprintf("Group::%q is not a group id: groups are matched by id, so a display name matches nothing (silent default-deny)", id.Text),
				"use the group's entityId (gctl ai authz entity list --type Group)")
		}
	})
}

// inventedActions never name an action: the action is the server-prefixed
// tool name on an MCP tool call.
var inventedActions = map[string]bool{
	"invoke": true, "list": true, "read": true, "call": true, "execute": true,
	"tools/call": true, "tools/list": true,
}

// GAPL-002.
func checkInventedAction(s statement, emit emitFunc) {
	entityRefs(s.Tokens, func(typ, id token, _ int) {
		if typ.Text == "Action" && inventedActions[strings.ToLower(id.Text)] {
			emit(id, fmt.Sprintf("Action::%q is not an action the gateway sends: on an MCP tool call the action is the server-prefixed tool name", id.Text),
				"use Action::\"<server>.<tool>\", or leave action unconstrained")
		}
	})
}

// GAPL-003.
func checkInMCPServer(s statement, emit emitFunc) {
	t := s.Tokens
	for i := 0; i+3 < len(t); i++ {
		if t[i].is(tokIdent, "resource") && t[i+1].is(tokIdent, "in") && t[i+2].is(tokIdent, "MCPServer") && t[i+3].is(tokPunct, "::") {
			emit(t[i+1], "resource in MCPServer::\"…\" does not match a tool call",
				"use resource == MCPTool::\"<server>.<tool>\" (or resource == MCPServer::\"mcp.<studio>\")")
		}
	}
}

// GAPL-004.
func checkUnless(s statement, emit emitFunc) {
	for _, c := range s.conditions() {
		if c.Keyword.Text == "unless" {
			emit(c.Keyword, "unless is not part of GAPL", "rewrite the clause as when { !(…) }")
		}
	}
}

// GAPL-005. An error (N-2, safest default until decided): the forbid is
// skipped when the attribute is omitted, so the request is permitted. On
// authz 3.25.3 an unguarded forbid fails open the same way (its condition
// errors and the policy does not apply), so the fix is at the PEP, not in
// dropping the guard.
func checkForbidHasGuard(s statement, emit emitFunc) {
	eff, ok := s.effect()
	if !ok || eff.Text != "forbid" {
		return
	}

	for _, c := range s.conditions() {
		if c.Keyword.Text != "when" || !containsPunct(c.Body, "&&") {
			continue
		}

		for i := 0; i+1 < len(c.Body); i++ {
			if c.Body[i].is(tokIdent, "context") && c.Body[i+1].is(tokIdent, "has") {
				emit(c.Body[i+1], "forbid guarded by `context has …`: a request that omits the attribute skips the forbid and is permitted (fails open)",
					"make the PEP always send the attribute (normalise an omitted argument to the upstream's default); "+
						"dropping the guard does not help, a forbid whose condition errors does not apply either")
			}
		}
	}
}

func containsPunct(toks []token, p string) bool {
	for _, t := range toks {
		if t.is(tokPunct, p) {
			return true
		}
	}

	return false
}

var comparisons = map[string]bool{"<": true, "<=": true, ">": true, ">=": true}

// GAPL-006.
func checkNumericContext(s statement, emit emitFunc) {
	for _, c := range s.conditions() {
		b := c.Body
		for i := 0; i < len(b); i++ {
			if !b[i].is(tokIdent, "context") {
				continue
			}

			// context . a [. b …]
			j := i + 1
			for j+1 < len(b) && b[j].is(tokPunct, ".") && b[j+1].Kind == tokIdent {
				j += 2
			}

			if j == i+1 {
				continue
			}

			after := j < len(b) && b[j].Kind == tokPunct && comparisons[b[j].Text] && j+1 < len(b) && b[j+1].Kind == tokNumber
			before := i >= 2 && b[i-1].Kind == tokPunct && comparisons[b[i-1].Text] && b[i-2].Kind == tokNumber

			if after || before {
				emit(b[i], "numeric comparison on a context value: a value that arrives as a string makes the comparison error, and the policy then does not apply",
					"make the PEP send a number (a JSON number survives; a numeric string is not converted)")
			}
		}
	}
}

// GAPL-007.
func checkBroadGroupPermit(s statement, emit emitFunc) {
	eff, ok := s.effect()
	if !ok || eff.Text != "permit" {
		return
	}

	sc, _ := s.scope()
	// principal in Group :: "…" , action , resource
	if len(sc) != 9 || !sc[0].is(tokIdent, "principal") || !sc[1].is(tokIdent, "in") || !sc[2].is(tokIdent, "Group") ||
		!sc[3].is(tokPunct, "::") || sc[4].Kind != tokString || !sc[5].is(tokPunct, ",") || !sc[6].is(tokIdent, "action") ||
		!sc[7].is(tokPunct, ",") || !sc[8].is(tokIdent, "resource") {
		return
	}

	for _, c := range s.conditions() {
		for i := 0; i+2 < len(c.Body); i++ {
			if c.Body[i].is(tokIdent, "resource") && c.Body[i+1].is(tokIdent, "is") && c.Body[i+2].is(tokIdent, "MCPTool") {
				return
			}
		}
	}

	emit(eff, "group-wide permit on every action and resource: when AGENT policies exist it also permits Agent:: resources",
		"add when { resource is MCPTool } (or scope the resource)")
}

// GAPL-008.
func checkCatalogToolID(s statement, emit emitFunc) {
	entityRefs(s.Tokens, func(typ, id token, _ int) {
		if typ.Text == "MCPTool" && strings.HasPrefix(id.Text, "mcp-tool.") {
			emit(id, fmt.Sprintf("MCPTool::%q is a catalog id: the gateway sends the tool as <server>.<tool>", id.Text),
				"use the tool's authPolicyRef form MCPTool::\"<server>.<tool>\"")
		}
	})
}

// GAPL-009.
func checkTemplateSlot(s statement, emit emitFunc) {
	for _, t := range s.Tokens {
		if t.Kind == tokSlot {
			emit(t, fmt.Sprintf("template slot %s: the server refuses policy templates", t.Text), "replace the slot with a concrete entity reference")
		}
	}
}

// GAPL-010.
func checkUnscopedPermit(s statement, emit emitFunc) {
	eff, ok := s.effect()
	if !ok || eff.Text != "permit" {
		return
	}

	sc, _ := s.scope()
	if len(sc) != 5 || !sc[0].is(tokIdent, "principal") || !sc[1].is(tokPunct, ",") || !sc[2].is(tokIdent, "action") ||
		!sc[3].is(tokPunct, ",") || !sc[4].is(tokIdent, "resource") {
		return
	}

	// A condition that holds for every request (when { true }, when { 1 == 1 },
	// an empty body, `… || true`) leaves the permit unconditional.
	for _, c := range s.conditions() {
		want := truthTrue
		if c.Keyword.Text == "unless" {
			want = truthFalse
		}

		if constTruth(c.Body) != want {
			return
		}
	}

	emit(eff, "unconditional permit(principal, action, resource) allows every request",
		"scope the principal, action or resource, or add a when clause (gctl refuses it unless --allow-broad-permit)")
}
