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

package redact

import (
	"strings"
	"unicode/utf8"
)

// NewlineMarker replaces line breaks inside untrusted single-line text, so a
// server string can never inject a fake "Hint:" line (SEC-10).
const NewlineMarker = "⏎"

// Sanitize makes untrusted server text safe to print on a terminal or to hand
// to an agent as a single line. It removes ANSI CSI and OSC sequences, C0
// controls except tab, DEL, C1 controls and every invisible rune (IsInvisible:
// bidi controls, zero-width characters, soft hyphen, invisible operators, tag
// characters), replaces line breaks (CR, LF, U+2028, U+2029) with
// NewlineMarker and invalid UTF-8 with U+FFFD.
func Sanitize(s string) string {
	if s == "" {
		return s
	}

	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")

	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i = skipEscape(s, i)

			continue
		}

		r, size := utf8.DecodeRuneInString(s[i:])
		i += size

		switch {
		case r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029:
			b.WriteString(NewlineMarker)
		case r == '\t':
			b.WriteRune(r)
		case isControlOrBidi(r):
			// dropped
		default:
			b.WriteRune(r)
		}
	}

	return b.String()
}

func isControlOrBidi(r rune) bool {
	switch {
	case r < 0x20, r == 0x7f:
		return true
	case r >= 0x80 && r <= 0x9f:
		return true
	}

	// Zero-width characters also split a secret so the pattern rule
	// misses it.
	return IsInvisible(r)
}

// skipEscape returns the index just past the escape sequence starting at i.
func skipEscape(s string, i int) int {
	if i+1 >= len(s) {
		return len(s)
	}

	switch s[i+1] {
	case '[': // CSI: parameters then one final byte in 0x40-0x7e.
		j := i + 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}

		return min(j+1, len(s))
	case ']', 'P', '_', '^', 'X': // OSC/DCS/APC/PM/SOS: until BEL or ST (ESC \).
		j := i + 2
		for j < len(s) {
			if s[j] == 0x07 {
				return j + 1
			}

			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}

			j++
		}

		return len(s)
	default: // Two-byte escape.
		return i + 2
	}
}

// Truncate caps s at maxRunes runes. When it cuts, the last rune of the cap
// is an ellipsis, so the result never exceeds maxRunes.
func Truncate(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}

	if maxRunes <= 0 {
		return ""
	}

	runes := []rune(s)

	return string(runes[:maxRunes-1]) + "…"
}
