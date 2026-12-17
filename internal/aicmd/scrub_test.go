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

package aicmd

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

// TestScrubServerEcho is the SEC-03 echo test: a value gctl sent in a
// secret-keyed field comes back in a 400 body plain, JSON-escaped and
// URL-encoded, and none of the three forms reaches the output streams in any
// format.
func TestScrubServerEcho(t *testing.T) {
	t.Cleanup(ResetSecrets)

	secret := `s3cr3t/"quoted"&<more>`
	RegisterSecret(secret)

	jsonEscaped := `s3cr3t/\"quoted\"\u0026\u003cmore\u003e`
	jsonEscapedNoHTML := `s3cr3t/\"quoted\"&<more>`
	urlEncoded := url.QueryEscape(secret)

	body := `{"http_status":400,"message":"bad token ` + jsonEscaped + ` in https://x.example.com/?t=` + urlEncoded + `"}`
	ce := clierr.Classify(client.MapHTTPError(400, []byte(body)))

	for _, format := range []string{"json", "yaml", "table"} {
		var buf bytes.Buffer
		if err := clierr.Render(NewScrubWriter(&buf), ce, format); err != nil {
			t.Fatal(err)
		}

		out := buf.String()
		for _, form := range []string{secret, jsonEscaped, jsonEscapedNoHTML, urlEncoded, "s3cr3t"} {
			if strings.Contains(out, form) {
				t.Errorf("%s output leaks form %q:\n%s", format, form, out)
			}
		}
	}
}

func TestScrubWriterIsIdempotentAndIgnoresShortValues(t *testing.T) {
	t.Cleanup(ResetSecrets)

	RegisterSecret("abc")
	RegisterSecret("********")

	var buf bytes.Buffer

	w := NewScrubWriter(&buf)
	if NewScrubWriter(w) != w {
		t.Fatal("double wrapping must return the same writer")
	}

	_, _ = w.Write([]byte("abc ********"))

	if buf.String() != "abc ********" {
		t.Fatalf("short values or the mask were scrubbed: %q", buf.String())
	}
}

func TestCellSanitises(t *testing.T) {
	if got := Cell("x\nHint: y\x1b[2J"); got != "x⏎Hint: y" {
		t.Fatalf("Cell() = %q", got)
	}
}

// F3: a server value that already holds the JSON-escaped echo is escaped
// again by gctl's JSON output; that double-escaped form is scrubbed too.
func TestScrubDoubleEscapedEcho(t *testing.T) {
	t.Cleanup(ResetSecrets)

	const secret = "synthetic-tok/XYZ<&>\"q" // synthetic

	RegisterSecret(secret)

	for _, once := range jsonForms(secret) {
		for _, twice := range jsonForms(once) {
			if got := ScrubString(`{"v": "` + twice + `"}`); strings.Contains(got, "synthetic-tok") {
				t.Errorf("double-escaped form %q survived: %s", twice, got)
			}
		}
	}

	doc, err := EncodeJSON(map[string]string{"v": jsonForms(secret)[1]})
	if err != nil {
		t.Fatal(err)
	}

	if got := ScrubString(string(doc)); strings.Contains(got, "synthetic-tok") {
		t.Errorf("EncodeJSON of an escaped echo survived scrubbing: %s", got)
	}
}

// jsonForms returns s escaped as the inside of a JSON string, with and
// without HTML escaping (the forms the registry in internal/redact builds).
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
