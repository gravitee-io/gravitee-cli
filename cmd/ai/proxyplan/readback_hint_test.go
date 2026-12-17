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

package proxyplan_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// F8: the dropped keys are in the JWT plugin schema (connectTimeout,
// followRedirects); the hint must not call them unknown to the plugin.
func TestCreateReadBackHintDoesNotCallSchemaKeysUnknown(t *testing.T) {
	stored := `{"id":"p9","status":"STAGING","name":"jwt","security":{"type":"JWT","configuration":{"signature":"RSA_RS256"}}}`
	var (
		mu      sync.Mutex
		created bool
	)

	srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`)
	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		if created {
			return 200, "[" + stored + "]"
		}

		return 200, "[]"
	})
	srv.Handle("POST", plansP, func(string, []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		created = true

		return 201, stored
	})

	file := filepath.Join(t.TempDir(), "jwt.json")
	_ = os.WriteFile(file, []byte(`{"signature":"RSA_RS256","connectTimeout":2000}`), 0o600)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", file, "-o", "json")
	if r.Code != 6 {
		t.Fatalf("code %d\n%s", r.Code, r.Stderr)
	}

	if strings.Contains(r.Stderr, "does not know") || !strings.Contains(r.Stderr, "stores fewer keys than") ||
		!strings.Contains(r.Stderr, "gctl apim plugin schema jwt") {
		t.Fatalf("hint:\n%s", r.Stderr)
	}
}
