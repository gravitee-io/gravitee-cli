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

package gammafake

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

// TestWP5CatalogR2S5KeepsTheLiveRules pins the answers recorded live in
// spikes WP5-R12: _fetchRemote refuses hosts that are not public (400
// remote.uri.disallowed-host) and a missing example.com path (400
// remote.content.not-found) and answers the root; a knowledge PUT takes a
// taken name and a definition without a type (200, PG-WP5-8); the model an
// LLM proxy uses answers 409 model.in_use {code, details{count, proxies},
// message} on both delete routes and stays readable.
func TestWP5CatalogR2S5KeepsTheLiveRules(t *testing.T) {
	s := New(t)
	cat := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	do := func(method, path string, body any) (int, map[string]any) {
		t.Helper()

		var rd *bytes.Reader

		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}

		req, _ := http.NewRequest(method, cat+path, rd) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	for uri, want := range map[string]string{
		"http://127.0.0.1:1/x": "remote.uri.disallowed-host", "http://localhost/x": "remote.uri.disallowed-host",
		"http://[::1]/x": "remote.uri.disallowed-host", "http://10.0.0.1/x": "remote.uri.disallowed-host",
		"http://app.localhost/x": "remote.uri.disallowed-host", "ftp://example.com/": "remote.uri.disallowed-host",
		"https://example.com/nothing-here": "remote.content.not-found",
	} {
		if status, m := do(http.MethodPost, "/knowledge/_fetchRemote", map[string]string{"uri": uri}); status != http.StatusBadRequest || m["code"] != want {
			t.Fatalf("_fetchRemote %s: %d %v, want 400 %s", uri, status, m["code"], want)
		}
	}

	if status, m := do(http.MethodPost, "/knowledge/_fetchRemote", map[string]string{"uri": "https://example.com/"}); status != http.StatusOK || m["uri"] != "https://example.com/" || m["sizeBytes"] == nil {
		t.Fatalf("_fetchRemote of the example.com root: %d %v", status, m)
	}

	mk := func(name string) string {
		status, m := do(http.MethodPost, "/knowledge", map[string]any{"sourceId": "s", "definition": map[string]any{"name": name, "type": "text", "content": "c"}})
		if status != http.StatusCreated {
			t.Fatalf("create %s: %d", name, status)
		}

		id, _ := m["id"].(string)

		return id
	}

	k1 := mk("one")
	mk("two")

	for _, def := range []map[string]any{{"name": "TWO", "type": "text", "content": "c"}, {"name": "one", "content": "c"}} {
		if status, _ := do(http.MethodPut, "/knowledge/"+k1, map[string]any{"sourceId": "s", "definition": def}); status != http.StatusOK {
			t.Fatalf("knowledge PUT %v: %d, want 200 (live)", def, status)
		}
	}

	if status, m := do(http.MethodGet, "/knowledge/9a1c7e52-0000-4000-8000-00000000beef", nil); status != http.StatusOK || m["kind"] != "knowledge" {
		t.Fatalf("an unknown knowledge id: %d kind %v", status, m["kind"])
	}

	for _, route := range []string{"/models/", "/items/"} {
		status, m := do(http.MethodDelete, route+WP5InUseModel, nil)
		details, _ := m["details"].(map[string]any)

		if status != http.StatusConflict || m["code"] != "model.in_use" || details["count"] == nil || details["proxies"] == nil {
			t.Fatalf("DELETE %s of the used model: %d %v", route, status, m)
		}
	}

	if status, _ := do(http.MethodGet, "/models/"+WP5InUseModel, nil); status != http.StatusOK {
		t.Fatalf("the used model after the refused deletes: %d", status)
	}
}
