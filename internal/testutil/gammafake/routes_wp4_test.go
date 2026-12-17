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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The wp4-llm routes answer every GET the llm-proxy, provider, model and
// auth-profile leaves make, with JSON, through the real
// router (agent-UX suites drive the leaves against these).
func TestWP4RoutesServe(t *testing.T) {
	s := New(t)
	base := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	id := "b7639b7f-2ce1-5bed-a472-3d83ff59ccd6"

	for _, path := range []string{
		base + "/llm-proxies?page=0&perPage=10", base + "/llm-proxies/" + id, base + "/llm-proxies/" + id + "/flows",
		base + "/llm-proxies/_schema", base + "/llm-proxies/" + id + "/_export", base + "/providers", base + "/providers/" + id,
		base + "/providers/_services", base + "/providers/models", base + "/providers/" + id + "/models/" + id,
		base + "/auth-profiles", base + "/auth-profiles/" + id, base + "/auth-profiles/" + id + "/usages",
		"/management/organizations/DEFAULT/environments/DEFAULT/settings",
	} {
		resp, err := http.Get(s.URL + path) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		var v any

		err = json.NewDecoder(resp.Body).Decode(&v)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK || err != nil {
			t.Errorf("GET %s: %d (%v)", path, resp.StatusCode, err)
		}
	}

	// Past the end of the llm list is the recorded 400 pagination.invalid.
	resp, err := http.Get(s.URL + base + "/llm-proxies?page=9&perPage=10") //nolint:noctx // local test server
	if err != nil {
		t.Fatal(err)
	}

	defer resp.Body.Close()

	var body struct {
		TechnicalCode string `json:"technicalCode"`
	}

	_ = json.NewDecoder(resp.Body).Decode(&body)

	if resp.StatusCode != http.StatusBadRequest || !strings.HasPrefix(body.TechnicalCode, "pagination.") {
		t.Fatalf("past the end: %d %q", resp.StatusCode, body.TechnicalCode)
	}
}

// The wp4-llm write routes answer the recorded shapes (201 with an id, 204
// with no body) and are logged as mutations; the reads are not.
func TestWP4WriteRoutesAnswerAndLog(t *testing.T) {
	s := New(t)
	base := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	id := "b7639b7f-2ce1-5bed-a472-3d83ff59ccd6"

	do := func(method, path string) (int, []byte) {
		t.Helper()

		req, err := http.NewRequest(method, s.URL+path, strings.NewReader(`{}`)) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}

		return resp.StatusCode, body
	}

	var c struct {
		ID string `json:"id"`
	}

	status, body := do(http.MethodPost, base+"/llm-proxies")
	if err := json.Unmarshal(body, &c); status != http.StatusCreated || err != nil || c.ID != id {
		t.Fatalf("POST llm-proxies: %d %q (%v)", status, c.ID, err)
	}

	for _, w := range []struct{ method, path string }{
		{http.MethodPut, base + "/llm-proxies/" + id + "/flows"}, {http.MethodDelete, base + "/deployable/" + id},
	} {
		if status, body := do(w.method, w.path); status != http.StatusNoContent || len(body) != 0 {
			t.Errorf("%s %s: %d %q, want 204 and no body", w.method, w.path, status, body)
		}
	}

	do(http.MethodGet, base+"/auth-profiles?page=1&perPage=100")

	got := make([]string, 0, 3)
	for _, m := range s.MutatingRequests() {
		got = append(got, m.String())
	}

	if want := "POST " + base + "/llm-proxies,PUT " + base + "/llm-proxies/" + id + "/flows,DELETE " + base + "/deployable/" + id; strings.Join(got, ",") != want {
		t.Fatalf("mutations = %v", got)
	}

	all := s.Requests()
	if last := all[len(all)-1].String(); last != "GET "+base+"/auth-profiles?page=1&perPage=100" {
		t.Fatalf("the list read logs as %q", last)
	}
}

// A fixture the routes name but the recording lacks answers 500, never a
// made-up body; an {"emptyBody":true} recording has no body.
func TestWP4FixtureEdges(t *testing.T) {
	if resp := Fixture("aim.no-such-recording")(nil); resp.Status != http.StatusInternalServerError {
		t.Fatalf("missing fixture: %d", resp.Status)
	}

	if _, err := LoadFixture("aim.no-such-recording"); err == nil {
		t.Fatal("LoadFixture of a missing recording did not fail")
	}

	if resp, err := LoadFixture("modules.bogus-bearer"); err != nil || len(resp.Body) != 0 || resp.Status == 0 {
		t.Fatalf("emptyBody fixture: %d %q (%v)", resp.Status, resp.Body, err)
	}
}

// A response keeps the handler's own headers (an export download sets its
// Content-Type) and an unset status is 200.
func TestWP4ResponseHeadersAndDefaultStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	write(rec, Response{Header: http.Header{"Content-Type": {"application/x-yaml"}}, Body: []byte("a: 1\n")})

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-yaml" || rec.Body.String() != "a: 1\n" {
		t.Fatalf("write: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}
