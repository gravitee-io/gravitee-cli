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
	"regexp"
	"strings"
)

// Documents that hold configuration vocabulary, not credentials. The key
// rule would mask them wholesale because they name secrets ("password",
// "access_token"), which turns configuration into placeholders on export.

// isOpenAPIDocument holds for an OpenAPI or Swagger document (also one
// embedded as a JSON string, through redactString): it describes fields,
// so the schema rule redacts it (a "password" property keeps its type;
// its example, default or enum is masked).
func isOpenAPIDocument(m map[string]any) bool {
	v, _ := m["openapi"].(string)
	if v == "" {
		v, _ = m["swagger"].(string)
	}

	if v == "" || v[0] < '1' || v[0] > '9' {
		return false
	}

	_, paths := m["paths"]
	_, components := m["components"]
	_, defs := m["definitions"]

	return paths || components || defs
}

// labelCatalogueKeys hold a PII label catalogue in the configuration of a
// token classification resource (isTokenClassifier): its keys are entity
// labels such as PASSWORD or access_token and its values categories, so the
// key rule would mask it although it holds no credential. Elsewhere these
// keys get the ordinary rules.
var labelCatalogueKeys = []string{"catalogLabels", "mapping"}

var (
	// enumConstantRE is a category constant (MISCELLANEOUS,
	// FINANCIAL_ACCOUNT): upper-case letters and "_", no digit, at most 32
	// characters, so an upper-case key or seed with a digit is no category.
	enumConstantRE = regexp.MustCompile(`^[A-Z][A-Z_]{1,31}$`)
	labelNameRE    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
)

// minCatalogueEntries keeps a small configuration object (two or three
// fields) from passing as a catalogue.
const minCatalogueEntries = 4

// labelEntryFields are the fields of one catalogue entry.
var labelEntryFields = map[string]bool{"category": true, "description": true, "label": true}

// isTokenClassifier holds for an API resource of a token classification
// type (ai-model-token-classification, ...-remote), the only place a label
// catalogue is read from.
func isTokenClassifier(m map[string]any) bool {
	t, _ := m["type"].(string)

	return strings.Contains(t, "token-classification")
}

// IsLabelCatalogueKey reports whether key holds a label catalogue in a
// token classification resource (catalogLabels, mapping).
func IsLabelCatalogueKey(key string) bool {
	return contains(labelCatalogueKeys, key)
}

// RedactClassifierField redacts the value of field key as the configuration
// of a token classification resource would hold it. The gctl-ro line rule
// uses it for a catalogue line of text that internal/redact already
// redacted as a whole document (where the resource type was known).
func RedactClassifierField(key string, v any) any {
	out, _ := redactClassifierConfig(map[string]any{key: v}).(map[string]any)

	return out[key]
}

// redactClassifierConfig redacts the configuration of a token
// classification resource: a label catalogue under labelCatalogueKeys keeps
// its labels and categories (value patterns still apply); everything else
// gets the ordinary rules.
func redactClassifierConfig(v any) any {
	cfg, ok := v.(map[string]any)
	if !ok {
		return Value(v)
	}

	kept := map[string]any{}

	for _, k := range labelCatalogueKeys {
		if c, ok := cfg[k]; ok && isLabelCatalogueValue(c) {
			kept[k] = patternsOnly(c)
			delete(cfg, k)
		}
	}

	out := redactMap(cfg)
	for k, c := range kept {
		out[k] = c
	}

	return out
}

// isLabelCatalogueValue holds for a label catalogue, as an object or a
// JSON string: at least minCatalogueEntries labels, each mapped to a
// category constant (MISCELLANEOUS, FINANCIAL_ACCOUNT) or to an entry
// {category: <constant>, description: <text>}. A value that is not a
// constant makes it an ordinary object, which the key rule redacts.
func isLabelCatalogueValue(v any) bool {
	m, ok := catalogueMap(v)
	if !ok || len(m) < minCatalogueEntries {
		return false
	}

	for k, e := range m {
		if !labelNameRE.MatchString(k) || String(k) != k || !isLabelEntry(e) {
			return false
		}
	}

	return true
}

func isLabelEntry(e any) bool {
	switch t := e.(type) {
	case string:
		return enumConstantRE.MatchString(t)
	case map[string]any:
		cat, _ := t["category"].(string)
		if !enumConstantRE.MatchString(cat) {
			return false
		}

		for k, f := range t {
			if _, isString := f.(string); !labelEntryFields[k] || !isString {
				return false
			}
		}

		return true
	}

	return false
}

// catalogueMap returns v as an object, decoding a JSON string.
func catalogueMap(v any) (map[string]any, bool) {
	if s, ok := v.(string); ok {
		trimmed := strings.TrimSpace(s)
		if !strings.HasPrefix(trimmed, "{") {
			return nil, false
		}

		var m map[string]any
		if json.Unmarshal([]byte(trimmed), &m) != nil {
			return nil, false
		}

		return m, true
	}

	m, ok := v.(map[string]any)

	return m, ok
}

// patternsOnly applies only the value-pattern rule to every string of a
// label catalogue (a description may still quote a credential). A JSON
// string is re-encoded only when that changed something.
func patternsOnly(v any) any {
	s, isString := v.(string)
	if !isString {
		return walkPatterns(v)
	}

	m, _ := catalogueMap(s)

	before, err := json.Marshal(m)
	if err != nil {
		return Mask
	}

	after, err := json.Marshal(walkPatterns(m))
	if err != nil {
		return Mask
	}

	if bytes.Equal(before, after) {
		return s
	}

	return string(after)
}

func walkPatterns(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, c := range t {
			t[k] = walkPatterns(c)
		}
	case string:
		return String(t)
	}

	return v
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}

	return false
}
