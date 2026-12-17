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

package leaftest

import (
	"os"
	"path/filepath"
	"testing"
)

// TestServerAnswersInOrder: queued bodies and statuses are served in turn
// (the last one repeats), unmatched calls are 404, bodies are recorded.
func TestServerAnswersInOrder(t *testing.T) {
	s := New(
		Route{Method: "GET", Pattern: "/x$", Bodies: []string{`{"n":1}`, `{"n":2}`}, Statuses: []int{404, 0}},
		E("DELETE", "/x$", 409, `{"message":"no"}`),
		R("POST", "/x$", `{"id":"x"}`),
	)

	if _, err := s.Get("/x"); err == nil {
		t.Fatal("first GET should be 404")
	}

	for range 2 {
		if b, err := s.Get("/x"); err != nil || string(b) != `{"n":2}` {
			t.Fatalf("queued GET: %s %v", b, err)
		}
	}

	if err := s.Delete("/x"); err == nil {
		t.Fatal("DELETE should be 409")
	}

	if _, err := s.Post("/x", map[string]any{"a": "b"}); err != nil {
		t.Fatal(err)
	}

	if s.LastBody(t)["a"] != "b" {
		t.Fatal("body not recorded")
	}

	if _, err := s.Get("/unmatched"); err == nil {
		t.Fatal("an unmatched call should be 404")
	}

	if got := s.Strings(); len(got) != 6 || got[0] != "GET /x" {
		t.Fatalf("calls = %v", got)
	}

	if got := s.Mutating(); len(got) != 2 {
		t.Fatalf("mutating = %v", got)
	}
}

// TestRunTokenAndJSON drive a real leaf through the ai tree.
func TestRunTokenAndJSON(t *testing.T) {
	dash := `{"id":"d1","title":"t","module":"aim","version":1}`
	s := New(R("GET", "dashboards/d1$", dash))

	r := Run(t, s, "", false, "observe", "dashboard", "get", "d1", "-o", "json")
	if r.Code() != 0 || JSON(t, r)["id"] != "d1" {
		t.Fatalf("get: %v %s", r.Err, r.Stdout)
	}

	if r = Run(t, s, "", false, "observe", "dashboard", "get", "absent"); r.Code() != 5 || r.Stderr == "" {
		t.Fatalf("absent: exit %d, stderr %q", r.Code(), r.Stderr)
	}

	tok, plan := Token(t, s, "", "observe", "dashboard", "delete", "d1")
	if tok == "" || plan["tier"] != "dangerous" {
		t.Fatalf("token %q, plan %v", tok, plan)
	}

	p := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(p, []byte(`{"title":"t"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if r = Run(t, s, "", false, "observe", "dashboard", "update", "d1", "-f", p, "-o", "json"); JSON(t, r)["status"] != "unchanged" {
		t.Fatalf("no-op update: %v %s", r.Err, r.Stdout)
	}
}
