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
	"strings"
	"unicode/utf8"
)

// The schema rule: a schema document names fields, it does not carry
// their values, so it is redacted by Schema/SchemaValue and never by the
// generic key rule, in both binaries. The gctl-ro printer prints a schema
// document through printer.PrintSchema / printer.WriteSchema, which apply
// this rule instead of its generic second layer.

// schemaValueKeywords are the JSON Schema (and Gravitee form) keywords that
// hold a value of the described field rather than vocabulary about it.
var schemaValueKeywords = map[string]bool{
	"default": true, "examples": true, "example": true, "const": true, "enum": true,
}

// schemaTextKeywords are the keywords whose string (or string list) value is
// schema vocabulary about a field. Below a secret-named property any other
// scalar is masked (an "x-value" holds a value, not
// vocabulary). Nested form objects are not affected.
var schemaTextKeywords = map[string]bool{
	"type": true, "title": true, "description": true, "format": true, "pattern": true, "$ref": true, "$id": true,
	"$schema": true, "$comment": true, "$anchor": true, "contentMediaType": true, "contentEncoding": true,
	"required": true, "text": true, "label": true, "widget": true,
}

// schemaAPIKeyMarkers make an object with a string "key" an API key (the
// APIM ApiKey shape; the gctl-ro printer's shape rule).
var schemaAPIKeyMarkers = []string{"revoked", "expired", "paused", "revokedAt", "expireAt"}

// schemaLabelMaps are the Gravitee form keywords whose members map an enum
// value to its display label.
var schemaLabelMaps = map[string]bool{"enumLabelMap": true, "titleMap": true}

// Schema redacts a plugin configuration schema (a JSON Schema). A
// schema names fields; it does not carry their values. The generic key rule
// masks everything below a secret-named key, which turns the type, title,
// format and description of a property such as clientSecret or password into
// "********" (37 of the 124 live schemas on 4.14.3), so the
// schema can no longer check a configuration. Here:
//   - a value keyword (default, examples, example, const, enum) below a
//     secret-named key is masked deeply; elsewhere it gets the generic rules;
//   - any value that is not an object directly below a secret-named key
//     (string, number, array), outside a label map, is masked (it is not
//     schema vocabulary: a property's schema is an object);
//   - the name/value rule applies to every object: the "value" of
//     an object whose string "name" or "key" names a credential is masked;
//   - every other string is schema text (schemaText): only the shape of a
//     credential (a JWT, a private key, a provider token) is masked in a
//     title, description or label, not an assignment-looking phrase;
//   - a body that is not one JSON document gets JSON.
func Schema(data []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return data, nil
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return JSON(data)
	}

	return Marshal(SchemaValue(v))
}

// maskDeep masks v the way the generic rules mask a value below a secret key.
func maskDeep(v any) any {
	m, _ := Value(map[string]any{"secret": v}).(map[string]any)

	return m["secret"]
}

// schemaWalk is one pass of the schema rule. openapi marks an OpenAPI or
// Swagger document (redactOpenAPI), which is stricter than a plugin
// schema: its text keeps the assignment rule for long values, and an
// object below a secret-named key that is not a document object is masked.
type schemaWalk struct {
	openapi bool
}

func redactSchemaNode(v any, secret bool) any {
	return schemaWalk{}.node(v, secret)
}

func (w schemaWalk) node(v any, secret bool) any {
	switch t := v.(type) {
	case map[string]any:
		for k, c := range t {
			t[k] = w.member(k, c, secret)
		}

		maskSecretNameValue(t)
		maskAPIKeyShape(t)

		return t
	case []any:
		for i := range t {
			t[i] = w.node(t[i], secret)
		}

		return t
	case string:
		if w.openapi {
			return maskLongAssignments(schemaText(t))
		}

		return schemaText(t)
	default:
		return Value(v)
	}
}

// schemaText is the rule for the schema's own text (a title, description,
// pattern or label): a schema documents fields, so an assignment-looking
// phrase ("?key=value&key=value", "password: the user's password") is
// documentation and stays. Only what has the shape of a credential
// is masked: a private key, a JWT, a provider token (sk-…, ghp_…, AKIA…),
// a Basic credential that decodes to user:password, URL userinfo and a
// credential-named query parameter with a long value (?key=<12+ bytes>).
func schemaText(s string) string {
	s = basicRE.ReplaceAllStringFunc(s, maskBasic)

	if utf8.RuneCountInString(s) < MinPatternLength {
		return s
	}

	s = userinfoRE.ReplaceAllStringFunc(s, maskUserinfo)

	for _, p := range patterns {
		if p.re != queryCredentialRE {
			s = p.re.ReplaceAllString(s, p.repl)
		}
	}

	return queryCredentialRE.ReplaceAllStringFunc(s, maskLongQueryValue)
}

// minQueryCredential is the shortest query value schemaText masks: a real
// key or token is long, a documented placeholder ("?key=value") is not.
const minQueryCredential = 12

// maskLongQueryValue masks one queryCredentialRE match ("?key=v") when v is
// at least minQueryCredential bytes long.
func maskLongQueryValue(match string) string {
	name, value, _ := strings.Cut(match, "=")
	if len(value) < minQueryCredential {
		return match
	}

	return name + "=" + Mask
}

// maskSecretNameValue applies the name/value rule to one schema
// object: when its string "name" (or "key") names a credential
// (IsSecretName), its "value" is masked deeply. A schema property
// named "name" is an object, never a string, so schema vocabulary is kept.
func maskSecretNameValue(m map[string]any) {
	secret := false

	for k, v := range m {
		if n := NormalizeKey(k); n == "name" || n == "key" {
			if s, isString := v.(string); isString && IsSecretName(s) {
				secret = true
			}
		}
	}

	if !secret {
		return
	}

	for k, v := range m {
		if NormalizeKey(k) == "value" {
			m[k] = maskDeep(v)
		}
	}
}

// maskPropertyValues masks, in the schema of a secret-named property, each
// direct string or scalar list under a keyword that is not vocabulary
// (schemaTextKeywords), a value keyword or a label map: an "x-value" holds a
// value. Nested form objects (gioConfig.displayIf) are vocabulary
// and are not touched here.
func maskPropertyValues(m map[string]any) {
	for k, c := range m {
		if !schemaTextKeywords[k] && !schemaValueKeywords[k] && !schemaLabelMaps[k] && isScalarValue(c) {
			m[k] = maskDeep(c)
		}
	}
}

// isScalarValue holds for a string, or a list of strings, numbers or
// booleans: a value, where a schema keyword would hold an object.
func isScalarValue(v any) bool {
	switch t := v.(type) {
	case string:
		return true
	case []any:
		for _, e := range t {
			switch e.(type) {
			case map[string]any, []any:
				return false
			}
		}

		return len(t) > 0
	}

	return false
}

// maskAPIKeyShape masks the string "key" of an object that has an API
// key's markers (revoked, expired, ...).
func maskAPIKeyShape(m map[string]any) {
	if _, isString := m["key"].(string); !isString {
		return
	}

	for _, k := range schemaAPIKeyMarkers {
		if _, ok := m[k]; ok {
			m["key"] = Mask

			return
		}
	}
}

// redactLabelMap keeps the enum values (keys) of a label map and applies the
// value-pattern rule to the labels.
func redactLabelMap(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return Value(v)
	}

	for k, label := range m {
		if s, isString := label.(string); isString {
			m[k] = schemaText(s)
		} else {
			m[k] = Value(label)
		}
	}

	return m
}

// member redacts the member k (value c) of a schema object; secret holds
// below a secret-named key.
func (w schemaWalk) member(k string, c any, secret bool) any {
	switch {
	case schemaValueKeywords[k] && secret:
		return maskDeep(c)
	case schemaValueKeywords[k]:
		return Value(c)
	case schemaLabelMaps[k]:
		return redactLabelMap(c)
	}

	cm, isMap := c.(map[string]any)

	switch {
	case !isMap && IsSecretKey(k):
		return maskDeep(c)
	case isMap && IsSecretKey(k) && w.openapi && !isDocumentObject(cm):
		return maskDeep(cm)
	case isMap && IsSecretKey(k):
		maskPropertyValues(cm)

		return w.node(cm, true)
	default:
		return w.node(c, secret)
	}
}

// redactOpenAPI applies the schema rule to an OpenAPI or Swagger document
// (isOpenAPIDocument), in its stricter form (schemaWalk).
func redactOpenAPI(m map[string]any) any {
	return schemaWalk{openapi: true}.node(m, false)
}

// documentKeywords mark an object of an OpenAPI document: a schema, a
// parameter, a media type map, a security scheme or a path item. Below a
// secret-named key, an object without any of them holds values, not
// documentation.
var documentKeywords = []string{"type", "$ref", "properties", "items", "allOf", "oneOf", "anyOf", "not",
	"additionalProperties", "schema", "content", "in", "flows", "scheme", "openIdConnectUrl",
	"get", "put", "post", "delete", "patch", "parameters", "responses", "requestBody"}

func isDocumentObject(m map[string]any) bool {
	for _, k := range documentKeywords {
		if _, ok := m[k]; ok {
			return true
		}
	}

	return false
}

// maskLongAssignments applies the "name=value" credential rules
// (shortPatterns: password=…, secret: …, api_key=…) to the text of an
// OpenAPI document, for a value of minQueryCredential bytes or more that
// is not a documented placeholder (<…>, {…}, ${…}, […]): "password: the
// user's password" is documentation, "password=Xk29…" is not.
func maskLongAssignments(s string) string {
	for _, re := range shortPatterns {
		s = maskValuesIf(re, s, func(inner string) bool {
			return len(inner) >= minQueryCredential && !strings.ContainsAny(inner[:1], "<{$[")
		})
	}

	return s
}

// SchemaValue applies the schema rule to a decoded schema document (it
// changes v in place and returns it).
func SchemaValue(v any) any {
	return redactSchemaNode(v, false)
}
