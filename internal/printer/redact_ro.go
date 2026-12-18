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

package printer

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

// Redaction of printed output, for every product and both binaries.
//
// gctl-ro wraps its stdout and stderr in an ROWriter, and so does gctl (see
// NewRedactWriter): gctl prints secrets in clear only when --show-secrets
// is given. Two layers then apply:
//
//  1. At the printer: PrintList and PrintDetail redact the data with the
//     internal/redact rules plus the RO shape rules below before any format
//     (table, json, yaml, id) is rendered, so a table column or an -o id line
//     never sees a raw secret.
//  2. At the writer: every write is redacted again. A write that is one JSON
//     document gets the same structural redaction; any other text gets the
//     private-key PEM rule over the whole write, then, line by line, the
//     structural redaction of compact JSON objects inside the line, the line
//     rule (a secret-named "key": "value" or key: value line, or a YAML
//     block scalar under one) and the internal/redact value patterns. This
//     covers the commands that write to stdout or stderr directly (exports,
//     logs, the top-level "Error:" line) instead of through a Printer.
//     Writes are not buffered: a key and its value split across two writes
//     are not recognised (see redactLines).
//
// Output that holds no secret is written byte for byte as before. A file a
// command writes because the user named it (an export -f, a --secret-file)
// does not go through these writers and keeps its values.

// ROWriter redacts everything written through it, unless its raw switch is
// on (gctl --show-secrets).
type ROWriter struct {
	w io.Writer
	// raw, when set and true at write time, turns the writer and the
	// printer layer off: the bytes pass through unchanged. gctl-ro never
	// sets it.
	raw func() bool
	// rendered is set while a Printer renders data it has already redacted
	// structurally: those writes skip the text rule, so the output is
	// redacted exactly once and json and yaml carry the same data (the
	// internal/redact rules are not idempotent on stringified JSON).
	rendered bool
}

// NewROWriter wraps w for gctl-ro: it always redacts. Wrapping an ROWriter
// returns it unchanged.
func NewROWriter(w io.Writer) io.Writer {
	if _, ok := w.(*ROWriter); ok {
		return w
	}

	return &ROWriter{w: w}
}

// NewRedactWriter wraps w for gctl: it redacts like an ROWriter, unless raw
// reports true when a write happens (raw is read at write time, after the
// flags are parsed).
func NewRedactWriter(w io.Writer, raw func() bool) io.Writer {
	return &ROWriter{w: w, raw: raw}
}

// IsRO reports whether w is an ROWriter that redacts now.
func IsRO(w io.Writer) bool {
	ro, ok := w.(*ROWriter)

	return ok && ro.active()
}

// active reports whether the writer redacts (its raw switch is off).
func (r *ROWriter) active() bool {
	return r.raw == nil || !r.raw()
}

// Unwrap returns the writer r writes to.
func (r *ROWriter) Unwrap() io.Writer { return r.w }

// Write implements io.Writer. It reports len(p) on success, since the bytes
// written to the inner writer may differ from p.
func (r *ROWriter) Write(p []byte) (int, error) {
	out := p
	if !r.rendered && r.active() {
		out = RedactROText(p)
	}

	if _, err := r.w.Write(out); err != nil {
		return 0, err
	}

	return len(p), nil
}

// RedactROText redacts one write: a whole JSON document structurally (kept
// byte for byte when nothing changes), anything else line by line.
func RedactROText(p []byte) []byte {
	trimmed := bytes.TrimSpace(p)
	if len(trimmed) > 1 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed) {
		var v any

		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()

		if err := dec.Decode(&v); err == nil {
			if out, changed := redactROValue(v); changed {
				return reindent(p, trimmed, out)
			}

			return p
		}
	}

	return redactLines(pemBlockRE.ReplaceAll(p, []byte(redact.Mask)))
}

// pemBlockRE is a private-key PEM block, matched over the whole write before
// it is split into lines: line by line only the BEGIN line would be masked
// and the key body would print.
var pemBlockRE = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----(?s:.*?)(?:-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|$)`)

// reindent renders the redacted document with the printer's two-space indent
// and keeps the whitespace around the original document.
func reindent(p, trimmed []byte, v any) []byte {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(v); err != nil {
		return []byte(redact.Mask + "\n")
	}

	start := bytes.Index(p, trimmed)
	lead, trail := p[:start], p[start+len(trimmed):]

	out := append([]byte{}, lead...)
	out = append(out, bytes.TrimRight(buf.Bytes(), "\n")...)

	return append(out, trail...)
}

// RedactForRO redacts data for a gctl-ro printer. It returns data itself when
// nothing needed masking, so the output keeps its field order; otherwise a
// decoded copy with every secret masked.
func RedactForRO(data any) (any, bool) {
	raw, err := json.Marshal(data)
	if err != nil {
		// The printer fails on the same marshal; nothing is printed.
		return data, false
	}

	var v any

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	if err := dec.Decode(&v); err != nil {
		return data, false
	}

	out, changed := redactROValue(v)
	if !changed {
		return data, false
	}

	return out, true
}

// redactROValue applies internal/redact and the RO shape rules to a decoded
// value, and reports whether anything changed.
func redactROValue(v any) (any, bool) {
	before, err := redact.Marshal(v)
	if err != nil {
		return redact.Mask, true
	}

	out := roShapes(redact.Value(v))

	after, err := redact.Marshal(out)
	if err != nil {
		return redact.Mask, true
	}

	return out, !bytes.Equal(before, after)
}

// apiKeyMarkers are the fields that make an object with a "key" an API key
// (APIM v1 and v2 ApiKey: key, revoked, expired, paused, revokedAt,
// expireAt). A metadata entry ({key, name, format, value}) or a rate-limit
// "key" has none of them, so it keeps its key visible.
var apiKeyMarkers = []string{"revoked", "expired", "paused", "revokedAt", "expireAt"}

// keystoreFileRE matches the file name of a stored keystore or private key
// (AM certificate configuration: {"name": "x.p12", "content": "<base64>"}).
var keystoreFileRE = regexp.MustCompile(`(?i)\.(p12|pfx|jks|jceks|keystore|pem|key)$`)

// roShapes masks the secrets the generic key rule cannot see because their
// key name is not secret by itself:
//   - the "key" of an API key object (apim api-key list, subscription keys);
//   - keystore passwords named "storepass" or "keypass" (AM certificates);
//   - the "content" of a keystore or private-key file object, or of an
//     object whose "type" is a binary keystore format (PKCS12, JKS …);
//   - the "value" of an encrypted property or of a name/value pair whose
//     name has "auth" as a word (X-Custom-Auth);
//   - the "resolverParameter" of an HMAC JWT configuration (the shared key);
//   - a quoted password="…" in free text (a Kafka saslJaasConfig).
//
// It also descends into strings that hold a JSON document (AM plugin
// "configuration" strings), re-encoding them only when something changed.
//
// Every shape but the API key's "key" is also masked at ingress by
// internal/redact (shapes.go), for both binaries; this copy is a second
// layer for gctl-ro (TestROShapesAreMaskedAtIngress pins the split).
func roShapes(v any) any {
	switch t := v.(type) {
	case map[string]any:
		apiKey := hasAny(t, apiKeyMarkers)
		name, _ := t["name"].(string)
		keystore := keystoreFileRE.MatchString(name) || isKeystoreType(t["type"])
		secretValue := isEncrypted(t) || isAuthNameValue(t)
		hmac := isHMACSignature(t["signature"])

		for k, val := range t {
			n := redact.NormalizeKey(k)

			switch {
			case apiKey && k == "key", keystore && n == "content",
				strings.HasSuffix(n, "storepass"), strings.HasSuffix(n, "keypass"),
				secretValue && n == "value", hmac && n == "resolverparameter":
				t[k] = maskString(val)
			default:
				t[k] = roShapes(val)
			}
		}

		return t
	case []any:
		for i := range t {
			t[i] = roShapes(t[i])
		}

		return t
	case string:
		return roShapesInString(maskQuotedSecrets(t))
	default:
		return v
	}
}

// keystoreTypes are the binary keystore formats: their "content" holds a
// private key or a password-protected store (ssl.keyStore {type, content}). A PEM trust store's content is a public certificate and stays.
var keystoreTypes = map[string]bool{"pkcs12": true, "p12": true, "pfx": true, "jks": true, "jceks": true}

func isKeystoreType(v any) bool {
	s, _ := v.(string)

	return keystoreTypes[strings.ToLower(s)]
}

// isEncrypted reports an APIM property ({key, value, encrypted: true}): its
// value is a secret whatever its key is called.
func isEncrypted(m map[string]any) bool {
	enc, _ := m["encrypted"].(bool)

	return enc
}

// authNameRE is a header or property name with "auth" as a word of its own
// (X-Custom-Auth, upstream_auth, X-Authorization-Extra), which secretNameRE
// misses. "Author" and "Authority" stay visible.
var authNameRE = regexp.MustCompile(`(?i)(?:^|[-_.\s:])(?:auth|authorization|authentication)(?:[-_.\s]|$)|[a-z]Auth(?:[-_.]|$)`)

// isAuthNameValue reports a {name|key, value} pair named like an auth header.
func isAuthNameValue(m map[string]any) bool {
	if _, ok := m["value"]; !ok {
		return false
	}

	for _, k := range []string{"name", "key"} {
		if s, ok := m[k].(string); ok && authNameRE.MatchString(s) {
			return true
		}
	}

	return false
}

// isHMACSignature reports a JWT plan configuration that verifies with a
// shared HMAC secret: its resolverParameter is then the secret itself, not a
// public key or a JWKS URL.
func isHMACSignature(v any) bool {
	s, _ := v.(string)

	return strings.HasPrefix(strings.ToUpper(s), "HMAC")
}

// quotedSecretRE is a secret assignment with a quoted value in free text, as
// in a Kafka saslJaasConfig: password="…", or password=\"…\" inside JSON text.
// redact.String handles the unquoted form.
var quotedSecretRE = regexp.MustCompile(`(?i)\b((?:password|passwd|pwd|passphrase|secret|client_secret|token|access_token|refresh_token|api[_-]?key)\s*[=:]\s*\\?["'])[^"'\\]+(\\?["'])`)

func maskQuotedSecrets(s string) string {
	locs := quotedSecretRE.FindAllStringSubmatchIndex(s, -1)
	if locs == nil {
		return s
	}

	var b strings.Builder

	last := 0

	for _, l := range locs {
		// l[3] ends the prefix (group 1), l[4] starts the closing quote.
		end, innerStart, innerEnd := l[1], l[3], l[4]
		inner := s[innerStart:innerEnd]

		// A quote right after the closing one is a YAML '' or an EL string
		// argument ('{#secrets.get(''/x'')}'): not a quoted value.
		if inner == redact.Mask || redact.IsReference(inner) || strings.HasPrefix(inner, "{#") ||
			strings.HasPrefix(inner, "#{") || (end < len(s) && (s[end] == '\'' || s[end] == '"')) {
			continue
		}

		b.WriteString(s[last:innerStart])
		b.WriteString(redact.Mask)

		last = innerEnd
	}

	b.WriteString(s[last:])

	return b.String()
}

// roShapesInString applies roShapes inside a stringified JSON object or array.
func roShapesInString(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return s
	}

	var inner any

	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()

	if err := dec.Decode(&inner); err != nil {
		return s
	}

	before, err := redact.Marshal(inner)
	if err != nil {
		return s
	}

	after, err := redact.Marshal(roShapes(inner))
	if err != nil {
		return redact.Mask
	}

	if bytes.Equal(before, after) {
		return s
	}

	return string(after)
}

func hasAny(m map[string]any, keys []string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}

	return false
}

// maskString masks a non-empty string that is not already a mask or a
// reference; any other value is left as it is (null, numbers, booleans).
func maskString(v any) any {
	s, ok := v.(string)
	if !ok || s == "" || s == redact.Mask || redact.IsReference(s) {
		return v
	}

	return redact.Mask
}

// jsonLineRE is a pretty-printed JSON member on one line: "key": "value".
var jsonLineRE = regexp.MustCompile(`^(\s*"((?:[^"\\]|\\.)+)"\s*:\s*)"((?:[^"\\]|\\.)*)"(\s*,?\s*)$`)

// yamlLineRE is a YAML (or "Key: value" text) line with a scalar value.
var yamlLineRE = regexp.MustCompile(`^(\s*(?:-\s+)?)([A-Za-z0-9_.-]+)(\s*:\s+)(\S.*?)(\s*)$`)

// yamlBlockRE is a YAML key whose value is a block scalar on the next,
// more indented lines ("clientSecret: |", "key: >-").
var yamlBlockRE = regexp.MustCompile(`^(\s*(?:-\s+)?)([A-Za-z0-9_.-]+)\s*:\s*[|>][-+0-9]*\s*$`)

// numberRE is a YAML number (a token count such as maxTokens: 4096).
var numberRE = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?$`)

// maxEmbeddedJSON bounds the decode attempts on one line, so a long line
// full of "{" stays linear.
const maxEmbeddedJSON = 64

// redactLines applies the line rule and the value patterns to free text. A
// trailing partial line is redacted as it is. The lines of a block scalar
// under a secret key are masked whole.
//
// Limits (the printer layer covers what goes through a Printer): a key and
// its value split across two writes, a table column, and an API key's bare
// "key" line are not recognised here.
func redactLines(p []byte) []byte {
	lines := strings.SplitAfter(string(p), "\n")

	var b strings.Builder

	blockIndent := -1

	for _, line := range lines {
		body := strings.TrimRight(line, "\r\n")
		end := line[len(body):]

		if blockIndent >= 0 {
			if strings.TrimSpace(body) == "" {
				b.WriteString(line)

				continue
			}

			if indent := indentOf(body); indent > blockIndent {
				b.WriteString(body[:indent] + redact.Mask + end)

				continue
			}

			blockIndent = -1
		}

		if m := yamlBlockRE.FindStringSubmatch(body); m != nil && redact.IsSecretKey(m[2]) {
			blockIndent = len(m[1])
		}

		if out, final := redactLine(body); final {
			b.WriteString(out)
		} else {
			b.WriteString(redact.String(maskQuotedSecrets(redactEmbeddedJSON(out))))
		}

		b.WriteString(end)
	}

	return []byte(b.String())
}

func indentOf(s string) int {
	return len(s) - len(strings.TrimLeft(s, " \t"))
}

// redactLine masks the value of a secret-named key on one line, and redacts
// a quoted value (a stringified JSON document, a JAAS config) decoded. It
// reports final when the value was handled decoded: the text rules must not
// run again over its escaped form, where they would break the quoting.
func redactLine(line string) (string, bool) {
	if m := jsonLineRE.FindStringSubmatch(line); m != nil {
		return redactJSONLine(line, m), true
	}

	if m := yamlLineRE.FindStringSubmatch(line); m != nil {
		return redactYAMLLine(line, m)
	}

	return line, false
}

// redactJSONLine handles a "key": "value" line (jsonLineRE match m).
func redactJSONLine(line string, m []string) string {
	if redact.IsSecretKey(m[2]) && maskable(m[3]) {
		return m[1] + `"` + redact.Mask + `"` + m[4]
	}

	var value string
	if json.Unmarshal([]byte(`"`+m[3]+`"`), &value) != nil {
		return line
	}

	out, changed := redactROField(m[2], value)
	if !changed {
		return line
	}

	enc, err := redact.Marshal(out)
	if err != nil {
		return m[1] + `"` + redact.Mask + `"` + m[4]
	}

	return m[1] + string(enc) + m[4]
}

// redactYAMLLine handles a key: value line (yamlLineRE match m); final as
// in redactLine.
func redactYAMLLine(line string, m []string) (string, bool) {
	// A numeric "...tokens" value is a token count, not a credential (the
	// printer layer keeps it too: internal/redact isTokenCountKey).
	if strings.HasSuffix(redact.NormalizeKey(m[2]), "tokens") && numberRE.MatchString(m[4]) {
		return line, true
	}

	if redact.IsSecretKey(m[2]) && maskable(strings.Trim(m[4], `"'`)) && !strings.ContainsAny(m[4][:1], "{[|>&*!") {
		return m[1] + m[2] + m[3] + redact.Mask + m[5], true
	}

	if m[4][0] != '"' && m[4][0] != '\'' {
		return line, false
	}

	var value string
	if yaml.Unmarshal([]byte(m[4]), &value) != nil {
		return line, false
	}

	out, changed := redactROField(m[2], value)
	if !changed {
		return line, true
	}

	return m[1] + m[2] + m[3] + yamlScalar(out) + m[5], true
}

// yamlScalar encodes s as a one-line YAML scalar: the YAML encoder's quoting
// when s has no newline, else a JSON string (a valid double-quoted scalar).
func yamlScalar(s string) string {
	if !strings.Contains(s, "\n") {
		if enc, err := yaml.Marshal(s); err == nil && bytes.Count(enc, []byte("\n")) == 1 {
			return strings.TrimRight(string(enc), "\n")
		}
	}

	enc, err := redact.Marshal(s)
	if err != nil {
		return redact.Mask
	}

	return string(enc)
}

// redactROField redacts the string value of the field key on one line as
// internal/redact does under that key in an object, so the field-aware
// rules (a PII label catalogue, a session key) apply to printed text too.
func redactROField(key, s string) (string, bool) {
	if redact.IsLabelCatalogueKey(key) {
		// A label catalogue line: internal/redact kept it only inside a
		// token classification resource, which one line cannot show.
		out, ok := redact.RedactClassifierField(key, s).(string)
		if !ok {
			return redact.Mask, true
		}

		return out, out != s
	}

	out, changed := redactROValue(map[string]any{key: s})
	if !changed {
		return s, false
	}

	m, _ := out.(map[string]any)

	str, ok := m[key].(string)
	if !ok {
		return redact.Mask, true
	}

	return str, true
}

// redactEmbeddedJSON redacts the compact JSON objects inside a line of text,
// such as the server body in "Error: server error (HTTP 400): {…}" or a
// stringified configuration in a YAML line. An object is re-encoded only
// when redaction changed it; the text around it is kept.
func redactEmbeddedJSON(line string) string {
	if !strings.Contains(line, `"`) {
		return line
	}

	var b strings.Builder

	rest, attempts := line, 0

	for attempts < maxEmbeddedJSON {
		i := strings.IndexByte(rest, '{')
		if i < 0 {
			break
		}

		attempts++

		b.WriteString(rest[:i])
		rest = rest[i:]

		dec := json.NewDecoder(strings.NewReader(rest))
		dec.UseNumber()

		var v map[string]any
		if err := dec.Decode(&v); err != nil {
			b.WriteByte('{')
			rest = rest[1:]

			continue
		}

		n := int(dec.InputOffset())
		doc := rest[:n]
		rest = rest[n:]

		if out, changed := redactROValue(v); changed {
			if enc, err := redact.Marshal(out); err == nil {
				doc = string(enc)
			} else {
				doc = redact.Mask
			}
		}

		b.WriteString(doc)
	}

	b.WriteString(rest)

	return b.String()
}

// maskable reports whether a line value is a secret to mask, not an empty
// value, a mask, a reference or a YAML null/boolean.
func maskable(s string) bool {
	switch strings.ToLower(s) {
	case "", "~", "null", "true", "false":
		return false
	}

	return !redact.ContainsMask(s) && !strings.Contains(s, "***") && !redact.IsReference(s)
}

// roRedact is the printer layer: when the printer writes to an ROWriter that
// redacts now, it redacts data before rendering, and marks the writer as
// rendering redacted data until done is called (the caller defers it).
func (p *Printer) roRedact(data any) (out any, done func()) {
	ro, ok := p.Out.(*ROWriter)
	if !ok || !ro.active() {
		return data, func() {}
	}

	out, _ = RedactForRO(data)
	ro.rendered = true

	return out, func() { ro.rendered = false }
}
