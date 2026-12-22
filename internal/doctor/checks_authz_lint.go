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

package doctor

import (
	"encoding/json"
	"fmt"

	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/gapl"
)

// policyStatusDeployed is the status of a policy the PDP enforces.
const policyStatusDeployed = "DEPLOYED"

func init() {
	register(Check{
		ID: "AI-AUTHZ-003", Severity: SeverityError, Title: "Deployed GAPL policies pass lint", Requires: []string{"authz"},
		Description: "Every DEPLOYED GAPL policy passes the GAPL lint rules (GAPL-001 to GAPL-010) with the findings of " +
			"`gctl ai authz lint --all-deployed`: one finding per lint result, error or warning as the rule says.",
		Run: checkAuthzLint,
	})
}

// deployedPolicy is the part of a GAPL policy the lint reads.
type deployedPolicy struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	PolicyType string `json:"policyType"`
	PolicyText string `json:"policyText"`
}

// checkAuthzLint is I1: the same sources and the same rule filter as `authz
// lint --all-deployed`, so on a live stack both report the same policies,
// rules and positions. GAPL-007 (a group-wide permit) only matters when an
// AGENT policy is deployed, and is dropped otherwise, as lint does. The
// finding message names the rule and its position, never policy text (a lint
// message can quote entity ids from the policy); the evidence keys carry the
// rule id, their values the position (counts only).
func checkAuthzLint(e *Env) []Finding {
	c, _ := Lookup("AI-AUTHZ-003")

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read GAPL policies")}
	}

	page, err := e.ext.DoctorPolicies()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	var deployed []deployedPolicy

	agent := false

	for _, raw := range page.Items {
		var p deployedPolicy
		if json.Unmarshal(raw, &p) != nil || p.Status != policyStatusDeployed {
			continue
		}

		agent = agent || p.PolicyType == "AGENT"
		deployed = append(deployed, p)
	}

	if len(deployed) == 0 {
		return []Finding{pass(c, "no GAPL policy is deployed")}
	}

	summaries := map[string]string{}
	for _, r := range gapl.Rules() {
		summaries[r.ID] = r.Summary
	}

	known := knownGroups(e, deployed)

	var out []Finding

	for _, p := range deployed {
		for _, fd := range gapl.DropKnownGroups(gapl.Lint(p.PolicyText), known) {
			if fd.Rule == gapl.RuleBroadGroupPermit && !agent {
				continue
			}

			severity := SeverityWarning
			if fd.Severity == gapl.SeverityError {
				severity = SeverityError
			}

			out = append(out, fail(c, severity,
				fmt.Sprintf("%s at %d:%d: %s", fd.Rule, fd.Line, fd.Col, summaries[fd.Rule]),
				&Resource{Kind: "AuthzPolicy", ID: p.ID, Name: p.Name},
				map[string]any{"policyText.lint." + fd.Rule + ".line": fd.Line, "policyText.lint." + fd.Rule + ".col": fd.Col},
				[]string{"gctl", "ai", "authz", "lint", "--all-deployed"},
				[]string{"gctl", "ai", "authz", "lint", "--policy", "{id}"}, p.ID))
		}
	}

	if len(out) == 0 {
		return []Finding{pass(c, plural(len(deployed), "deployed GAPL policy passes", "deployed GAPL policies pass")+" lint")}
	}

	return out
}

// knownGroups returns the entityIds of the stored groups, read only when a
// deployed policy names a group whose id is not a UUID (GAPL-001). Groups
// that cannot be read give nil: every finding stays, as in `authz lint`.
func knownGroups(e *Env, deployed []deployedPolicy) map[string]bool {
	named := false
	for _, p := range deployed {
		named = named || gapl.Has(gapl.Lint(p.PolicyText), gapl.RuleDisplayNameGroup)
	}

	if !named {
		return nil
	}

	page, err := e.ext.DoctorGroups()
	if err != nil {
		return nil
	}

	return gamma.EntityIDs(page)
}
