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

package authz

import (
	"sort"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// commitNote says what gctl cannot see after a deploy: the management API
// does not expose the generation a gateway's PDP has committed.
const commitNote = "gctl cannot see when a gateway's PDP commits the new generation (the management API does not " +
	"expose it): confirm enforcement with 'gctl ai authz check' and 'gctl ai doctor --check AI-AUTHZ-001'; a gateway " +
	"needs Gamma enabled (gravitee_gamma_enabled=true) to run the PDP"

// unservedTargets returns the targets of a policy that no PDP serves (no
// PDP has that targetPdpId; '*' needs any PDP), sorted. A target
// "<targetPdpId>@<tag>" names the PDP by the part before the '@' (the tag
// picks the gateways that run it). A policy without targets, or a PDP
// list that cannot be read, gives nil: the check is best effort and never
// blocks a deploy.
func unservedTargets(f *factory.Factory, policy map[string]any) []string {
	targets, _ := stringList(policy["targets"])
	if len(targets) == 0 {
		return nil
	}

	page, err := f.AI().ListAuthzPDPs()
	if err != nil {
		return nil
	}

	served := map[string]bool{}
	for _, raw := range page.Items {
		served[str(object(raw), "targetPdpId")] = true
	}

	var out []string

	for _, t := range targets {
		if t == "*" && len(page.Items) > 0 {
			continue // every PDP serves '*'
		}

		pdpID, _, _ := strings.Cut(t, "@")
		if !served[pdpID] && !containsString(out, t) {
			out = append(out, t)
		}
	}

	sort.Strings(out)

	return out
}

// unservedNote is the plan note for targets no PDP serves.
func unservedNote(missing []string) string {
	return "no PDP serves target " + quoteList(missing) + ": the policy will be DEPLOYED but NOT enforced; create " +
		"one first: " + pdpCreateHint(missing[0])
}

// pdpCreateHint is the command that creates a PDP serving target.
func pdpCreateHint(target string) string {
	target, _, _ = strings.Cut(target, "@")

	t := "<target>"
	if client.ValidatePrintableID(target) == nil && !strings.ContainsAny(target, " '\"") {
		t = target
	}

	return "gctl ai authz pdp create --name " + t + " --target-pdp-id " + t
}

func quoteList(l []string) string {
	q := make([]string, len(l))
	for i, s := range l {
		q[i] = "'" + clierr.Sanitize(s) + "'"
	}

	return strings.Join(q, ", ")
}

// warnUnserved prints the "deployed but not enforced" warning after a
// deploy and returns the extra output fields.
func warnUnserved(f *factory.Factory, missing []string) map[string]any {
	if len(missing) == 0 {
		return nil
	}

	aicmd.NewPrinter(f).Warn("deployed but not enforced: no PDP serves target %s; run '%s'", quoteList(missing), pdpCreateHint(missing[0]))

	return map[string]any{"enforced": false, "unservedTargets": missing}
}
