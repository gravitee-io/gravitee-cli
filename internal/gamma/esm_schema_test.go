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

// The ESM connection schema goes through RedactSchema (spike WP12-R2S3):
// every canary of the esm corpus schema case is masked, and the type,
// title and $ref of the secret-named properties stay.
func TestESMConnectionSchemaOnTheCorpusCase(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "redact", "testdata", "corpus", "esm.json"))
	if err != nil {
		t.Fatal(err)
	}

	var cf struct {
		Cases []struct {
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"cases"`
	}

	if err = json.Unmarshal(raw, &cf); err != nil {
		t.Fatal(err)
	}

	found := false

	for _, c := range cf.Cases {
		if !strings.HasPrefix(c.Name, "connection schema") {
			continue
		}

		found = true
		canaries := redact.NewCanaries()

		expanded, err := canaries.Expand(c.Input)
		if err != nil {
			t.Fatal(err)
		}

		fc := &client.FakeClient{GetFunc: func(string) ([]byte, error) { return expanded, nil }}

		out, err := testService(fc).ESMConnectionSchema("")
		if err != nil {
			t.Fatal(err)
		}

		if leaked := canaries.FindIn(string(out)); len(leaked) > 0 {
			t.Fatalf("%d canaries survived the connection schema", len(leaked))
		}

		var v map[string]any
		_ = json.Unmarshal(out, &v)

		if at(v, "properties", "mechanism", "properties", "password", "title") != "Password" ||
			at(v, "properties", "keyStore", "properties", "keyPassword", "$ref") != "#/gioExternalDefinitions/sslKeyStoreKeyPassword" ||
			at(v, "gioExternalDefinitions", "sslKeyStoreKeyPassword", "format") != "password" {
			t.Fatalf("the vocabulary of a secret-named property was masked: %s", out)
		}
	}

	if !found {
		t.Fatal("no connection schema case in the esm corpus")
	}
}
