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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// The server drops JWT configuration keys
// its plugin does not know; the read-back error names them and says the
// plan exists, instead of "different values".
func TestCreateReadBackNamesTheDroppedFields(t *testing.T) {
	var (
		mu    sync.Mutex
		plans []map[string]any
	)

	srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`)
	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		b, _ := json.Marshal(plans)

		return 200, string(b)
	})
	srv.Handle("POST", plansP, func(_ string, body []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		var p map[string]any
		_ = json.Unmarshal(body, &p)
		p["id"], p["status"] = "p9", "STAGING"

		sec, _ := p["security"].(map[string]any)
		cfg, _ := sec["configuration"].(map[string]any)
		delete(cfg, "followRedirects")
		delete(cfg, "connectTimeout")
		cfg["extractClaims"] = false

		plans = append(plans, p)
		b, _ := json.Marshal(p)

		return 201, string(b)
	})

	file := filepath.Join(t.TempDir(), "jwt.json")
	_ = os.WriteFile(file, []byte(`{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL","resolverParameter":"https://am.example.com/jwks",`+
		`"extractClaims":true,"followRedirects":false,"connectTimeout":2000}`), 0o600)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", file, "-o", "json")
	if r.Code != 6 {
		t.Fatalf("code %d\n%s", r.Code, r.Stderr)
	}

	for _, want := range []string{
		"plan p9 was written but does not read back as sent",
		"the server dropped security.configuration.connectTimeout, security.configuration.followRedirects",
		"it stores another value for security.configuration.extractClaims",
		"gctl apim plugin schema jwt",
		`"dropped"`,
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}
