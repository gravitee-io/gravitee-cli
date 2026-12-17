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

package token

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// FB-33: am token list has -o json; the token value is masked, the
// metadata kept.
func TestTokenListJSONMasksTheValue(t *testing.T) {
	const value = "tok-value-must-not-print-123456"

	fake := &client.FakeClient{GetFunc: func(string) ([]byte, error) {
		return []byte(`[{"id":"token-1","name":"ci","token":"` + value + `"}]`), nil
	}}

	f, out := newTestFactory(fake, false)
	cmd := NewTokenCmd(f)
	cmd.SetArgs([]string{"list", "--user", "user-1", "-o", "json"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	var items []map[string]any
	if err := json.Unmarshal(out.Bytes(), &items); err != nil || strings.Contains(out.String(), value) {
		t.Fatalf("output = %s (%v)", out.String(), err)
	}

	if len(items) != 1 || items[0]["id"] != "token-1" || items[0]["name"] != "ci" {
		t.Fatalf("items = %v", items)
	}
}
