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

package gamma

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// redactSchemaJSON runs RedactSchema and decodes the result.
func redactSchemaJSON(t *testing.T, in string) map[string]any {
	t.Helper()

	out, err := RedactSchema([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("not JSON: %s", out)
	}

	return v
}

func at(v any, path ...string) any {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}

	return v
}

// The vocabulary of a secret-named property (type, title, format,
// description, minLength, $ref, gioConfig.displayIf) survives; its value
// keywords (default, examples, example, const, enum) are masked deeply.
// Live shape: azure-foundry and oauth2 on 4.14.3 (spikes.md WP1-C9).
func TestRedactSchemaKeepsTheVocabularyOfSecretProperties(t *testing.T) {
	v := redactSchemaJSON(t, `{"type":"object","required":["clientSecret"],"properties":{
		"clientSecret":{"type":"string","title":"Client secret","format":"password","minLength":1,
			"description":"Client secret of the app registration","$ref":"#/definitions/x",
			"gioConfig":{"displayIf":{"$eq":{"value.authentication.type":"CLIENT_SECRET"}}},
			"default":"s3cr3t-default","examples":["ex-1",{"k":"v"}],"example":42,"const":"c0nst","enum":["e1","e2"]},
		"authentication":{"type":"object","properties":{"type":{"type":"string","enum":["CLIENT_SECRET","NONE"],
			"gioConfig":{"enumLabelMap":{"CLIENT_SECRET":"Client secret","NONE":"None"}}}}},
		"propagateApiKey":{"type":"boolean","title":"Propagate API Key to upstream API","default":false}}}`)

	cs := at(v, "properties", "clientSecret")
	for k, want := range map[string]any{
		"type": "string", "title": "Client secret", "format": "password", "minLength": 1.0,
		"description": "Client secret of the app registration", "$ref": "#/definitions/x",
	} {
		if got := at(cs, k); got != want {
			t.Errorf("clientSecret.%s = %v, want %v", k, got, want)
		}
	}

	if at(cs, "gioConfig", "displayIf", "$eq", "value.authentication.type") != "CLIENT_SECRET" {
		t.Errorf("displayIf changed: %v", at(cs, "gioConfig"))
	}

	for _, k := range []string{"default", "const", "example"} {
		if at(cs, k) != redact.Mask {
			t.Errorf("clientSecret.%s = %v, want the mask", k, at(cs, k))
		}
	}

	if b, _ := json.Marshal(at(cs, "examples")); string(b) != `["********",{"k":"********"}]` {
		t.Errorf("examples = %s", b)
	}

	if b, _ := json.Marshal(at(cs, "enum")); string(b) != `["********","********"]` {
		t.Errorf("enum = %s", b)
	}

	if b, _ := json.Marshal(v["required"]); string(b) != `["clientSecret"]` {
		t.Errorf("required = %s", b)
	}

	typ := at(v, "properties", "authentication", "properties", "type")
	if b, _ := json.Marshal(at(typ, "enum")); string(b) != `["CLIENT_SECRET","NONE"]` {
		t.Errorf("a non-secret enum changed: %s", b)
	}

	if at(typ, "gioConfig", "enumLabelMap", "CLIENT_SECRET") != "Client secret" {
		t.Errorf("a label changed: %v", at(typ, "gioConfig"))
	}

	pk := at(v, "properties", "propagateApiKey")
	if at(pk, "type") != "boolean" || at(pk, "title") != "Propagate API Key to upstream API" || at(pk, "default") != false {
		t.Errorf("propagateApiKey = %v", pk)
	}
}

// Values outside a secret-named property keep the generic rules: a value
// keyword holding a secret-keyed object is masked, a string directly below a
// secret-named key is masked, and a token pattern is masked anywhere (a
// description, a label, a plain default).
func TestRedactSchemaKeepsTheGenericRulesForValues(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	v := redactSchemaJSON(t, `{"type":"object","properties":{
		"headers":{"type":"object","default":{"apiKey":"plain-default-key","name":"X-Api-Key"}},
		"url":{"type":"string","default":"https://api.example.com","description":"Call it with Bearer `+jwt+`"},
		"scheme":{"type":"string","x-schema-form":{"titleMap":{"AUTHORIZATION":"Bearer `+jwt+`"}}}},
		"x-extra":{"password":"hunter2-literal","token":7}}`)

	if at(v, "properties", "headers", "default", "apiKey") != redact.Mask || at(v, "properties", "headers", "default", "name") != "X-Api-Key" {
		t.Errorf("headers.default = %v", at(v, "properties", "headers", "default"))
	}

	if at(v, "properties", "url", "default") != "https://api.example.com" {
		t.Errorf("a plain default changed: %v", at(v, "properties", "url", "default"))
	}

	if s, _ := at(v, "properties", "url", "description").(string); strings.Contains(s, jwt) {
		t.Errorf("a JWT in a description survived")
	}

	if s, _ := at(v, "properties", "scheme", "x-schema-form", "titleMap", "AUTHORIZATION").(string); strings.Contains(s, jwt) {
		t.Errorf("a JWT in a label survived")
	}

	if at(v, "x-extra", "password") != redact.Mask {
		t.Errorf("a string directly below a secret key survived: %v", at(v, "x-extra"))
	}
}

// Every canary of the corpus schema case is masked by RedactSchema too, and
// RedactSchema keeps what the generic rules keep plus the vocabulary of the
// secret-named properties.
func TestRedactSchemaOnTheCorpusCase(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "redact", "testdata", "corpus", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}

	var cf struct {
		Cases []struct {
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
			Keep  []string        `json:"keep"`
		} `json:"cases"`
	}

	if err := json.Unmarshal(raw, &cf); err != nil {
		t.Fatal(err)
	}

	found := false

	for _, c := range cf.Cases {
		if !strings.HasPrefix(c.Name, "a configuration schema") {
			continue
		}

		found = true
		canaries := redact.NewCanaries()

		expanded, err := canaries.Expand(c.Input)
		if err != nil {
			t.Fatal(err)
		}

		out, err := RedactSchema(expanded)
		if err != nil {
			t.Fatal(err)
		}

		if leaked := canaries.FindIn(string(out)); len(leaked) > 0 {
			t.Fatalf("%d canaries survived RedactSchema", len(leaked))
		}

		var v map[string]any
		_ = json.Unmarshal(out, &v)

		if at(v, "properties", "password", "format") != "password" || at(v, "properties", "apiKey", "type") != "string" {
			t.Fatalf("the vocabulary of a secret-named property was masked: %v", v["properties"])
		}
	}

	if !found {
		t.Fatal("no schema case in the plugin corpus")
	}
}

// Empty and non-JSON bodies: empty stays empty (the 204 of key-less), text
// gets the value-pattern rule.
func TestRedactSchemaEmptyAndText(t *testing.T) {
	if out, err := RedactSchema([]byte("  ")); err != nil || string(out) != "  " {
		t.Fatalf("empty: %q %v", out, err)
	}

	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	if out, err := RedactSchema([]byte("schema " + jwt)); err != nil || strings.Contains(string(out), jwt) {
		t.Fatalf("text: %q %v", out, err)
	}

	if out, err := RedactSchema([]byte(`{"a":1} {"b":2}`)); err != nil || !strings.HasPrefix(string(out), `{"a":1}`) {
		t.Fatalf("two documents: %q %v", out, err)
	}
}

// PluginSchema reads the raw body once and returns it through RedactSchema
// (route probe: the plugin-routes file); a client error passes through.
func TestPluginSchemaUsesRedactSchema(t *testing.T) {
	svc, rec := wp1Service(func(string) ([]byte, error) {
		return []byte(`{"properties":{"clientSecret":{"type":"string","default":"x"}}}`), nil
	}, nil)

	out, err := svc.PluginSchema(PluginKindResource, "oauth2")
	if err != nil || string(out) != `{"properties":{"clientSecret":{"default":"********","type":"string"}}}` {
		t.Fatalf("out %s err %v", out, err)
	}

	if calls := rec.Calls(); len(calls) != 1 || calls[0].String() != "GET /gamma/organizations/DEFAULT/plugins/resources/oauth2/schema" {
		t.Fatalf("calls %v", calls)
	}

	svc2, _ := wp1Service(func(string) ([]byte, error) { return nil, client.MapHTTPError(404, nil) }, nil)
	if _, err := svc2.PluginSchema(PluginKindPolicy, "nope"); err == nil {
		t.Fatal("a 404 must pass through")
	}

	if _, err := svc2.PluginSchema("bogus", "x"); err == nil {
		t.Fatal("an unknown kind must fail")
	}
}

// Mutant guard: secrecy is inherited below a secret-named property (a oneOf
// branch, a nested properties map), so a default deeper down is masked too.
func TestRedactSchemaSecrecyIsInherited(t *testing.T) {
	v := redactSchemaJSON(t, `{"properties":{"clientSecret":{"oneOf":[{"type":"string","default":"deep-default"}],
		"properties":{"inner":{"type":"string","examples":["deep-example"]}}}}}`)

	cs := at(v, "properties", "clientSecret")
	branches, _ := at(cs, "oneOf").([]any)

	if len(branches) != 1 || at(branches[0], "default") != redact.Mask || at(branches[0], "type") != "string" {
		t.Errorf("oneOf = %v", at(cs, "oneOf"))
	}

	if b, _ := json.Marshal(at(cs, "properties", "inner", "examples")); string(b) != `["********"]` {
		t.Errorf("nested examples = %s", b)
	}
}

// SR-WP1C-02: a number or an array directly below a secret-named key, and
// the value of a name/value pair naming a credential at any depth, are
// masked like the generic rules mask them; the vocabulary stays.
func TestRedactSchemaMasksNonObjectSecretsAndNameValuePairs(t *testing.T) {
	const (
		arr = "PLAINVALUE-AAAA-0123"
		nv  = "Basic PLAINNV-CCCC-0123"
	)

	for name, in := range map[string]string{
		"array under a secret key":  `{"properties":{"token":["` + arr + `"]}}`,
		"number under a secret key": `{"password":424242}`,
		"name/value pair":           `{"properties":{"h":{"x-sample":{"name":"Authorization","value":"` + nv + `"}}}}`,
	} {
		out, err := RedactSchema([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		for _, leak := range []string{arr, "PLAINNV-CCCC", "424242"} {
			if strings.Contains(string(out), leak) {
				t.Errorf("%s: %s survived: %s", name, leak, out)
			}
		}
	}

	// A property named "name" or "value" (a schema object) and a plain
	// name/value pair keep their vocabulary and values.
	v := redactSchemaJSON(t, `{"properties":{"name":{"type":"string","title":"Header name"},`+
		`"value":{"type":"string","title":"Header value"},"plain":{"x-sample":{"name":"Accept","value":"application/json"}},`+
		`"password":{"type":"string","title":"Password"}}}`)

	if at(v, "properties", "value", "title") != "Header value" || at(v, "properties", "name", "type") != "string" {
		t.Errorf("schema properties named name/value changed: %v", at(v, "properties"))
	}

	if at(v, "properties", "plain", "x-sample", "value") != "application/json" {
		t.Errorf("a non-secret name/value pair was masked")
	}

	if at(v, "properties", "password", "title") != "Password" {
		t.Errorf("the vocabulary of a secret-named property was masked")
	}
}
