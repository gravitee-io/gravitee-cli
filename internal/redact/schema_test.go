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
	"testing"
)

// fb25Schema is the shape of the live jwt policy schema that FB-25 reported:
// a secret-named definition (authConfigurationToken) referenced from a
// property named "token", a password property and a description that reads
// like an assignment.
const fb25Schema = `{"definitions":{"authConfigurationToken":{"title":"Token","type":"object","required":["value"],
"properties":{"value":{"type":"string","title":"Token value","format":"password","minLength":1,"default":"tok-default-1234567"}}}},
"properties":{"auth":{"oneOf":[{"properties":{"token":{"$ref":"#/definitions/authConfigurationToken"},"type":{"const":"token"}}}]},
"password":{"type":"string","title":"Password","examples":["hunter2-example"]},
"append":{"type":"boolean","title":"Append the value (i.e. ?key=value&key=value&key=value)"},
"bearer":{"type":"string","description":"Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJlLXZhbHVl"}}}`

func TestSchemaKeepsTheVocabularyAndMasksOnlyValues(t *testing.T) {
	out, err := Schema([]byte(fb25Schema))
	if err != nil {
		t.Fatal(err)
	}

	s := string(out)

	for _, keep := range []string{
		`"$ref":"#/definitions/authConfigurationToken"`, `"title":"Token value"`, `"format":"password"`,
		`"minLength":1`, `"required":["value"]`, `"title":"Password"`, `?key=value&key=value`,
	} {
		if !strings.Contains(s, keep) && !strings.Contains(s, strings.ReplaceAll(keep, `&`, "&")) {
			t.Errorf("the schema lost %s: %s", keep, s)
		}
	}

	for _, gone := range []string{"tok-default-1234567", "hunter2-example", "c2lnbmF0dXJlLXZhbHVl", "********-1"} {
		if strings.Contains(s, gone) {
			t.Errorf("the schema still holds %q: %s", gone, s)
		}
	}
}

func TestSchemaTextMasksOnlyCredentialShapes(t *testing.T) {
	cases := map[string]bool{
		"Append it to the query (?key=value&token=value&secret=x) for each": false,
		"password: the password of the user, kept in the vault":             false,
		"short":                      false,
		"Basic dXNlcjpwYXNzd29yZA==": true,
		"connect to https://bob:pw@db.example.com/x": true,
		"use sk-abcdefghijklmnopqrstuvwx as the key": true,
	}

	for in, masked := range cases {
		if got := schemaText(in) != in; got != masked {
			t.Errorf("schemaText(%q) masked = %t, want %t (%q)", in, got, masked, schemaText(in))
		}
	}
}

func TestSchemaFallsBackForBodiesThatAreNotOneDocument(t *testing.T) {
	if out, err := Schema([]byte("  ")); err != nil || string(out) != "  " {
		t.Fatalf("empty body: %q %v", out, err)
	}

	out, err := Schema([]byte(`not json: password=p4ssw0rd-two-docs`))
	if err != nil || strings.Contains(string(out), "p4ssw0rd-two-docs") {
		t.Fatalf("text body: %q %v", out, err)
	}
}

func TestSchemaLabelMapKeepsLabelsAndMasksTokens(t *testing.T) {
	v := SchemaValue(map[string]any{"titleMap": map[string]any{
		"A": "Pass ?key=value in the query", "B": "Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJlLXZhbHVl", "C": 3,
	}})

	m, _ := v.(map[string]any)["titleMap"].(map[string]any)
	b, _ := m["B"].(string)
	if m["A"] != "Pass ?key=value in the query" || strings.Contains(b, "c2lnbmF0dXJl") || m["C"] == nil {
		t.Fatalf("titleMap = %v", m)
	}

	if got, _ := SchemaValue(map[string]any{"enumLabelMap": "not-a-map"}).(map[string]any); got["enumLabelMap"] != "not-a-map" {
		t.Fatalf("a label map that is not an object = %v", got)
	}
}

// The SEC-02 name/value rule applies inside a schema; a long credential
// query value in schema text is masked, a short placeholder is not.
func TestSchemaNameValueRuleAndQueryValues(t *testing.T) {
	v := SchemaValue(map[string]any{
		"headers": []any{
			map[string]any{"name": "Authorization", "value": "Bearer abcdefghijklmnopqrstuvwxyz"},
			map[string]any{"name": "X-Trace", "value": "t-1"},
		},
		"description": "See https://api.example.com/v1?token=short and https://api.example.com/v1?api_key=AbCdEf0123456789xyz",
	})

	m, _ := v.(map[string]any)
	hs, _ := m["headers"].([]any)
	auth, _ := hs[0].(map[string]any)
	trace, _ := hs[1].(map[string]any)

	if auth["value"] != Mask || trace["value"] != "t-1" {
		t.Fatalf("headers = %v", hs)
	}

	d, _ := m["description"].(string)
	if !strings.Contains(d, "?token=short") || strings.Contains(d, "AbCdEf0123456789xyz") {
		t.Fatalf("description = %q", d)
	}
}

// SEC-8: below a secret-named property a string under a keyword that is
// not schema vocabulary (x-value) is a value and is masked, a list of
// scalars too; the vocabulary stays. An object with an API key's markers
// masks its key (the gctl-ro shape rule, now in both binaries).
func TestSchemaMasksNonVocabularyValuesUnderSecretProperties(t *testing.T) {
	doc := `{"properties":{"clientSecret":{"type":"string","title":"Client secret","format":"password",
"x-value":"xval-canary-0123456789","x-list":["xlist-canary-0123456789"],"required":["a"],"minLength":3},
"notes":{"type":"string","x-value":"public-hint"}},
"example-key":{"key":"apikey-canary-0123456789","revoked":false,"expired":false},
"metadata":{"key":"plain-metadata-key","format":"string"}}`

	out, err := Schema([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}

	s := string(out)

	for _, gone := range []string{"xval-canary", "xlist-canary", "apikey-canary"} {
		if strings.Contains(s, gone) {
			t.Errorf("still holds %s: %s", gone, s)
		}
	}

	for _, keep := range []string{`"title":"Client secret"`, `"format":"password"`, `"required":["a"]`, `"minLength":3`,
		`"x-value":"public-hint"`, `"key":"plain-metadata-key"`} {
		if !strings.Contains(s, keep) {
			t.Errorf("lost %s: %s", keep, s)
		}
	}

	if isScalarValue([]any{}) || isScalarValue([]any{map[string]any{}}) || isScalarValue(float64(1)) {
		t.Fatal("isScalarValue")
	}
}
