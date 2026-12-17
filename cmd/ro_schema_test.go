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

package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// liveJWTSchema is the shape of the live jwt policy schema as observed live.
const liveJWTSchema = `{"definitions":{"authConfigurationToken":{"title":"Token","type":"object","required":["value"],
"properties":{"value":{"type":"string","title":"Token value","format":"password","default":"tok-default-1234567"}}}},
"properties":{"revocationCheck":{"properties":{"auth":{"oneOf":[{"properties":{"token":{"$ref":"#/definitions/authConfigurationToken"},
"type":{"const":"token"}}}]}}}}}`

// TestSchemaVocabularyOnGctlRO: every schema leaf prints the schema
// rule in gctl-ro as in gctl: the token property keeps its $ref, the
// secret-named definition its title and format; only the default is masked.
func TestSchemaVocabularyOnGctlRO(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/schema") && !strings.HasSuffix(r.URL.Path, "/_schema") {
			http.Error(w, `{"message":"no fake route"}`, http.StatusNotFound)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(liveJWTSchema))
	}))
	t.Cleanup(srv.Close)
	roEnv(t, srv.URL)

	commands := [][]string{
		{"ai", "plugin", "schema", "jwt", "-o", "json"},
		{"ai", "plugin", "schema", "jwt", "-o", "yaml"},
		{"apim", "plugin", "schema", "jwt", "--type", "policies", "-o", "json"},
		{"apim", "plugin", "schema", "jwt", "--type", "policies", "-o", "yaml"},
		{"ai", "esm", "connection", "schema", "-o", "json"},
		{"ai", "llm-proxy", "schema", "-o", "json"},
	}

	for _, ro := range []bool{true, false} {
		for _, args := range commands {
			name := strings.Join(args, " ")

			stdout, stderr, code := execRoot(t, ro, args...)
			if code != 0 {
				t.Fatalf("ro=%t %s: exit %d, %s", ro, name, code, stderr)
			}

			for _, keep := range []string{"#/definitions/authConfigurationToken", "Token value", "password"} {
				if !strings.Contains(stdout, keep) {
					t.Errorf("ro=%t %s: the schema lost %q:\n%s", ro, name, keep, stdout)
				}
			}

			if strings.Contains(stdout, "tok-default-1234567") || strings.Contains(stdout, "********-1") {
				t.Errorf("ro=%t %s: a default value or a masked key:\n%s", ro, name, stdout)
			}
		}
	}
}
