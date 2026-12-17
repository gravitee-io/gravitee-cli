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
	"net/url"
	"strings"
	"testing"
)

// SEC-03: a registered secret is scrubbed in each form a stream can carry;
// short values and the mask itself are never registered.
func TestKnownSecretsAreScrubbedInEveryForm(t *testing.T) {
	t.Cleanup(ResetKnown)

	secret := `p&ss"w/rd'x<y>1`
	RegisterKnown(secret)
	RegisterKnown("short")
	RegisterKnown(Mask)

	for name, text := range map[string]string{
		"plain":       "token " + secret + " end",
		"url query":   "a=" + url.QueryEscape(secret),
		"url path":    "/x/" + url.PathEscape(secret),
		"yaml quoted": "'" + strings.ReplaceAll(secret, "'", "''") + "'",
		"json":        `{"v":"p&ss\"w/rd'x<y>1"}`,
		"json html":   `{"v":"p\u0026ss\"w/rd'x\u003cy\u003e1"}`,
	} {
		if got := ScrubKnownString(text); strings.Contains(got, "w/rd") || !strings.Contains(got, Mask) {
			t.Errorf("%s: %q", name, got)
		}

		if got := string(ScrubKnown([]byte(text))); strings.Contains(got, "w/rd") {
			t.Errorf("%s (bytes): %q", name, got)
		}
	}

	if got := ScrubKnownString("a short word"); got != "a short word" {
		t.Errorf("a short value was registered: %q", got)
	}

	ResetKnown()

	if got := ScrubKnownString(secret); got != secret {
		t.Fatal("ResetKnown kept a secret")
	}
}

func TestMaskTrailingKnownPrefix(t *testing.T) {
	t.Cleanup(ResetKnown)
	RegisterKnown("abcdefghijklmnop")

	for in, want := range map[string]string{
		"token abcdefg…": "token " + Mask + "…",
		"token abcdefg":  "token " + Mask,
		"token abc…":     "token abc…",
		"nothing here":   "nothing here",
	} {
		if got := MaskTrailingKnownPrefix(in, 0); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}

	// The cap keeps the result within maxRunes.
	in := "0123456789 abcdefgh…"
	if got := MaskTrailingKnownPrefix(in, 14); len([]rune(got)) > 14 || !strings.HasSuffix(got, Mask+"…") {
		t.Errorf("capped: %q", got)
	}
}

func TestMaskKnownPrefixes(t *testing.T) {
	t.Cleanup(ResetKnown)
	RegisterKnown("abcdefghijklmnop")
	RegisterKnown("short6")

	got := MaskKnownPrefixes("token abcdefghij… is invalid, and abcdefghijklmnop too")
	if strings.Contains(got, "abcdefgh") || strings.Count(got, Mask) != 2 {
		t.Fatalf("inner prefixes: %q", got)
	}

	if got := MaskKnownPrefixes("abcdefg is only seven"); got != "abcdefg is only seven" {
		t.Fatalf("a run below the minimum was masked: %q", got)
	}
}

func TestIsReferenceAndIsInvisible(t *testing.T) {
	for s, want := range map[string]bool{
		"secret://vault/x": true, "secret://a b": false, "{#context.attributes['k']}": true,
		"plain": false, "{#'x'}tail": false,
	} {
		if IsReference(s) != want {
			t.Errorf("IsReference(%q) = %v", s, !want)
		}
	}

	for _, r := range []rune{0x202a, 0x2066, 0x200e, 0x061c, 0x200b, 0xfeff, 0x180e, 0x2028, 0x00ad, 0x2062, 0xe0041} {
		if !IsInvisible(r) {
			t.Errorf("IsInvisible(%U) = false", r)
		}
	}

	for _, r := range []rune{'a', ' ', 0x00e9, 0x4e2d} {
		if IsInvisible(r) {
			t.Errorf("IsInvisible(%U) = true", r)
		}
	}
}
