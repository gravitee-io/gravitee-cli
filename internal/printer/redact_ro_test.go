// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package printer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

type roCorpusCase struct {
	Name  string          `json:"name"`
	Route string          `json:"route"`
	Input json.RawMessage `json:"input"`
	Keep  []string        `json:"keep"`
}

func loadROCorpus(t *testing.T) []roCorpusCase {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", "ro_corpus.json"))
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Cases []roCorpusCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	if len(doc.Cases) < 8 {
		t.Fatalf("ro corpus has %d cases, want at least 8", len(doc.Cases))
	}

	return doc.Cases
}

func jsonPointer(doc any, ptr string) (any, bool) {
	cur := doc

	for _, tok := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[tok]
			if !ok {
				return nil, false
			}

			cur = v
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}

			cur = node[i]
		default:
			return nil, false
		}
	}

	return cur, true
}

func decodeJSON(t *testing.T, b []byte) any {
	t.Helper()

	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode: %v", err)
	}

	return v
}

// TestROCorpusEveryFormat is the secret corpus test of gctl-ro for every
// product: each response shape goes through a gctl-ro printer in json, yaml
// and id, and through the writer as a raw document (the direct-write path).
// No canary survives, every keep pointer is unchanged, and json and yaml carry
// equal data.
func TestROCorpusEveryFormat(t *testing.T) {
	for _, c := range loadROCorpus(t) {
		t.Run(c.Name, func(t *testing.T) {
			canaries := redact.NewCanaries()

			expanded, err := canaries.Expand(c.Input)
			if err != nil {
				t.Fatal(err)
			}

			before := decodeJSON(t, expanded)

			outs := map[string][]byte{}

			for _, format := range []string{FormatJSON, FormatYAML, FormatID, FormatTable} {
				var buf bytes.Buffer

				p := New(format, NewROWriter(&buf), &bytes.Buffer{}, false, false)
				if err := p.PrintDetail(json.RawMessage(expanded)); err != nil {
					t.Fatalf("%s: %v", format, err)
				}

				outs[format] = buf.Bytes()
			}

			var raw bytes.Buffer
			if _, err := NewROWriter(&raw).Write(append(append([]byte{}, expanded...), '\n')); err != nil {
				t.Fatal(err)
			}

			outs["writer"] = raw.Bytes()

			for name, out := range outs {
				if leaked := canaries.FindIn(string(out)); len(leaked) > 0 {
					t.Errorf("%s: %d canaries survived", name, len(leaked))
				}
			}

			var fromYAML any
			if err := yaml.Unmarshal(outs[FormatYAML], &fromYAML); err != nil {
				t.Fatal(err)
			}

			fromJSON := decodeJSON(t, outs[FormatJSON])
			if !reflect.DeepEqual(normalize(t, fromYAML), fromJSON) {
				t.Error("json and yaml carry different data")
			}

			for _, out := range [][]byte{outs[FormatJSON], outs["writer"]} {
				after := decodeJSON(t, out)

				for _, ptr := range c.Keep {
					b, okB := jsonPointer(before, ptr)
					a, okA := jsonPointer(after, ptr)

					if !okB || !okA || !reflect.DeepEqual(a, b) {
						t.Errorf("keep %s changed: %v -> %v", ptr, b, a)
					}
				}
			}
		})
	}
}

// normalize round-trips a YAML-decoded value through JSON so it compares
// with a JSON-decoded one (int vs float64).
func normalize(t *testing.T, v any) any {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return decodeJSON(t, b)
}

// TestRWPrinterIsUnchanged pins the rw binary: a printer on a plain writer
// prints the data as it is, secrets included (gctl's behaviour is unchanged;
// only gctl-ro wraps its streams).
func TestRWPrinterIsUnchanged(t *testing.T) {
	canaries := redact.NewCanaries()
	secret := canaries.Next()
	doc := map[string]any{"name": "a", "clientSecret": secret}

	var buf bytes.Buffer
	if err := New(FormatJSON, &buf, &buf, false, false).PrintDetail(doc); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(buf.String(), secret) {
		t.Fatal("the rw printer must print what it is given")
	}
}

// TestROOutputWithoutSecretsIsByteIdentical: over-redaction breaks agents, and
// a reorder would break scripts, so output with nothing to mask is exactly
// what gctl prints, in every format.
func TestROOutputWithoutSecretsIsByteIdentical(t *testing.T) {
	type api struct {
		Name    string `json:"name"`
		ID      string `json:"id"`
		Version string `json:"apiVersion"`
		Count   int64  `json:"count"`
	}

	items := []api{{Name: "Weather", ID: "b-2", Version: "1.0", Count: 1700000000000}, {Name: "Pets", ID: "a-1", Version: "2", Count: 3}}
	cols := []Column{{Name: "Name", Value: func(i any) string { s, _ := i.(map[string]any)["name"].(string); return s }}}

	for _, format := range []string{FormatJSON, FormatYAML, FormatID, FormatTable} {
		var rw, ro bytes.Buffer

		if err := New(format, &rw, &rw, false, false).PrintList(items, cols); err != nil {
			t.Fatal(err)
		}

		if err := New(format, NewROWriter(&ro), &ro, false, false).PrintList(items, cols); err != nil {
			t.Fatal(err)
		}

		if rw.String() != ro.String() {
			t.Errorf("%s: gctl-ro output differs without any secret:\n%s\nvs\n%s", format, rw.String(), ro.String())
		}
	}
}

// TestROTableAndIDNeverShowAnAPIKey: the apim api-key list table reads the
// "key" column and -o id falls back to "key"; both see the masked value.
func TestROTableAndIDNeverShowAnAPIKey(t *testing.T) {
	canaries := redact.NewCanaries()
	key := canaries.Next()
	items := []map[string]any{{"key": key, "revoked": false, "expired": false}}
	cols := []Column{{Name: "Key", Value: func(i any) string { s, _ := i.(map[string]any)["key"].(string); return s }}}

	for _, format := range []string{FormatTable, FormatID, FormatJSON, FormatYAML} {
		var ro, rw bytes.Buffer

		if err := New(format, NewROWriter(&ro), &ro, false, false).PrintList(items, cols); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(ro.String(), key) || !strings.Contains(ro.String(), redact.Mask) {
			t.Errorf("%s: gctl-ro output shows the key or lacks the mask: %q", format, ro.String())
		}

		// Control: the same data in gctl shows the key (the test bites).
		if err := New(format, &rw, &rw, false, false).PrintList(items, cols); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(rw.String(), key) {
			t.Errorf("%s: control failed, gctl does not show the key", format)
		}
	}
}

// TestROLineRule covers text written directly to stdout or stderr (not
// through a Printer): a secret-named key's value is masked on a JSON or YAML
// line, and the value patterns apply; other text is untouched.
func TestROLineRule(t *testing.T) {
	canaries := redact.NewCanaries()
	s1, s2, s3 := canaries.Next(), canaries.Next(), canaries.Next()

	masked := []string{
		`  "clientSecret": "` + s1 + `",`,
		`password: ` + s2,
		`- apiKey: "` + s3 + `"`,
		`Authorization: Bearer ` + canaries.Next(),
		`target: https://user:` + canaries.Next() + `@db.example.com/x`,
		`see https://api.example.com/v1?api_key=` + canaries.Next(),
	}

	for _, line := range masked {
		out := string(RedactROText([]byte(line + "\n")))
		if len(canaries.FindIn(out)) > 0 || !strings.HasSuffix(out, "\n") {
			t.Errorf("line not masked: %q -> %q", line, out)
		}
	}

	kept := []string{
		"Token: ",
		"Password for admin: ",
		"NAME     STATUS   KEY",
		"tokenUrl: https://auth.example.com/token",
		`  "apiKeyHeader": "X-Gravitee-Api-Key",`,
		"secret: ********",
		"token: ***abcd",
		`  "token": null,`,
		"Context 'agent' saved (APIM configured). The current context is unchanged; use --context agent.",
		"Showing 1-10 of 42 (page 1/5).",
	}

	for _, line := range kept {
		if out := string(RedactROText([]byte(line))); out != line {
			t.Errorf("line changed: %q -> %q", line, out)
		}
	}
}

// TestROWriterKeepsCompletionScripts: cobra writes completion scripts to the
// command's own writer; even through an ROWriter they come out unchanged.
func TestROWriterKeepsCompletionScripts(t *testing.T) {
	root := &cobra.Command{Use: "gctl-ro"}
	root.AddCommand(&cobra.Command{Use: "login", Run: func(*cobra.Command, []string) {}})
	root.PersistentFlags().String("token", "", "Personal Access Token")
	root.PersistentFlags().Bool("password-stdin", false, "Read the password from stdin")

	gens := map[string]func(*bytes.Buffer) error{
		"bash":       func(b *bytes.Buffer) error { return root.GenBashCompletionV2(b, true) },
		"zsh":        func(b *bytes.Buffer) error { return root.GenZshCompletion(b) },
		"fish":       func(b *bytes.Buffer) error { return root.GenFishCompletion(b, true) },
		"powershell": func(b *bytes.Buffer) error { return root.GenPowerShellCompletionWithDesc(b) },
	}

	for shell, gen := range gens {
		var plain bytes.Buffer
		if err := gen(&plain); err != nil {
			t.Fatal(err)
		}

		var ro bytes.Buffer
		if _, err := NewROWriter(&ro).Write(plain.Bytes()); err != nil {
			t.Fatal(err)
		}

		if ro.String() != plain.String() {
			t.Errorf("%s completion changed through the RO writer", shell)
		}
	}
}

func TestROWriterWrapIsIdempotent(t *testing.T) {
	var buf bytes.Buffer

	w := NewROWriter(&buf)
	if NewROWriter(w) != w || !IsRO(w) || IsRO(&buf) {
		t.Fatal("NewROWriter must wrap once and IsRO must see it")
	}

	n, err := w.Write([]byte(`{"password":"x-long-enough-value"}`))
	if err != nil || n != len(`{"password":"x-long-enough-value"}`) {
		t.Fatalf("Write reported %d, %v; want the input length", n, err)
	}
}

// TestROWriterKeepsSurroundingWhitespace: the masked document keeps the
// printer's indentation and trailing newline.
func TestROWriterKeepsSurroundingWhitespace(t *testing.T) {
	canaries := redact.NewCanaries()

	var buf bytes.Buffer
	if err := New(FormatJSON, NewROWriter(&buf), &buf, false, false).PrintDetail(map[string]any{"token": canaries.Next(), "id": "x"}); err != nil {
		t.Fatal(err)
	}

	want := "{\n  \"id\": \"x\",\n  \"token\": \"" + redact.Mask + "\"\n}\n"
	if buf.String() != want {
		t.Fatalf("got %q, want %q", buf.String(), want)
	}
}

// TestROWriterFreeText covers direct writes that are not one JSON document:
// a PEM body over several lines, a YAML block scalar,
// a stringified JSON value on a YAML or JSON line, compact JSON inside an
// error line, and two documents in one write. No canary survives, and the
// text around a masked value is kept.
func TestROWriterFreeText(t *testing.T) {
	c := redact.NewCanaries()

	cases := map[string]struct {
		in   string
		keep []string
	}{
		"pem body": {
			in:   "key:\n-----BEGIN PRIVATE KEY-----\n" + c.Next() + "\n" + c.Next() + "\n-----END PRIVATE KEY-----\nname: x\n",
			keep: []string{"name: x\n"},
		},
		"yaml block scalar": {
			in:   "clientSecret: |\n  " + c.Next() + "\n  " + c.Next() + "\n\nname: x\n",
			keep: []string{"clientSecret: ", "\n\nname: x\n"},
		},
		"stringified json on a yaml line": {
			in:   `configuration: '{"clientSecret":"` + c.Next() + `","url":"https://idp.example.com"}'` + "\n",
			keep: []string{`"url":"https://idp.example.com"`},
		},
		"stringified json on a double-quoted yaml line": {
			in:   `configuration: "{\"clientSecret\":\"` + c.Next() + `\"}"` + "\n",
			keep: []string{"configuration: "},
		},
		"stringified json on a json line": {
			in:   `  "configuration": "{\"clientSecret\":\"` + c.Next() + `\",\"url\":\"https://idp.example.com\"}",` + "\n",
			keep: []string{`  "configuration": "`, `https://idp.example.com`},
		},
		"error line with a compact body": {
			in:   `Error: server error (HTTP 400): {"message":"rejected","parameters":{"clientSecret":"` + c.Next() + `"}}` + "\n",
			keep: []string{"Error: server error (HTTP 400): ", `"message":"rejected"`},
		},
		"compact json then text": {
			in:   `{"token":"` + c.Next() + `"} (request 42)` + "\n",
			keep: []string{" (request 42)\n"},
		},
		"two documents in one write": {
			in:   `{"password":"` + c.Next() + `"}` + "\n" + `{"apiKey":"` + c.Next() + `"}` + "\n",
			keep: []string{`{"password":"********"}`},
		},
		"quoted jaas password": {
			in:   `jaas: org.apache.kafka.common.security.plain.PlainLoginModule required username="svc" password="` + c.Next() + `";` + "\n",
			keep: []string{`username="svc"`},
		},
	}

	for name, tc := range cases {
		var buf bytes.Buffer
		if _, err := NewROWriter(&buf).Write([]byte(tc.in)); err != nil {
			t.Fatal(err)
		}

		if leaked := c.FindIn(buf.String()); len(leaked) > 0 {
			t.Errorf("%s: %d canaries survived: %q", name, len(leaked), buf.String())
		}

		for _, k := range tc.keep {
			if !strings.Contains(buf.String(), k) {
				t.Errorf("%s: %q was lost: %q", name, k, buf.String())
			}
		}
	}

	kept := []string{
		`Error: server error (HTTP 404): {"message":"API [x] not found","http_status":404}` + "\n",
		`see {"a": 1} and {not json} {"b":"c"}` + "\n",
		"description: |\n  first line\n  second line\nname: x\n",
	}

	for _, in := range kept {
		var buf bytes.Buffer
		if _, err := NewROWriter(&buf).Write([]byte(in)); err != nil {
			t.Fatal(err)
		}

		if buf.String() != in {
			t.Errorf("text without a secret changed: %q -> %q", in, buf.String())
		}
	}
}

// TestROYAMLKeepsTokenCounts: a numeric "...tokens" value is a
// token count; the line rule keeps it, as the printer layer does, so gctl-ro
// -o yaml prints the same numbers as -o json and as gctl.
func TestROYAMLKeepsTokenCounts(t *testing.T) {
	data := map[string]any{"llmLimit": map[string]any{"maxTokens": 4096, "tokens": 1000, "inputTokens": 10}}

	for _, format := range []string{FormatYAML, FormatJSON} {
		var ro, rw bytes.Buffer

		if err := New(format, NewROWriter(&ro), &bytes.Buffer{}, false, false).PrintDetail(data); err != nil {
			t.Fatal(err)
		}

		if err := New(format, &rw, &bytes.Buffer{}, false, false).PrintDetail(data); err != nil {
			t.Fatal(err)
		}

		if ro.String() != rw.String() {
			t.Errorf("%s: gctl-ro changed token counts:\n%s\nwant\n%s", format, ro.String(), rw.String())
		}
	}

	for _, line := range []string{"maxTokens: 4096\n", "  inputTokens: 10\n", "tokens: 1.5e3\n"} {
		if out := string(RedactROText([]byte(line))); out != line {
			t.Errorf("%q -> %q", line, out)
		}
	}

	c := redact.NewCanaries()
	if out := string(RedactROText([]byte("tokens: " + c.Next() + "\n"))); len(c.FindIn(out)) > 0 {
		t.Errorf("a string under tokens must still be masked: %q", out)
	}
}

// A manifest written as YAML text through the gctl-ro writer (ai export)
// keeps a PII label catalogue: the line rule redacts a quoted value under
// its own field name, as internal/redact does in an object.
func TestROYAMLTextKeepsLabelCatalogues(t *testing.T) {
	catalogue := `{"AGE":"MISCELLANEOUS","PASSWORD":"CREDENTIAL","SECRET":"CREDENTIAL","EMAIL_ADDRESS":"CONTACT"}`
	canaries := redact.NewCanaries()
	secret := canaries.Next()
	notCatalogue := `{"MODE":"STRICT","password":"` + secret + `"}`

	doc := map[string]any{"spec": map[string]any{"resources": []any{map[string]any{"configuration": map[string]any{
		"mapping": catalogue, "catalogLabels": notCatalogue,
	}}}}}

	data, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if _, err := NewROWriter(&buf).Write(data); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(buf.String(), catalogue) || len(canaries.FindIn(buf.String())) > 0 {
		t.Fatalf("yaml text:\n%s", buf.String())
	}

	// The same through a JSON line.
	line := `  "mapping": ` + strconv.Quote(catalogue) + `,`
	if out := string(RedactROText([]byte(line))); out != line {
		t.Fatalf("json line changed: %s", out)
	}

	// An upper-case secret with a digit is no category constant.
	seed := `{"DB_PASSWORD":"ZQ7KP2VX9MLR4TNW8CYB","API_KEY":"ABCDEF","USER":"ADMIN","HOST":"DB"}`
	for _, l := range []string{"    mapping: '" + seed + "'\n", `  "mapping": ` + strconv.Quote(seed) + ",\n"} {
		if out := string(RedactROText([]byte(l))); strings.Contains(out, "ZQ7KP2VX9MLR4TNW8CYB") {
			t.Fatalf("seed kept: %s", out)
		}
	}
}
