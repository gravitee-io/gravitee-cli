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
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// Every registered route answers a well-formed request without a server
// error (wp11 completion, coverage floor): each template is called with its
// placeholders filled, in the order a command uses it (create, read,
// update, delete, read again), so the stateful collections see a full life
// cycle. A handler that panics or answers 5xx fails the test.
func TestEveryRouteAnswersWithoutAServerError(t *testing.T) {
	s := New(t)

	order := map[string]int{http.MethodPost: 0, http.MethodGet: 1, http.MethodPut: 2, http.MethodPatch: 3, http.MethodDelete: 4}

	s.mu.Lock()
	routes := append([]route(nil), s.routes...)
	s.mu.Unlock()

	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].template != routes[j].template {
			return routes[i].template < routes[j].template
		}

		return order[routes[i].method] < order[routes[j].method]
	})

	bodies := []string{
		`{"id":"id-1","name":"fake-name","title":"fake-title","hrid":"fake-hrid","enabled":true,"entityId":"id-1","definition":{"name":"fake-name"}}`,
		`[]`,
		``,
	}

	called := 0

	for _, rt := range routes {
		path := fill(rt.template)

		for _, body := range bodies {
			status := call(t, s, rt.method, path, body)
			if status >= 500 {
				t.Errorf("%s %s (body %q): %d", rt.method, rt.template, body, status)
			}

			called++
		}

		// Read again after the write, for the stateful collections.
		if rt.method != http.MethodGet {
			if st := call(t, s, http.MethodGet, path, ""); st >= 500 {
				t.Errorf("GET %s after %s: %d", rt.template, rt.method, st)
			}
		}
	}

	if called < 3*300 {
		t.Fatalf("only %d calls: the route walk is broken", called)
	}

	if st := call(t, s, http.MethodGet, "/no/such/route", ""); st != http.StatusNotFound {
		t.Fatalf("an unknown route: %d, want 404", st)
	}
}

// fill replaces every {placeholder} with a value: DEFAULT for org and env,
// id-1 for the rest.
func fill(template string) string {
	segs := split(template)

	for i, seg := range segs {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			switch seg {
			case "{org}", "{env}":
				segs[i] = "DEFAULT"
			default:
				segs[i] = "id-1"
			}
		}
	}

	return "/" + strings.Join(segs, "/")
}

func call(t *testing.T, s *Server, method, path, body string) int {
	t.Helper()

	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, s.URL+path+"?page=1&perPage=10", rd)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	return resp.StatusCode
}
