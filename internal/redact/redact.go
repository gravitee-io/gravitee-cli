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

// Package redact masks secrets in server responses as they arrive.
// Services in internal/gamma and internal/automation return JSON that has
// already been through JSON; only the …Unredacted… service methods (allowed
// in internal/doctor and internal/apply only) bypass it.
//
// Three rules apply: a key rule (keys.go), a name/value rule
// (namevalue.go) and a value-pattern rule on free text (patterns.go).
// The rule files are owned by security.
package redact

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Mask replaces every redacted value.
const Mask = "********"

// JSON redacts a JSON document. A body that is not JSON is treated as free
// text and only the value-pattern rule applies. An empty body is returned as is.
func JSON(data []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return data, nil
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		// Not a single JSON document: redact it as free text.
		return []byte(String(string(data))), nil
	}

	out, err := Marshal(Value(v))
	if err != nil {
		return nil, fmt.Errorf("failed to re-encode redacted JSON: %w", err)
	}

	return out, nil
}

// Marshal encodes v as compact JSON without HTML escaping and without a
// trailing newline. Map keys are sorted, so output is deterministic.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)

	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Value redacts a decoded JSON value in place and returns it.
func Value(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if isOpenAPIDocument(t) {
			return redactOpenAPI(t)
		}

		return redactMap(t)
	case []any:
		for i := range t {
			t[i] = Value(t[i])
		}

		return t
	case string:
		return redactString(t)
	default:
		return v
	}
}

// redactString applies the value-pattern rule, and redacts a string that is
// itself a JSON object or array (a stringified config) with every rule.
// The string is re-encoded only when redaction changed something, so a
// stringified document without secrets round-trips byte for byte.
func redactString(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') || !json.Valid([]byte(trimmed)) {
		return String(s)
	}

	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()

	var inner any
	if err := dec.Decode(&inner); err != nil {
		return String(s)
	}

	before, err := Marshal(inner)
	if err != nil {
		return String(s)
	}

	after, err := Marshal(Value(inner))
	if err != nil {
		return Mask
	}

	if bytes.Equal(before, after) {
		return String(s)
	}

	return string(after)
}

func redactMap(m map[string]any) map[string]any {
	_, isJWK := m["kty"]
	nameValue := isSecretNameValue(m)
	shaped := shape(m)
	tally := isTally(m)

	for k, val := range m {
		switch {
		case isJWK && isJWKPrivateMember(k):
			m[k] = maskValue(val)
		case shaped[NormalizeKey(k)]:
			m[k] = maskValue(val)
		case IsSecretKey(k):
			m[k] = redactSecretKeyValue(k, val, tally)
		case nameValue && (strings.EqualFold(k, "value") || NormalizeKey(k) == "headervalue"):
			m[k] = maskValue(val)
		case isSessionKey(k) && isString(val):
			m[k] = maskValue(val)
		case isAuthKey(k) && isBasicCredential(val):
			m[k] = Mask
		case isHeaderMapKey(k):
			m[k] = redactHeaderMap(val)
		case isKeyStoreKey(k):
			m[k] = redactKeyStore(val)
		case k == "configuration" && isTokenClassifier(m):
			m[k] = redactClassifierConfig(val)
		default:
			m[k] = Value(val)
		}
	}

	return m
}

// redactSecretKeyValue masks the value of a secret key: a count (a token
// count, a tally's pass) stays, API key records keep their ids, anything
// else is masked deeply.
func redactSecretKeyValue(k string, val any, tally bool) any {
	switch {
	case (isTokenCountKey(k) || tally) && isNumber(val):
		return val
	case NormalizeKey(k) == "apikeys":
		return redactAPIKeyRecords(val)
	default:
		return maskValue(val)
	}
}

// redactAPIKeyRecords masks a list of API key records (a subscription's
// apiKeys: [{id, key, createdAt, expireAt, revoked, paused …}]). Only the key
// itself is the secret: the record id is what 'key revoke' takes, and the
// dates and flags tell which key is which. Anything that is not such a
// record (a list of key strings, a map keyed by key) is masked whole.
func redactAPIKeyRecords(v any) any {
	list, ok := v.([]any)
	if !ok {
		return maskValue(v)
	}

	for i, item := range list {
		rec, isMap := item.(map[string]any)
		if !isMap {
			list[i] = maskValue(item)

			continue
		}

		key, hasKey := rec["key"]
		if !hasKey {
			list[i] = maskValue(item)

			continue
		}

		delete(rec, "key")
		rec = redactMap(rec)
		rec["key"] = maskValue(key)
		list[i] = rec
	}

	return list
}

// redactHeaderMap masks the values of a header map keyed by header name
// ({"Authorization": "...", "Accept": "..."}) with the name/value rule's
// header-name regex, then redacts the rest as usual. Header lists ([]string
// of names, or name/value objects) go through Value unchanged.
func redactHeaderMap(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return Value(v)
	}

	for name, val := range m {
		if IsSecretName(name) {
			m[name] = maskValue(val)
		}
	}

	return redactMap(m)
}

// redactKeyStore masks every string of a key store object except its type
// and path fields: the base64 content of a PKCS12 or JKS store does not look
// like a secret to the pattern rule, yet it holds a private key. References
// (secret://, EL) stay for round trips.
func redactKeyStore(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return Value(v)
	}

	for k, child := range m {
		if s, isStr := child.(string); isStr && !keyStorePublicFields[NormalizeKey(k)] {
			m[k] = maskValue(s)
		}
	}

	return redactMap(m)
}

func isString(v any) bool {
	_, ok := v.(string)

	return ok
}

// isBasicCredential reports whether v is a Basic credential: base64 (with
// or without padding, and an optional "Basic " prefix) of printable
// "user:password" text with a non-empty password.
func isBasicCredential(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}

	s = strings.TrimSpace(s)
	if len(s) > 6 && strings.EqualFold(s[:6], "basic ") {
		s = strings.TrimSpace(s[6:])
	}

	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := enc.DecodeString(s)
		if err != nil || !utf8.Valid(decoded) {
			continue
		}

		text := string(decoded)

		_, pass, found := strings.Cut(text, ":")
		if found && pass != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
			return true
		}
	}

	return false
}

// isTally reports whether m is a result tally ({"pass": 3, "fail": 0,
// "skip": 1}): a numeric "pass" next to a numeric "fail" is a count of
// passed checks, not a password. Strings and objects under "pass" are still
// masked.
func isTally(m map[string]any) bool {
	return isNumber(m["pass"]) && isNumber(m["fail"])
}

func isNumber(v any) bool {
	switch v.(type) {
	case json.Number, float64, float32, int, int64, int32, uint, uint64, uint32:
		return true
	}

	return false
}

// maskValue masks a value found under a secret key. Strings are masked unless
// they are empty, already masked, an EL expression or a secret:// reference.
// Objects and arrays are masked deeply: every string and number inside is
// masked the same way, so nothing under a secret key survives, while
// secret:// and EL references (and the structure around them) stay intact
// for round trips. Numbers are masked (a numeric PIN or password is still a
// secret). Booleans and null are kept: they carry no secret and flags such as
// useClientSecret must round-trip.
//
// Map keys under a secret key are masked too, unless they look like a field
// name (structuralKey): a map keyed by the secrets themselves ({"apiKeys":
// {"<key>": {...}}}) must not print them. Masked keys become
// "********-1", "********-2" … in the sorted order of the original keys, so
// the output stays deterministic.
func maskValue(v any) any {
	switch t := v.(type) {
	case string:
		if t == "" || t == Mask {
			return t
		}

		if isReference(t) {
			return String(t)
		}

		return Mask
	case map[string]any:
		for k, child := range t {
			t[k] = maskValue(child)
		}

		maskMapKeys(t)

		return t
	case []any:
		for i := range t {
			t[i] = maskValue(t[i])
		}

		return t
	default:
		if isNumber(v) {
			return Mask
		}

		return v
	}
}

// maskMapKeys renames, in place, every key of m that is not structural.
func maskMapKeys(m map[string]any) {
	var secretKeys []string

	for k := range m {
		if !structuralKey(k) {
			secretKeys = append(secretKeys, k)
		}
	}

	if len(secretKeys) == 0 {
		return
	}

	sort.Strings(secretKeys)

	n := 0

	for _, k := range secretKeys {
		val := m[k]
		delete(m, k)

		for {
			n++

			name := Mask + "-" + strconv.Itoa(n)
			if _, taken := m[name]; !taken {
				m[name] = val

				break
			}
		}
	}
}

// fieldNameRE is the shape of a field name: letters, optionally split by
// "_", "-" or ".", with at most two trailing digits (header1, v2).
var fieldNameRE = regexp.MustCompile(`^[A-Za-z]+(?:[_.-]?[A-Za-z]+)*[0-9]{0,2}$`)

// structuralKey reports whether a key under a secret key reads as a field
// name (type, apiKey, clientSecret, X-Api-Key, OPENAI_API_KEY) rather than as
// a secret value used as a key. Keys longer than 32 characters, keys with
// more than two digits or other characters, keys already masked, and long
// keys whose letter case flips like random text are not structural.
func structuralKey(k string) bool {
	if k == "" || len(k) > 32 || !fieldNameRE.MatchString(k) {
		return false
	}

	if len(k) < 12 {
		return true
	}

	flips := 0

	for i := 1; i < len(k); i++ {
		a, b := k[i-1], k[i]
		if isLetter(a) && isLetter(b) && isUpper(a) != isUpper(b) {
			flips++
		}
	}

	// camelCase flips about once per word; random mixed case about every
	// other letter.
	return flips*4 <= len(k)
}

func isLetter(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }

func isUpper(b byte) bool { return b >= 'A' && b <= 'Z' }

// IsReference reports whether s is one EL expression or one secret
// reference, which names a secret without containing it.
func IsReference(s string) bool {
	return isReference(s)
}

// isReference reports whether s is an EL expression or a secret reference,
// which name a secret without containing it.
//
// The whole value must be one reference: "{#'x'}<secret>" or "secret://a b"
// is not a reference and is masked.
func isReference(s string) bool {
	trimmed := strings.TrimSpace(s)

	switch {
	case strings.HasPrefix(trimmed, "secret://"):
		return !strings.ContainsAny(trimmed, " \t\r\n")
	case strings.HasPrefix(trimmed, "{#"):
		return singleExpression(trimmed) && !constantExpression(trimmed)
	}

	return false
}

// elStringLiteralRE is a quoted string literal inside an EL expression.
var elStringLiteralRE = regexp.MustCompile(`'[^']*'|"[^"]*"`)

// elIdentRE is an identifier: what an expression that reads a variable has
// outside its string literals ({#secrets.get('k')}, {#request.headers['h']}).
var elIdentRE = regexp.MustCompile(`[A-Za-z_]`)

// constantExpression reports whether an EL expression "{#…}" is built on a
// string literal rather than a variable: its body starts with a quote
// ({#'value'}, {#'value'.trim}), or holds no identifier outside its string
// literals ({#'a' + 'b'}). The literal is then the value itself and is
// masked; {#secrets.get('k')} and {#context.attributes['k']} stay
// references.
func constantExpression(s string) bool {
	body := strings.TrimSpace(s[2 : len(s)-1])
	if strings.HasPrefix(body, "'") || strings.HasPrefix(body, `"`) {
		return true
	}

	return !elIdentRE.MatchString(elStringLiteralRE.ReplaceAllString(body, ""))
}

// singleExpression reports whether s is exactly one "{…}" expression: the
// brace opened at s[0] closes at the last byte and nowhere before it. Braces
// inside quotes are not special-cased, so an unusual expression is masked,
// which is the safe direction.
func singleExpression(s string) bool {
	depth := 0

	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i == len(s)-1
			}
		}
	}

	return false
}

// ContainsMask reports whether s contains the mask anywhere, so a partly
// masked value is still caught when it is about to be written back.
func ContainsMask(s string) bool {
	return strings.Contains(s, Mask)
}

// MaskedPaths lists, sorted, the JSON paths ("/a/0/b") of every string that
// holds the mask, at any depth, through objects and arrays.
func MaskedPaths(doc any) []string {
	var paths []string

	var walk func(path string, v any)

	walk = func(path string, v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range n {
				walk(path+"/"+strconv.Itoa(i), c)
			}
		case string:
			if ContainsMask(n) {
				paths = append(paths, path)
			}
		}
	}

	walk("", doc)
	sort.Strings(paths)

	return paths
}
