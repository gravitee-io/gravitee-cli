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

//go:build e2e_gamma

package aie2e

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The child ids a create answer returns (a provider's models) are this
// run's: a write under them passes the fence. Ids of children in any other
// answer (a GET, a refused create, another collection) stay unknown.
func TestFenceRegistersCreatedChildren(t *testing.T) {
	t.Cleanup(func() { delete(createCollections, "dr-test-parents"); delete(createdChildren, "dr-test-parents") })

	registerCreateCollection("dr-test-parents", "/name")
	registerPathWord("dr-test-parents", "dr-test-kids")
	t.Cleanup(func() { delete(pathWords, "dr-test-parents"); delete(pathWords, "dr-test-kids") })
	registerCreatedChildren("dr-test-parents", "/kids/*/id")

	const (
		parent = "11111111-2222-4333-8444-00000000000a"
		kid    = "11111111-2222-4333-8444-00000000000b"
		other  = "11111111-2222-4333-8444-00000000000c"
	)

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"` + parent + `","kids":[{"id":"` + kid + `"},{"name":"no id"},"x"]}`))
		case http.MethodGet:
			_, _ = w.Write([]byte(`{"id":"` + parent + `","kids":[{"id":"` + other + `"}]}`))
		}
	}))
	t.Cleanup(up.Close)

	p := writeProxy(t, up.URL)
	kidPath := func(id string) string { return tAIM + "/dr-test-parents/" + parent + "/dr-test-kids/" + id }

	if code := send(t, p, http.MethodPut, kidPath(kid), "{}"); code != 403 {
		t.Fatalf("PUT under an unknown parent: %d, want 403", code)
	}

	if code := send(t, p, http.MethodGet, tAIM+"/dr-test-parents/"+parent, ""); code != 200 {
		t.Fatalf("GET: %d", code)
	}

	if code := send(t, p, http.MethodPost, tAIM+"/dr-test-parents", `{"name":"dr-e2e-abcd1234-p"}`); code != 201 {
		t.Fatalf("create: %d", code)
	}

	if code := send(t, p, http.MethodPut, kidPath(kid), "{}"); code != 200 {
		t.Errorf("PUT of a child the create answer named: %d, want 200", code)
	}

	if code := send(t, p, http.MethodPut, kidPath(other), "{}"); code != 403 {
		t.Errorf("PUT of a child only a GET named: %d, want 403", code)
	}
}
