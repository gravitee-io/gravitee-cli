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

// Package doctor holds the gctl ai doctor checks. This file is the SEC-10
// remediation builder (WP0); the checks themselves arrive with WP1.
package doctor

import (
	"fmt"
	"regexp"
	"strings"

	"gravitee.io/gctl/internal/client"
)

// Remediation is a doctor finding's fix: a gctl command line, and the same
// command as an argv so an agent never passes it through a shell (SEC-10).
type Remediation struct {
	Command string   `json:"remediation"`
	Argv    []string `json:"remediationArgv"`
}

// templateWordRE is the alphabet of a constant template word: a command
// word or a long flag. No spaces, quotes or shell metacharacters.
var templateWordRE = regexp.MustCompile(`^(gctl|[a-z][a-z0-9-]*|--[a-z][a-z0-9-]*)$`)

// placeholder is the template word replaced by the next id.
const placeholder = "{id}"

// BuildRemediation fills a constant template with ids. Every template word
// must be "gctl", a command word, a long flag or the "{id}" placeholder, and
// every id must pass client.ValidatePrintableID, so a server-supplied name
// can never reach a remediation. The template must start with "gctl" and
// have exactly one id per placeholder.
func BuildRemediation(template []string, ids ...string) (Remediation, error) {
	if len(template) == 0 || template[0] != "gctl" {
		return Remediation{}, fmt.Errorf("a remediation template must start with gctl")
	}

	argv := make([]string, 0, len(template))
	next := 0

	for _, word := range template {
		if word == placeholder {
			if next >= len(ids) {
				return Remediation{}, fmt.Errorf("the remediation template has more placeholders than ids")
			}

			if err := client.ValidatePrintableID(ids[next]); err != nil {
				return Remediation{}, fmt.Errorf("invalid remediation id: %w", err)
			}

			argv = append(argv, ids[next])
			next++

			continue
		}

		if !templateWordRE.MatchString(word) {
			return Remediation{}, fmt.Errorf("invalid remediation template word %q", word)
		}

		argv = append(argv, word)
	}

	if next != len(ids) {
		return Remediation{}, fmt.Errorf("the remediation template has fewer placeholders than ids")
	}

	return Remediation{Command: strings.Join(argv, " "), Argv: argv}, nil
}
