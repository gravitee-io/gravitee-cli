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

package authz

import (
	"encoding/json"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// TestEntityReadBackToleratesIngressMasks: an entity whose attributes hold
// secret shapes reads back masked (ingress redaction); the bulk read-back
// takes those masks from the stored copy, so a successful write is not a
// mismatch, while a real difference in a visible attribute still is.
func TestEntityReadBackToleratesIngressMasks(t *testing.T) {
	sent := map[string]any{
		"entityId": "e1", "entityType": "MCPTool", "kind": "RESOURCE", "active": true,
		"attributes": map[string]any{
			"team":  "a",
			"jwt":   map[string]any{"signature": "HMAC_HS256", "resolverParameter": "s3cr3t-value"},
			"jks":   map[string]any{"storepass": "p1", "alias": "dr"},
			"list":  []any{map[string]any{"key": "note", "value": "v", "encrypted": true}},
			"n":     1,
			"empty": "",
		},
	}

	raw, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}

	red, err := redact.JSON(raw)
	if err != nil {
		t.Fatal(err)
	}

	var stored map[string]any
	if err := json.Unmarshal(red, &stored); err != nil {
		t.Fatal(err)
	}

	if sameEntity(sent, stored) {
		t.Fatal("control: the masked copy already equals the sent entity; the test proves nothing")
	}

	if !sameEntity(withStoredMasks(sent, stored), stored) {
		t.Fatal("a successful write of secret-shaped attributes reads back as a mismatch")
	}

	changed := map[string]any{}
	for k, v := range stored {
		changed[k] = v
	}

	storedAttrs, _ := stored["attributes"].(map[string]any)

	attrs := map[string]any{}
	for k, v := range storedAttrs {
		attrs[k] = v
	}

	attrs["team"] = "b"
	changed["attributes"] = attrs

	if sameEntity(withStoredMasks(sent, changed), changed) {
		t.Fatal("a changed visible attribute reads back as equal")
	}

	// A shorter stored list and an entity without attributes pass through.
	if got, _ := adoptMasks([]any{"a", "b"}, []any{redact.Mask}).([]any); len(got) != 2 {
		t.Fatalf("list of another length: %v", got)
	}

	plain := map[string]any{"entityId": "e2"}
	if out := withStoredMasks(plain, map[string]any{}); out["entityId"] != "e2" || len(out) != 1 {
		t.Fatalf("no attributes: %v", out)
	}
}
