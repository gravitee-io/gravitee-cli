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
	"bufio"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// Every route the authz service uses has a gammafake route (WP2), so the
// agent-UX suite can drive every authz leaf without a stack.
func TestEveryAuthzRouteHasAFakeRoute(t *testing.T) {
	fake := gammafake.New(t)

	f, err := os.Open(filepath.Join("testdata", "routes-used", "authz.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	n := 0

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		method, tmpl, _ := strings.Cut(line, " ")
		tmpl, _, _ = strings.Cut(tmpl, "?")
		path := strings.NewReplacer("{org}", "DEFAULT", "{env}", "DEFAULT", "{id}", "x1").Replace(tmpl)

		req, _ := http.NewRequestWithContext(t.Context(), method, fake.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+gammafake.DefaultToken)

		resp, err := fake.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500 {
			t.Errorf("%s: fake answered %d", line, resp.StatusCode)
		}

		n++
	}

	if n < 60 {
		t.Fatalf("only %d routes checked", n)
	}
}
