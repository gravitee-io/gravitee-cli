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

package clierr

import (
	"regexp"

	"gravitee.io/gctl/internal/redact"
)

// MaxServerMessage caps the untrusted serverMessage field (SEC-03).
const MaxServerMessage = 500

// Sanitize strips control, escape and bidi characters from untrusted text.
func Sanitize(s string) string {
	return redact.Sanitize(s)
}

// cleanServerText prepares server-supplied text for the envelope: redacted,
// sanitised, scrubbed of known secrets and capped. It is never placed in
// message or hint.
//
// Redaction runs both before and after sanitising: the first pass sees
// "Bearer\n<token>" while the separator is still whitespace, the second sees
// a secret that a control, escape or zero-width character had split and that
// sanitising reassembled. The known-secrets scrub (the context token, values
// gctl sent) runs on the whole text too. Truncation comes last, so it never
// cuts a secret in half before a rule sees it (review SEC3-R3-01); and a
// trailing run that is the start of a known secret (text the server already
// cut) is masked after it. A run of 8 or more characters that starts a known
// secret is masked wherever it sits (review V-06: a server that echoes a cut
// token and goes on writing).
func cleanServerText(s string) string {
	if s == "" {
		return ""
	}

	clean := redact.ScrubKnownString(redact.String(redact.Sanitize(redact.ScrubKnownString(redact.String(s)))))
	clean = redact.MaskKnownPrefixes(clean)

	return redact.MaskTrailingKnownPrefix(redact.Truncate(clean, MaxServerMessage), MaxServerMessage)
}

// cleanLocalText is cleanServerText for gctl-side error text that may embed
// data (a decode error, a cobra error quoting an argument). It goes into
// message, so it gets the same treatment.
func cleanLocalText(s string) string {
	return cleanServerText(s)
}

// technicalCodeRE is the shape of a server technical code: a short
// identifier. Anything else is server prose and is dropped (SEC-03).
var technicalCodeRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func cleanTechnicalCode(s string) string {
	if technicalCodeRE.MatchString(s) {
		return s
	}

	return ""
}
