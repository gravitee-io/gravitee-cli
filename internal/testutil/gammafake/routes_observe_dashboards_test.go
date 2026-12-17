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
	"io"
	"net/http"
	"testing"
)

// observePut is a dashboard PUT with If-Match.
func observePut(t *testing.T, url, ifMatch, body string) (int, map[string]any) {
	t.Helper()

	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader([]byte(body))) //nolint:noctx // local test server
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+DefaultToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", ifMatch)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	data, _ := io.ReadAll(resp.Body)

	var doc map[string]any
	_ = json.Unmarshal(data, &doc)

	return resp.StatusCode, doc
}

// TestDashboardRules: the 4.14.3 dashboard rules.
func TestDashboardRules(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability/dashboards"

	for body, want := range map[string]int{
		`{"id":"x","title":"t"}`:                                    http.StatusBadRequest, // module required
		`{"id":"x","title":"t","module":"AIM"}`:                     http.StatusBadRequest,
		`{"title":"t","module":"aim"}`:                              http.StatusBadRequest, // id required
		`{"id":"x","title":"t","module":"aim","widgets":[{"a":1}]}`: http.StatusBadRequest,
		`{"id":"d1","title":"t","module":"aim","foo":1,"filters":[{"name":"API","operator":"IN","value":["a"]}]}`: http.StatusCreated,
	} {
		if status, _ := observeDo(t, http.MethodPost, base, body); status != want {
			t.Errorf("POST %s: %d, want %d", body, status, want)
		}
	}

	status, doc := observeDo(t, http.MethodGet, base+"/d1", "")
	f, _ := doc["filters"].([]any)

	first := map[string]any{}
	if len(f) == 1 {
		first, _ = f[0].(map[string]any)
	}

	if status != http.StatusOK || doc["foo"] != nil || doc["widgets"] != nil || len(f) != 1 || first["editable"] != false {
		t.Fatalf("stored: %d %s", status, observeAsJSON(doc))
	}

	if status, _ = observeDo(t, http.MethodPost, base, `{"id":"d1","title":"t","module":"aim"}`); status != http.StatusInternalServerError {
		t.Errorf("second POST: %d, want 500", status)
	}

	if status, _ = observeDo(t, http.MethodPost, base, `{"id":"d2","title":"t","module":"esm"}`); status != http.StatusCreated {
		t.Fatalf("esm POST: %d", status)
	}

	for q, want := range map[string]int{"": 2, "?module=aim": 1, "?module=esm": 1, "?module=apim": 0} {
		status, doc = observeDo(t, http.MethodGet, base+q, "")
		if data, _ := doc["data"].([]any); status != http.StatusOK || len(data) != want {
			t.Errorf("list%s: %d, %d items, want %d", q, status, len(data), want)
		}
	}

	if status, _ = observeDo(t, http.MethodGet, base+"?module=BOGUS", ""); status != http.StatusBadRequest {
		t.Errorf("list of a bad module: %d", status)
	}
}

// TestDashboardPutRules: PUT needs a title, ignores a module change, keeps
// an empty description and is stale on an old If-Match.
func TestDashboardPutRules(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability/dashboards"

	if status, _ := observeDo(t, http.MethodPost, base, `{"id":"d1","title":"t","module":"aim"}`); status != http.StatusCreated {
		t.Fatalf("POST: %d", status)
	}

	if status, _ := observePut(t, base+"/d1", `"1"`, `{"module":"aim"}`); status != http.StatusBadRequest {
		t.Errorf("PUT without title: %d", status)
	}

	status, doc := observePut(t, base+"/d1", `"1"`, `{"title":"t2","module":"esm","description":""}`)
	if status != http.StatusOK || doc["module"] != "aim" || doc["description"] != "" || doc["version"] != float64(2) {
		t.Fatalf("PUT: %d %s", status, observeAsJSON(doc))
	}

	if status, _ := observePut(t, base+"/d1", `"1"`, `{"title":"t3"}`); status != http.StatusPreconditionFailed {
		t.Errorf("stale PUT: %d", status)
	}
}
