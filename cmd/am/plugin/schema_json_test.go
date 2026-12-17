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

package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// FB-29: am plugin schema -o json|yaml prints the schema document.
func TestPluginSchemaStructuredOutput(t *testing.T) {
	data := []byte(`{"type":"object","properties":{"clientId":{"type":"string","title":"Client ID"}}}`)

	for _, format := range []string{"json", "yaml"} {
		fake := &client.FakeClient{GetFunc: func(string) ([]byte, error) { return data, nil }}
		f, out := newTestFactory(fake, false)

		cmd := NewPluginCmd(f)
		cmd.SetArgs([]string{"schema", "idp", "github-am-idp", "-o", format})

		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}

		if format == "json" {
			var doc map[string]any
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc["properties"] == nil {
				t.Fatalf("json: %s", out.String())
			}
		} else if !strings.Contains(out.String(), "clientId:") || strings.Contains(out.String(), "Schema:") {
			t.Fatalf("yaml: %s", out.String())
		}
	}
}

// A body that is not JSON is an error on the structured path.
func TestPluginSchemaDocumentInvalidJSON(t *testing.T) {
	for _, args := range [][]string{{"-o", "json"}, {"-o", "yaml"}} {
		fake := &client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(`{not json`), nil }}
		f, _ := newTestFactory(fake, false)

		cmd := NewPluginCmd(f)
		cmd.SetArgs(append([]string{"schema", "idp", "x"}, args...))

		if err := cmd.Execute(); err == nil {
			t.Fatalf("%v: no error", args)
		}
	}
}
