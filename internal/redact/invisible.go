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
	"fmt"
	"strings"
	"unicode/utf16"

	"gopkg.in/yaml.v3"
)

// IsInvisible reports whether r renders as nothing, or reorders or splits
// the text around it, while still being part of the value (SEC-10): bidi
// controls, zero-width characters, line and paragraph separators, the soft
// hyphen, invisible math operators and Unicode tag characters (which can
// carry a prompt that no terminal shows).
func IsInvisible(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true // bidi embeddings, overrides and isolates
	case r == 0x200e, r == 0x200f, r == 0x061c:
		return true // bidi marks
	case r >= 0x200b && r <= 0x200d, r == 0x2060, r == 0xfeff, r == 0x180e:
		return true // zero-width characters
	case r == 0x2028, r == 0x2029:
		return true // line and paragraph separators
	case r == 0x00ad, r >= 0x2061 && r <= 0x2064:
		return true // soft hyphen, invisible math operators
	case r >= 0xe0000 && r <= 0xe007f:
		return true // tag characters
	}

	return false
}

// HasInvisible reports whether s holds an invisible rune.
func HasInvisible(s string) bool {
	return strings.IndexFunc(s, IsInvisible) >= 0
}

// IsEscaped reports whether structured output writes r as an escape rather
// than raw (SEC-10): every invisible rune, DEL (U+007F) and the C1 controls
// (U+0080 to U+009F). Go's JSON encoder leaves DEL and C1 raw, and a
// terminal that acts on 8-bit C1 controls would run an OSC or CSI sequence
// from them (review SEC3-R3-02). C0 controls are escaped by the encoders.
func IsEscaped(r rune) bool {
	return r == 0x7f || (r >= 0x80 && r <= 0x9f) || IsInvisible(r)
}

// HasEscaped reports whether s holds a rune IsEscaped covers.
func HasEscaped(s string) bool {
	return strings.IndexFunc(s, IsEscaped) >= 0
}

// EscapeInvisibleJSON replaces every rune IsEscaped covers (invisible runes,
// DEL and C1 controls) in encoded JSON with a \uXXXX escape (a surrogate pair above U+FFFF). It is valid because outside
// strings JSON is ASCII, so every such rune is inside a string.
func EscapeInvisibleJSON(b []byte) []byte {
	return escapeInvisible(b, false)
}

// EscapeInvisibleYAML replaces every rune IsEscaped covers in encoded YAML
// with a \uXXXX or \UXXXXXXXX escape. It is valid only after
// QuoteInvisibleYAML put every scalar holding such a rune in the
// double-quoted style.
func EscapeInvisibleYAML(b []byte) []byte {
	return escapeInvisible(b, true)
}

func escapeInvisible(b []byte, yamlStyle bool) []byte {
	if !HasEscaped(string(b)) {
		return b
	}

	var out strings.Builder

	out.Grow(len(b) + 16)

	for _, r := range string(b) {
		switch {
		case !IsEscaped(r):
			out.WriteRune(r)
		case r <= 0xffff:
			fmt.Fprintf(&out, "\\u%04X", r)
		case yamlStyle:
			fmt.Fprintf(&out, "\\U%08X", r)
		default:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&out, "\\u%04X\\u%04X", r1, r2)
		}
	}

	return []byte(out.String())
}

// QuoteInvisibleYAML forces the double-quoted style on every scalar (keys
// included) that holds a rune IsEscaped covers, so EscapeInvisibleYAML may
// escape it.
func QuoteInvisibleYAML(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && HasEscaped(n.Value) {
		n.Style = yaml.DoubleQuotedStyle
	}

	for _, c := range n.Content {
		QuoteInvisibleYAML(c)
	}
}
