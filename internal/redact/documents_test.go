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
	"encoding/json"
	"strings"
	"testing"
)

// A name that ends in an identifier "key" is secret only when the rest of
// it is.
func TestIsSecretNameIdentifierKeys(t *testing.T) {
	for name, want := range map[string]bool{
		"retrieval_context_key": false, "X-Cache-Key": false, "routing.key": false, "key_id": false, "keyName": false,
		"accessKeyId": false, "session_cache_key": true, "auth_cache_key": true, "api_key": true, "x-functions-key": true,
		"key": true, "X-Api-Key": true, "secret_context_key": true,
		// a primary key is a credential (Azure-style subscription key pairs),
		// and only the semantic cache's context key is an identifier.
		"primaryKey": true, "primary_key": true, "X-Primary-Key": true, "secondaryKey": true,
		"X-Encryption-Context-Key": true, "context_key": true, "RetrievalContextKey": false,
	} {
		if got := IsSecretName(name); got != want {
			t.Errorf("IsSecretName(%q) = %v, want %v", name, got, want)
		}
	}
}

// A primary key or an encryption context key is masked in a key/value
// parameter, a header map and a name/value header list alike.
func TestPrimaryKeyIsMaskedEverywhere(t *testing.T) {
	const canary = "PRIMARYk3y7Lm2Qz9Wx4Rt"

	in := map[string]any{
		"parameters": []any{map[string]any{"key": "primaryKey", "value": canary},
			map[string]any{"key": "retrieval_context_key", "value": "tenant"}},
		"headers":    map[string]any{"X-Primary-Key": canary, "Accept": "json"},
		"addHeaders": []any{map[string]any{"name": "X-Encryption-Context-Key", "value": canary}},
	}

	data, err := Marshal(Value(in))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(data), canary) || !strings.Contains(string(data), "tenant") || !strings.Contains(string(data), "json") {
		t.Fatalf("redacted = %s", data)
	}
}

// Configuration documents without a credential come back byte for byte:
// an inline OpenAPI document and a PII label catalogue (both as JSON
// strings, as an API definition stores them).
func TestConfigurationDocumentsRoundTrip(t *testing.T) {
	openapi := `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},` +
		`"components":{"schemas":{"Login":{"properties":{"password":{"type":"string"},"token":{"type":"string","format":"jwt"}}}}}}`
	catalogue := `{"access_token":{"category":"CREDENTIAL","description":"Access token"},"api_key":{"category":"CREDENTIAL"},` +
		`"password":{"category":"CREDENTIAL","label":"Password"},"email":{"category":"CONTACT"}}`
	mapping := `{"AGE":"MISCELLANEOUS","PASSWORD":"CREDENTIAL","SECRET":"CREDENTIAL","EMAIL_ADDRESS":"CONTACT"}`

	in := map[string]any{"resources": []any{
		map[string]any{"type": "content-provider-inline-resource", "configuration": map[string]any{"content": openapi}},
		map[string]any{"type": "ai-model-token-classification-remote",
			"configuration": map[string]any{"catalogLabels": catalogue, "mapping": mapping}},
	}}

	out, _ := Value(in).(map[string]any)
	res, _ := out["resources"].([]any)
	content, _ := res[0].(map[string]any)["configuration"].(map[string]any)
	cfg, _ := res[1].(map[string]any)["configuration"].(map[string]any)
	cfg["content"] = content["content"]

	for k, want := range map[string]string{"content": openapi, "catalogLabels": catalogue, "mapping": mapping} {
		if cfg[k] != want {
			t.Errorf("%s changed:\n got %v\nwant %s", k, cfg[k], want)
		}
	}

	// A credential in a catalogue description is still masked, and the
	// string is re-encoded.
	quoted := strings.Replace(catalogue, "Access token", "Access token, e.g. sk-"+strings.Repeat("a", 24), 1)

	got, _ := redactClassifierConfig(map[string]any{"catalogLabels": quoted}).(map[string]any)
	if s, _ := got["catalogLabels"].(string); !strings.Contains(s, Mask) || !json.Valid([]byte(s)) || strings.Contains(s, "sk-aaa") {
		t.Fatalf("catalogue with a quoted key = %v", got["catalogLabels"])
	}
}

// The label catalogue exemption holds only in a token classification
// resource, and only for category constants without a digit: an upper-case
// secret under a credential-named label is masked everywhere else.
func TestLabelCatalogueLookAlikesAreMasked(t *testing.T) {
	const seed = "ZQ7KP2VX9MLR4TNW8CYB"

	upper := map[string]any{"DB_PASSWORD": seed, "API_KEY": "ABCDEF", "USER": "ADMIN", "HOST": "DB"}
	long := map[string]any{"DB_PASSWORD": "ZQKPVXMLRTNWCYBAZQKPVXMLRTNWCYBAQ", "API_KEY": "ABCDEFGH", "USER": "ADMIN", "HOST": "DBHOST"}
	described := `{"password":{"category":"CREDENTIAL","description":"pw is opaque"},"a":{"category":"X_Y"},` +
		`"b":{"category":"X_Y"},"c":{"category":"X_Y"}}`

	for name, in := range map[string]map[string]any{
		"generic mapping":        {"mapping": upper},
		"generic mapping string": {"mapping": mustJSON(t, upper)},
		"generic catalogLabels":  {"catalogLabels": described},
		"other resource type":    {"type": "content-provider", "configuration": map[string]any{"mapping": upper}},
		"classifier, digits":     {"type": "ai-model-token-classification", "configuration": map[string]any{"mapping": upper}},
		"classifier, over 32":    {"type": "ai-model-token-classification", "configuration": map[string]any{"mapping": long}},
	} {
		data, err := Marshal(Value(in))
		if err != nil {
			t.Fatal(err)
		}

		for _, v := range []string{seed, "ZQKPVXMLRTNWCYBAZQKPVXMLRTNWCYBAQ", "pw is opaque"} {
			if strings.Contains(string(data), v) {
				t.Errorf("%s: %s kept in %s", name, v, data)
			}
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestLabelCatalogueAndOpenAPIShapes(t *testing.T) {
	for name, v := range map[string]any{
		"too small":         map[string]any{"A": "X", "B": "Y"},
		"not a constant":    map[string]any{"A": "X", "B": "X", "C": "X", "D": "lower"},
		"entry extra field": map[string]any{"A": "X", "B": "X", "C": "X", "D": map[string]any{"category": "X", "value": "v"}},
		"entry no category": map[string]any{"A": "X", "B": "X", "C": "X", "D": map[string]any{"description": "d"}},
		"entry non-string":  map[string]any{"A": "X", "B": "X", "C": "X", "D": map[string]any{"category": "X", "label": 1.0}},
		"label with dash":   map[string]any{"A": "X", "B": "X", "C": "X", "a-b": "X"},
		"list":              []any{"A", "B", "C", "D"},
		"string not json":   "{not json",
		"string not object": "[1,2,3,4]",
	} {
		if isLabelCatalogueValue(v) {
			t.Errorf("%s: read as a label catalogue", name)
		}
	}

	for name, m := range map[string]map[string]any{
		"no version":     {"openapi": "", "paths": map[string]any{}},
		"word version":   {"swagger": "two", "paths": map[string]any{}},
		"no paths":       {"openapi": "3.1.0", "info": map[string]any{}},
		"numeric":        {"openapi": 3.0, "paths": map[string]any{}},
		"swagger is doc": {"swagger": "2.0", "definitions": map[string]any{}},
	} {
		if got := isOpenAPIDocument(m); got != (name == "swagger is doc") {
			t.Errorf("%s: isOpenAPIDocument = %v", name, got)
		}
	}
}

// An OpenAPI document keeps its schema vocabulary but not a long
// credential written as an assignment, nor values under a secret-named
// object that is not a document object.
func TestOpenAPIDocumentKeepsAssignmentRule(t *testing.T) {
	const canary = "Qz9Wx4Rt7Lm2Pk8N"

	doc := map[string]any{"openapi": "3.0.0", "paths": map[string]any{},
		"info": map[string]any{"title": "t", "description": "use password=" + canary + "; password: the user's password; " +
			"api_key=<your key>"},
		"credentials": map[string]any{"description": canary},
		"components": map[string]any{
			"securitySchemes": map[string]any{"api_key": map[string]any{"type": "apiKey", "name": "X-Api-Key", "in": "header",
				"description": "the API key"}},
			"parameters": map[string]any{"token": map[string]any{"name": "token", "in": "query", "description": "the token"}},
			"schemas": map[string]any{"Login": map[string]any{"properties": map[string]any{
				"password": map[string]any{"type": "string", "description": "the password"}}}},
		}}

	for name, in := range map[string]any{
		"object": doc,
		"string": map[string]any{"content": mustJSON(t, doc)},
	} {
		data, err := Marshal(Value(in))
		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(string(data), canary) {
			t.Errorf("%s: the canary is kept: %s", name, data)
		}

		for _, keep := range []string{"the user's password", "<your key>", "the API key", "the token", "the password", "apiKey"} {
			if !strings.Contains(string(data), keep) {
				t.Errorf("%s: %q is masked: %s", name, keep, data)
			}
		}
	}
}

// RedactClassifierField redacts one catalogue field as a token
// classification resource holds it (the gctl-ro line rule).
func TestRedactClassifierField(t *testing.T) {
	mapping := `{"AGE":"MISCELLANEOUS","PASSWORD":"CREDENTIAL","SECRET":"CREDENTIAL","EMAIL_ADDRESS":"CONTACT"}`
	if !IsLabelCatalogueKey("mapping") || !IsLabelCatalogueKey("catalogLabels") || IsLabelCatalogueKey("headers") {
		t.Fatal("catalogue keys")
	}

	if got := RedactClassifierField("mapping", mapping); got != mapping {
		t.Fatalf("catalogue changed: %v", got)
	}

	seeded := `{"PASSWORD":"ZQ7KP2VX9MLR4TNW8CYB","A":"B_C","D":"E_F","G":"H_I"}`
	if got, _ := RedactClassifierField("mapping", seeded).(string); strings.Contains(got, "ZQ7KP2VX9MLR4TNW8CYB") {
		t.Fatalf("seed kept: %v", got)
	}
}
