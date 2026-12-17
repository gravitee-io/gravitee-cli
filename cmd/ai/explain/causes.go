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

package explain

// Cause is the likely-cause line of an explanation. Code and Text always come
// from the constant table below, never from server text (SEC-10): a hostile
// errorKey or rule name can select an entry, but cannot reach the output
// through it. Evidence names the result fields the entry was chosen from.
type Cause struct {
	Code     string   `json:"code"`
	Text     string   `json:"text"`
	Evidence []string `json:"evidence"`
}

// Evidence field paths, as they appear in the result.
const (
	evErrorKey   = "log.errorKey"
	evStatus     = "log.status"
	evWarnings   = "log.warnings"
	evDecision   = "authz.decisions[].decision"
	evRules      = "authz.decisions[].matchedRules"
	evGeneration = "authz.decisions[].policyGeneration"
)

// Cause codes.
const (
	CausePlanUnresolvable    = "PLAN_UNRESOLVABLE"
	CauseAuthzForbid         = "AUTHZ_FORBID"
	CauseAuthzNotApplicable  = "AUTHZ_NOT_APPLICABLE"
	CauseAuthzNoPolicy       = "AUTHZ_NOT_APPLICABLE_GENERATION_1"
	CauseAuthzNoDecision     = "AUTHZ_NO_DECISION_RECORD"
	CauseAuthzFiltered       = "AUTHZ_FILTERED"
	CauseConnectionRefused   = "UPSTREAM_CONNECTION_REFUSED"
	CauseRateLimited         = "RATE_LIMITED"
	CauseGuardrailBlocked    = "GUARDRAIL_BLOCKED"
	CauseMCPACL              = "MCP_ACL_REFUSED"
	CauseUpstreamMCPAuth     = "UPSTREAM_MCP_AUTH_REFUSED"
	CauseGatewayInternal     = "GATEWAY_INTERNAL_ERROR"
	CauseNoErrorRecorded     = "NO_ERROR_RECORDED"
	CauseSucceededWithWarns  = "SUCCEEDED_WITH_WARNINGS"
	CauseUnknown             = "NO_KNOWN_CAUSE"
	gaplAuthzErrorKey        = "GAPL_AUTHZ"
	decisionForbid           = "FORBID"
	decisionNotApplicable    = "NOT_APPLICABLE"
	generationWithoutPolicy  = "1"
	planUnresolvableErrorKey = "GATEWAY_PLAN_UNRESOLVABLE"
)

// causeText is the constant table: one fixed sentence per code, each worded
// "check X".
var causeText = map[string]string{
	CausePlanUnresolvable: "No plan of the API accepted the request. Check each plan's security type and selectionRule " +
		"against the credential the client sends (API key header, JWT or OAuth2 token, or none).",
	CauseAuthzForbid: "An explicit GAPL forbid rule matched. Check the rules whose effect is FORBID in " +
		"authz.decisions[].matchedRules.",
	CauseAuthzNotApplicable: "No GAPL policy applied, so the default deny refused the call. Check that a PDP serves " +
		"this target, that Gamma is enabled on the gateway, and that the policy's entity ids match the subject, action " +
		"and resource.",
	CauseAuthzNoPolicy: "No GAPL policy applied, so the default deny refused the call, and the PDP was at " +
		"policyGeneration 1, where it may hold no policy. Check that the policies were deployed to the PDP that serves " +
		"this target, that Gamma is enabled on the gateway, and that the entity ids are right.",
	CauseAuthzNoDecision: "The GAPL authorization policy refused the call, but no decision record was found for this " +
		"request. Check the decision log of the API ('observe decisions') and that decision records reach the " +
		"observability store.",
	CauseAuthzFiltered: "The call succeeded, but GAPL refused some of what it covered (for example tools hidden from " +
		"tools/list). Check the rules whose effect is FORBID in authz.decisions[].matchedRules.",
	CauseConnectionRefused: "The gateway could not connect to the upstream endpoint. Check the endpoint URL and the " +
		"network of the gateway (not of the control plane).",
	CauseRateLimited: "A rate limit or quota was reached. Check the rate-limit, quota and token rate-limit policies " +
		"of the plan and its flows.",
	CauseGuardrailBlocked: "A guardrail refused the content. Check the guardrail policy attached to the API and its " +
		"threshold.",
	CauseMCPACL: "The MCP ACL policy refused the method or the tool. Check the ACL rules of the MCP proxy.",
	CauseUpstreamMCPAuth: "The upstream MCP server refused the gateway's credentials. Check the upstream " +
		"authentication of the MCP proxy (token, OAuth client or the user's linked account).",
	CauseGatewayInternal: "The gateway failed while it handled the request. Check the gateway's own logs at this " +
		"time for this transaction id.",
	CauseNoErrorRecorded: "No error was recorded. A policy whose condition never matched (fail open) would look the " +
		"same: check the conditions of the flows and plans that should have applied.",
	CauseSucceededWithWarns: "The request succeeded with warnings. Check log.warnings.",
	CauseUnknown:            "No known cause for this error. Check log.errorKey and the full log ('observe log get').",
}

// errorKeyCauses maps a gateway errorKey to its cause code.
var errorKeyCauses = map[string]string{
	planUnresolvableErrorKey:            CausePlanUnresolvable,
	"GATEWAY_CLIENT_CONNECTION_REFUSED": CauseConnectionRefused,
	"RATE_LIMIT_TOO_MANY_REQUESTS":      CauseRateLimited,
	"GUARDRAIL_BLOCKED":                 CauseGuardrailBlocked,
	"MCP_ACL_POLICY_INTERRUPT":          CauseMCPACL,
	"UPSTREAM_MCP_AUTH_REFUSED":         CauseUpstreamMCPAuth,
	"internal_error":                    CauseGatewayInternal,
}

func newCause(code string, evidence ...string) Cause {
	return Cause{Code: code, Text: causeText[code], Evidence: evidence}
}

// likelyCause picks the table entry for a log and its decisions.
func likelyCause(l Log, a Authz) Cause {
	forbid, notApplicable, generation1 := false, false, false

	for _, d := range a.Decisions {
		switch d.Decision {
		case decisionForbid:
			forbid = true
		case decisionNotApplicable:
			notApplicable = true
			generation1 = generation1 || d.PolicyGeneration == generationWithoutPolicy
		}
	}

	success := l.Status >= 200 && l.Status < 300

	switch {
	case success && forbid:
		return newCause(CauseAuthzFiltered, evStatus, evDecision, evRules)
	case success && l.ErrorKey == "" && len(l.Warnings) == 0:
		return newCause(CauseNoErrorRecorded, evStatus, evErrorKey, evWarnings)
	case success && l.ErrorKey == "":
		return newCause(CauseSucceededWithWarns, evStatus, evWarnings)
	case forbid:
		return newCause(CauseAuthzForbid, evDecision, evRules)
	case notApplicable && generation1:
		return newCause(CauseAuthzNoPolicy, evDecision, evGeneration)
	case notApplicable:
		return newCause(CauseAuthzNotApplicable, evDecision)
	case l.ErrorKey == gaplAuthzErrorKey:
		return newCause(CauseAuthzNoDecision, evErrorKey)
	}

	if code, ok := errorKeyCauses[l.ErrorKey]; ok {
		return newCause(code, evErrorKey)
	}

	return newCause(CauseUnknown, evErrorKey, evStatus)
}
