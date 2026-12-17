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
	"bytes"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// MinKnownLength is the shortest value registered as a known secret; shorter
// values would scrub ordinary text.
const MinKnownLength = 6

// MinInnerPrefix is the shortest prefix of a known secret that
// MaskKnownPrefixes masks anywhere in a text (review V-06). It is longer than
// MinTrailingPrefix: a short run inside text is more likely to be a word.
const MinInnerPrefix = 8

// MinTrailingPrefix is the shortest trailing prefix of a known secret that
// MaskTrailingKnownPrefix masks after a cut.
const MinTrailingPrefix = 4

// known is the per-process set of values gctl holds as secrets: the context
// token and every value it sends in a secret-keyed field (SEC-03). It lives
// here, not in the printer, so that server text is scrubbed of them before
// it is truncated (review SEC3-R3-01): a scrub that runs after a cut cannot
// match the cut half of a secret.
var known = struct {
	forms map[string]bool
	mu    sync.RWMutex
}{forms: map[string]bool{}}

// RegisterKnown adds a secret value. Its plain, JSON-escaped, URL-encoded
// and YAML single-quoted forms are all scrubbed.
func RegisterKnown(s string) {
	if len(s) < MinKnownLength || s == Mask {
		return
	}

	known.mu.Lock()
	defer known.mu.Unlock()

	for _, form := range knownForms(s) {
		if len(form) >= MinKnownLength {
			known.forms[form] = true
		}
	}
}

// ResetKnown forgets every registered secret (tests only).
func ResetKnown() {
	known.mu.Lock()
	defer known.mu.Unlock()

	known.forms = map[string]bool{}
}

// knownForms lists the forms of s that may reach a stream: plain,
// URL-encoded, YAML single-quoted, JSON-escaped (with and without HTML
// escaping), and the JSON escape of each of those, which is how gctl's own
// JSON output prints a server value that already held an escaped echo.
func knownForms(s string) []string {
	// YAML's single-quoted style doubles every quote.
	forms := []string{s, url.QueryEscape(s), url.PathEscape(s), strings.ReplaceAll(s, "'", "''")}
	forms = append(forms, jsonForms(s)...)

	for _, f := range append([]string(nil), forms...) {
		forms = append(forms, jsonForms(f)...)
	}

	return forms
}

// jsonForms returns s escaped as the inside of a JSON string, with and
// without HTML escaping.
func jsonForms(s string) []string {
	var forms []string

	for _, escapeHTML := range []bool{false, true} {
		var buf bytes.Buffer

		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(escapeHTML)

		if err := enc.Encode(s); err == nil {
			quoted := bytes.TrimSpace(buf.Bytes())
			forms = append(forms, string(quoted[1:len(quoted)-1]))
		}
	}

	return forms
}

// sortedKnown returns the registered forms, longest first, so a form that
// contains another is replaced whole.
func sortedKnown() []string {
	known.mu.RLock()
	defer known.mu.RUnlock()

	forms := make([]string, 0, len(known.forms))
	for f := range known.forms {
		forms = append(forms, f)
	}

	sort.Slice(forms, func(i, j int) bool {
		if len(forms[i]) != len(forms[j]) {
			return len(forms[i]) > len(forms[j])
		}

		return forms[i] < forms[j]
	})

	return forms
}

// ScrubKnown replaces every registered secret form in b with the mask.
func ScrubKnown(b []byte) []byte {
	for _, f := range sortedKnown() {
		b = bytes.ReplaceAll(b, []byte(f), []byte(Mask))
	}

	return b
}

// ScrubKnownString is ScrubKnown for strings.
func ScrubKnownString(s string) string {
	forms := sortedKnown()
	for _, f := range forms {
		s = strings.ReplaceAll(s, f, Mask)
	}

	return s
}

// MaskTrailingKnownPrefix masks the end of s when it is a prefix of
// MinTrailingPrefix or more characters of a registered secret form, before
// an optional trailing ellipsis. It is the defence in depth after a cut:
// text that a server (or gctl) truncated in the middle of a secret no longer
// holds the whole value, so ScrubKnown cannot see it. The result is at most
// maxRunes runes when s was (maxRunes <= 0: no cap).
func MaskTrailingKnownPrefix(s string, maxRunes int) string {
	body, ellipsis := strings.CutSuffix(s, "…")
	if !ellipsis {
		body = s
	}

	best := 0

	for _, f := range sortedKnown() {
		for k := min(len(f)-1, len(body)); k >= MinTrailingPrefix && k > best; k-- {
			if strings.HasSuffix(body, f[:k]) {
				best = k

				break
			}
		}
	}

	if best == 0 {
		return s
	}

	head, tail := body[:len(body)-best], Mask
	if ellipsis {
		tail += "…"
	}

	if maxRunes > 0 {
		room := maxRunes - utf8.RuneCountInString(tail)
		if runes := []rune(head); room >= 0 && len(runes) > room {
			head = string(runes[:room])
		}
	}

	return head + tail
}

// MaskKnownPrefixes masks every run of MinInnerPrefix or more characters
// that is the start of a registered secret form, wherever it sits in s. A
// server that echoes a cut token and then goes on ("token abcd1234… is
// invalid for this org") leaves such a run mid-text, where neither the
// whole-value scrub nor MaskTrailingKnownPrefix sees it (review V-06).
func MaskKnownPrefixes(s string) string {
	for _, f := range sortedKnown() {
		if len(f) <= MinInnerPrefix {
			continue
		}

		head := f[:MinInnerPrefix]
		if !strings.Contains(s, head) {
			continue
		}

		var b strings.Builder

		rest := s

		for {
			i := strings.Index(rest, head)
			if i < 0 {
				b.WriteString(rest)

				break
			}

			k := MinInnerPrefix
			for k < len(f) && i+k < len(rest) && rest[i+k] == f[k] {
				k++
			}

			b.WriteString(rest[:i])
			b.WriteString(Mask)
			rest = rest[i+k:]
		}

		s = b.String()
	}

	return s
}
