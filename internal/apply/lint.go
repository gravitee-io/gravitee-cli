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

	"gravitee.io/gctl/internal/gapl"
	"gravitee.io/gctl/internal/redact"
)

// Severities of a Finding.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// LintOptions change how strict the client lint is.
type LintOptions struct {
	// Protected turns APPLY-005 into an error.
	Protected bool
	// AllowBroadPermit lets an unconditional GAPL permit through (GAPL-010),
	// which makes the plan dangerous.
	AllowBroadPermit bool
	// Warn (--lint=warn) reports lint errors as warnings, so they no longer
	// stop the plan; an item that relies on it is dangerous. A literal
	// secret (APPLY-005) and an unconditional permit (GAPL-010, see
	// AllowBroadPermit) stay errors.
	Warn bool
	// KnownGroups holds the ids of the groups that exist: GAPL-001 is not
	// reported for them. nil reports every readable group id.
	KnownGroups map[string]bool
}

// NamedGroups returns the readable group ids the policies of the set refer
// to (GAPL-001) and the set does not define itself, and the ids it defines.
func NamedGroups(s *Set) (missing, defined map[string]bool) {
	missing, defined = map[string]bool{}, map[string]bool{}

	for _, d := range s.Docs {
		if id, _ := d.Body["entityId"].(string); d.Kind == "AuthzEntity" && d.Body["entityType"] == "Group" && id != "" {
			defined[id] = true
		}
	}

	for _, d := range s.Docs {
		text, _ := d.Body["policyText"].(string)
		if d.Kind != "AuthzPolicy" || text == "" {
			continue
		}

		for _, f := range gapl.DropKnownGroups(gapl.Lint(text), defined) {
			if f.Rule == gapl.RuleDisplayNameGroup {
				missing[f.Entity] = true
			}
		}
	}

	return missing, defined
}

// Lint modes of --lint.
const (
	LintModeError = "error"
	LintModeWarn  = "warn"
)

// strictRules stay errors under --lint=warn.
var strictRules = map[string]bool{"APPLY-005": true, "APPLY-007": true, "GAPL-010": true}

// Lint runs the client rules on one document:
//   - APPLY-001: an endpoint named like its endpoint group (the server dry
//     run misses it; the real apply fails);
//   - APPLY-005: a literal secret in a secret-keyed field (a warning; an
//     error on protected contexts and for the reconcile kinds, whose secrets
//     come only from valueFrom);
//   - APPLY-007 (at plan time, see createRequired): a create without a
//     write-only field it needs (an AuthProfile's credentials);
//   - GAPL rules on an AuthzPolicy's policyText (internal/gapl);
//   - APPLY-010..013 on flow/step conditions and plan selection rules
//     (lint_el.go).
func Lint(d *Doc, opts LintOptions) []Finding {
	var out []Finding

	out = append(out, lintEndpointNames(d)...)
	out = append(out, lintLiteralSecrets(d, opts)...)
	out = append(out, lintGAPL(d, opts)...)
	out = append(out, lintEL(d)...)

	if opts.Warn {
		for i := range out {
			if out[i].Severity == SeverityError && !strictRules[out[i].Rule] {
				out[i].Severity, out[i].Accepted = SeverityWarning, true
				out[i].Message += " (accepted by --lint=warn)"
			}
		}
	}

	return out
}

// acceptedRules lists, once each, the rules of the lint errors that
// --lint=warn turned into warnings.
func acceptedRules(fs []Finding) []string {
	var out []string

	seen := map[string]bool{}

	for _, f := range fs {
		if f.Accepted && !seen[f.Rule] {
			seen[f.Rule] = true
			out = append(out, f.Rule)
		}
	}

	return out
}

func lintEndpointNames(d *Doc) []Finding {
	var out []Finding

	groups, _ := d.Body["endpointGroups"].([]any)
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		gname := nameOf(gm)

		eps, _ := gm["endpoints"].([]any)
		for _, e := range eps {
			if n := nameOf(e); n != "" && n == gname {
				out = append(out, Finding{Rule: "APPLY-001", Severity: SeverityError, Source: d.Source,
					Message: "endpoint group and endpoint are both named " + redact.Sanitize(n) +
						": the server refuses it (api.endpointsGroup.endpoint.name.exists); rename one"})
			}
		}
	}

	return out
}

func lintLiteralSecrets(d *Doc, opts LintOptions) []Finding {
	var out []Finding

	severity := SeverityWarning
	if opts.Protected || d.rec != nil {
		severity = SeverityError
	}

	walkLiterals(d.Body, "", false, func(path, key string, v string, underSecret bool) {
		secret := literalSecret(path, key) || (underSecret && !discriminators[key])
		if !secret || v == "" || redact.IsReference(v) {
			return
		}

		out = append(out, Finding{Rule: "APPLY-005", Severity: severity, Source: d.Source,
			Message: path + " holds a literal secret; use a secret:// reference (or valueFrom {file|env})"})
	})

	if d.rec != nil {
		for _, f := range d.rec.SecretFields {
			if v, ok := d.Body[f]; ok && !onlyValueFromLeaves(v) {
				out = append(out, Finding{Rule: "APPLY-005", Severity: SeverityError, Source: d.Source,
					Message: "/" + f + " must take its secret values from valueFrom {file|env}, never inline"})
			}
		}
	}

	return out
}

// walkLiterals calls fn for each string value, with the map key that holds
// it ("" for a list element) and whether a secret-keyed ancestor holds it
// (a Subscription's apiKeys[].key), skipping valueFrom forms.
func walkLiterals(v any, path string, underSecret bool, fn func(path, key, value string, underSecret bool)) {
	if _, ok := valueFrom(v); ok {
		return
	}

	switch t := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			p := path + "/" + escapePointer(k)
			if s, ok := t[k].(string); ok {
				fn(p, k, s, underSecret)

				continue
			}

			walkLiterals(t[k], p, underSecret || (secretSegment(k) && !discriminators[k]), fn)
		}
	case []any:
		for i, c := range t {
			p := path + "/" + itoa(i)
			if s, ok := c.(string); ok {
				fn(p, "", s, underSecret)

				continue
			}

			walkLiterals(c, p, underSecret, fn)
		}
	}
}

// onlyValueFromLeaves holds when every string leaf under v comes from a
// valueFrom, except type discriminators ("type").
func onlyValueFromLeaves(v any) bool {
	ok := true

	walkLiterals(v, "", false, func(_, key, _ string, _ bool) {
		if key != "type" && key != "strategy" && !strings.EqualFold(key, "headerName") {
			ok = false
		}
	})

	return ok
}

func lintGAPL(d *Doc, opts LintOptions) []Finding {
	if d.Kind != "AuthzPolicy" {
		return nil
	}

	text, _ := d.Body["policyText"].(string)
	if text == "" {
		return nil
	}

	var out []Finding

	for _, f := range gapl.DropKnownGroups(gapl.Lint(text), opts.KnownGroups) {
		sev := f.Severity
		if f.Rule == "GAPL-010" && opts.AllowBroadPermit {
			sev = SeverityWarning
		}

		out = append(out, Finding{Rule: f.Rule, Severity: sev, Source: d.Source,
			Message: redact.Sanitize(f.Message) + " (line " + itoa(f.Line) + ")"})
	}

	return out
}
