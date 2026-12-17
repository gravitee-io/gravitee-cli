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
	"strings"
	"testing"
	"unicode/utf8"

	"gravitee.io/gctl/internal/redact"
)

// SEC3-R3-01: a registered secret placed across the 500-rune serverMessage
// cap leaks no prefix of itself: the known-secrets scrub runs before the cut.
func TestServerMessageScrubsKnownSecretAcrossTheCap(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const secret = "synthetic-token-ABCDEFGHIJKLMNOP" // synthetic, 32 characters

	redact.RegisterKnown(secret)

	for _, lead := range []int{MaxServerMessage - 20, MaxServerMessage - 6, MaxServerMessage - 1, MaxServerMessage + 5} {
		msg := strings.Repeat("a", lead) + secret + " tail"
		ce := Classify(apiErr(400, `{"message":"`+msg+`"}`))

		if n := utf8.RuneCountInString(ce.ServerMessage); n > MaxServerMessage {
			t.Errorf("lead %d: serverMessage has %d runes, cap %d", lead, n, MaxServerMessage)
		}

		for k := redact.MinTrailingPrefix; k <= len(secret); k++ {
			if strings.Contains(ce.ServerMessage, secret[:k]) {
				t.Errorf("lead %d: serverMessage leaks the first %d characters of the secret", lead, k)

				break
			}
		}
	}
}

// Defence in depth: text a server already cut in the middle of a known
// secret ends with a prefix of it, which the full-value scrub cannot match.
func TestServerMessageMasksATrailingPrefixOfAKnownSecret(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const secret = "synthetic-token-QRSTUVWXYZ012345" // synthetic

	redact.RegisterKnown(secret)

	for _, msg := range []string{
		"token rejected: " + secret[:10],                            // server-side cut, short text
		strings.Repeat("b", 600) + " " + secret,                     // the secret lies past the cap
		strings.Repeat("c", MaxServerMessage-12) + secret[:11] + "", // cut lands inside the secret
	} {
		ce := Classify(apiErr(400, `{"message":"`+msg+`"}`))

		if strings.Contains(ce.ServerMessage, secret[:redact.MinTrailingPrefix]) {
			t.Errorf("serverMessage keeps a prefix of the secret (length %d)", utf8.RuneCountInString(ce.ServerMessage))
		}

		if n := utf8.RuneCountInString(ce.ServerMessage); n > MaxServerMessage {
			t.Errorf("serverMessage has %d runes, cap %d", n, MaxServerMessage)
		}
	}
}

// Review V-06: a prefix of a known secret followed by more server text (the
// server cut the token and went on) is masked when it has 8 or more
// characters, wherever it sits.
func TestServerMessageMasksAKnownPrefixMidText(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const secret = "synthetic-token-MIDTEXT0123456789" // synthetic

	redact.RegisterKnown(secret)

	for k := redact.MinInnerPrefix; k < len(secret); k++ {
		for _, msg := range []string{
			"token " + secret[:k] + " is not valid for this org",
			secret[:k] + "... rejected",
			"a " + secret[:k] + ", and again " + secret[:k] + " later",
		} {
			ce := Classify(apiErr(400, `{"message":"`+msg+`"}`))

			if strings.Contains(ce.ServerMessage, secret[:redact.MinInnerPrefix]) {
				t.Errorf("prefix length %d: serverMessage keeps the start of the secret", k)
			}

			if !strings.Contains(ce.ServerMessage, redact.Mask) {
				t.Errorf("prefix length %d: nothing masked", k)
			}
		}
	}

	// Ordinary text that shares fewer than 8 leading characters stays.
	ce := Classify(apiErr(400, `{"message":"synthesis data is not valid"}`))
	if ce.ServerMessage != "synthesis data is not valid" {
		t.Fatalf("serverMessage = %q, want the text unchanged", ce.ServerMessage)
	}
}
