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

// Package gapl lints GAPL policy text statically (no server). The linter is a
// tokenizer plus pattern rules (GAPL-001…010), not a full parser; each rule
// records the server version its premise was verified on. The policy
// language is GAPL; no other name is used.
package gapl

import "sort"

// Finding is one lint result. Line and Col are 1-based (columns count runes).
type Finding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Fix      string `json:"fix,omitempty"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
}

// Lint returns the findings for one policy text, ordered by position then
// rule. The signature is frozen: doctor (I1) and apply (I2) call it.
func Lint(text string) []Finding {
	var out []Finding

	for _, st := range split(lex(text)) {
		for _, r := range rules {
			rule := r
			rule.check(st, func(at token, message, fix string) {
				out = append(out, Finding{
					Rule: rule.ID, Severity: rule.Severity, Message: message, Fix: fix, Line: at.Line, Col: at.Col,
				})
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}

		if out[i].Col != out[j].Col {
			return out[i].Col < out[j].Col
		}

		return out[i].Rule < out[j].Rule
	})

	return out
}

// HasErrors reports whether any finding has error severity, ignoring the
// rules listed in except (for example GAPL-010 under --allow-broad-permit).
func HasErrors(findings []Finding, except ...string) bool {
	skip := map[string]bool{}
	for _, r := range except {
		skip[r] = true
	}

	for _, f := range findings {
		if f.Severity == SeverityError && !skip[f.Rule] {
			return true
		}
	}

	return false
}

// Has reports whether a finding of the rule is present.
func Has(findings []Finding, rule string) bool {
	for _, f := range findings {
		if f.Rule == rule {
			return true
		}
	}

	return false
}
