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

// v2PlanP is the management v2 plan route the APIM service uses.
const v2PlanP = "/management/v2/environments/DEFAULT/apis/a1/plans/p9"

// jwtDropServer is an MCP proxy whose AIM plan route drops userClaim and
// useSystemProxy (live 4.14) and never shows them on its read, while the
// management v2 plan stores what it is sent (v2Keeps false: v2 drops them
// too).
func jwtDropServer(v2Keeps bool, v2Status ...int) (*aioptest.Server, func() map[string]any) {
	var (
		mu   sync.Mutex
		aim  []map[string]any
		full map[string]any
	)

	strip := func(p map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range p {
			if k != "characteristics" { // dropped by both routes in this fake
				out[k] = v
			}
		}

		sec, _ := out["security"].(map[string]any)
		cfg, _ := sec["configuration"].(map[string]any)
		c := map[string]any{}

		for k, v := range cfg {
			if k != "userClaim" && k != "useSystemProxy" {
				c[k] = v
			}
		}

		out["security"] = map[string]any{"type": sec["type"], "configuration": c}

		return out
	}

	srv := aioptest.New().JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`)
	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		b, _ := json.Marshal(aim)

		return 200, string(b)
	})
	srv.Handle("POST", plansP, func(_ string, body []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		var p map[string]any
		_ = json.Unmarshal(body, &p)
		p["id"], p["status"] = "p9", "STAGING"
		full = strip(p)
		aim = append(aim, strip(p))
		b, _ := json.Marshal(p)

		return 201, string(b)
	})
	srv.Handle("PUT", plansP+"/p9", func(_ string, body []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		var p map[string]any
		_ = json.Unmarshal(body, &p)
		p["id"], p["status"] = "p9", "STAGING"
		aim = []map[string]any{strip(p)}
		full = strip(p)

		return 200, `{}`
	})
	srv.Handle("GET", v2PlanP, func(string, []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		b, _ := json.Marshal(full)

		return 200, string(b)
	})
	srv.Handle("PUT", v2PlanP, func(_ string, body []byte) (int, string) {
		mu.Lock()
		defer mu.Unlock()

		if len(v2Status) > 0 {
			return v2Status[0], `{"message":"refused"}`
		}

		var p map[string]any
		_ = json.Unmarshal(body, &p)

		if v2Keeps {
			full = p
		} else {
			full = strip(p)
		}

		return 200, string(body)
	})

	return srv, func() map[string]any {
		mu.Lock()
		defer mu.Unlock()

		return full
	}
}

func jwtConfig(t *testing.T) string {
	t.Helper()

	file := filepath.Join(t.TempDir(), "jwt.json")
	_ = os.WriteFile(file, []byte(`{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL","resolverParameter":"https://am.example.com/jwks",`+
		`"userClaim":"sub","useSystemProxy":false}`), 0o600)

	return file
}

// The AIM route drops userClaim and useSystemProxy: gctl sets them through
// management v2 and reports created (exit 0) with repairedVia.
func TestCreateRepairsDroppedJWTKeysThroughV2(t *testing.T) {
	srv, stored := jwtDropServer(true)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", jwtConfig(t),
		"--selection-rule", "{#request.headers['x-t'] != null}", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("code %d\n%s", r.Code, r.Stderr)
	}

	out := aioptest.DecodeJSON(t, r)
	if out["status"] != "created" || out["repairedVia"] != "management-v2" || !strings.Contains(r.Stdout, "security.configuration.userClaim") {
		t.Fatalf("out %v", out)
	}

	sec, _ := stored()["security"].(map[string]any)
	if cfg, _ := sec["configuration"].(map[string]any); cfg["userClaim"] != "sub" || cfg["useSystemProxy"] != false {
		t.Fatalf("v2 plan %v", stored())
	}

	if stored()["selectionRule"] != "{#request.headers['x-t'] != null}" {
		t.Fatalf("selection rule %v", stored()["selectionRule"])
	}
}

// When management v2 drops them too, the create is exit 6 and the hint
// points at management v2, not at 'ai plan update' (which drops the same
// keys).
func TestCreateStillExit6WhenV2DropsThemToo(t *testing.T) {
	srv, _ := jwtDropServer(false)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", jwtConfig(t), "-o", "json")
	if r.Code != 6 {
		t.Fatalf("code %d\n%s", r.Code, r.Stderr)
	}

	for _, want := range []string{"created_stored_differently", "management v2 did not store them either",
		"gctl apim plan update p9 --api a1 -f plan.json"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}

	if strings.Contains(r.Stderr, "fix it with 'gctl ai plan update'") {
		t.Fatalf("the hint points at the route that drops the keys:\n%s", r.Stderr)
	}
}

// The update path repairs the same way; --selection-rule alone is an update.
func TestUpdateRepairsDroppedJWTKeysAndTakesASelectionRule(t *testing.T) {
	srv, stored := jwtDropServer(true)

	if r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", jwtConfig(t), "-o", "json"); r.Code != 0 {
		t.Fatalf("create %d\n%s", r.Code, r.Stderr)
	}

	changes := filepath.Join(t.TempDir(), "c.json")
	_ = os.WriteFile(changes, []byte(`{"security":{"type":"JWT","configuration":{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL",`+
		`"resolverParameter":"https://am.example.com/jwks","userClaim":"email","useSystemProxy":false}}}`), 0o600)

	r := aioptest.Run(t, srv, "plan", "update", "--api", api, "p9", "-f", changes, "-o", "json")
	if !strings.Contains(aioptest.PlanText(t, r), "through management v2") {
		t.Fatalf("plan notes:\n%s", r.Stderr)
	}

	r = aioptest.Run(t, srv, "plan", "update", "--api", api, "p9", "-f", changes, "-o", "json", "--confirm", aioptest.Token(t, r))
	if r.Code != 0 || !strings.Contains(r.Stdout, `"repairedVia": "management-v2"`) {
		t.Fatalf("update %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}

	sec, _ := stored()["security"].(map[string]any)
	if cfg, _ := sec["configuration"].(map[string]any); cfg["userClaim"] != "email" {
		t.Fatalf("v2 plan %v", stored())
	}

	r = aioptest.Run(t, srv, "plan", "update", "--api", api, "p9", "--selection-rule", "{#x}", "-o", "json")
	if r.Code != 0 || stored()["selectionRule"] != "{#x}" {
		t.Fatalf("selection rule %d %v\n%s", r.Code, stored()["selectionRule"], r.Stderr)
	}

	if r = aioptest.Run(t, srv, "plan", "update", "--api", api, "p9", "-o", "json"); r.Code != 2 {
		t.Fatalf("no change given: exit %d", r.Code)
	}

	both := filepath.Join(t.TempDir(), "b.json")
	_ = os.WriteFile(both, []byte(`{"selectionRule":"{#y}"}`), 0o600)

	if r = aioptest.Run(t, srv, "plan", "update", "--api", api, "p9", "-f", both, "--selection-rule", "{#x}", "-o", "json"); r.Code != 2 {
		t.Fatalf("both: exit %d", r.Code)
	}
}

// A dropped key gctl does not set through v2 stays exit 6, and a v2 PUT
// that fails says so.
func TestRepairLeavesOtherKeysAndReportsAV2Failure(t *testing.T) {
	srv, _ := jwtDropServer(true, 403)

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "jwt", "--security", "jwt", "--config-file", jwtConfig(t), "-o", "json")
	if r.Code != 6 || !strings.Contains(r.Stderr, "setting them through management v2 failed") {
		t.Fatalf("code %d\n%s", r.Code, r.Stderr)
	}

	srv, _ = jwtDropServer(true)
	file := filepath.Join(t.TempDir(), "plan.json")
	_ = os.WriteFile(file, []byte(`{"name":"jwt","security":{"type":"JWT","configuration":{"signature":"RSA_RS256","userClaim":"sub"}},`+
		`"characteristics":["x"]}`), 0o600)

	if r = aioptest.Run(t, srv, "plan", "create", "--api", api, "-f", file, "-o", "json"); r.Code != 6 || !strings.Contains(r.Stderr, "characteristics") {
		t.Fatalf("characteristics: %d\n%s", r.Code, r.Stderr)
	}

	if r = aioptest.Run(t, srv, "plan", "create", "--api", api, "-f", file, "--selection-rule", "{#x}", "-o", "json"); r.Code != 2 {
		t.Fatalf("-f with --selection-rule: exit %d", r.Code)
	}
}
