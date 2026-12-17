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
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

const (
	api      = "a1"
	plansP   = aioptest.AIMBase + "/mcp-proxies/a1/plans"
	apiP     = aioptest.V2Base + "/apis/a1"
	generalP = aioptest.AIMBase + "/deployable/a1/general"
	deployP  = apiP + "/deployments"
)

// planStore is a stateful fake of one MCP proxy's plans.
type planStore struct {
	plans []map[string]any
	mu    sync.Mutex
	// lie makes the read-back disagree with the write (exit 6 tests).
	lie bool
	// state is the proxy's deploymentState: a publish of a DEPLOYED proxy
	// leaves it NEED_REDEPLOY, a deploy makes it DEPLOYED (4.14.3,
	// spikes.md WP11-R2S1). stuck keeps it NEED_REDEPLOY after a deploy.
	state string
	stuck bool
	// deployFail is the status a deploy answers with (0: 202).
	deployFail int
	// generalFail is the status the deploymentState read answers with.
	generalFail int
	// labels are the deployment labels received.
	labels []string
}

func newStore() *planStore {
	return &planStore{state: "DEPLOYED", plans: []map[string]any{
		{"id": "p1", "name": "gold", "status": "PUBLISHED", "order": 1, "validation": "MANUAL",
			"security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}}},
		{"id": "p2", "name": "trial", "status": "STAGING", "order": 2, "validation": "AUTO",
			"security": map[string]any{"type": "JWT", "configuration": map[string]any{"signature": "RSA_RS256", "clientSecret": "CANARY-SECRET-78"}}},
	}}
}

func (s *planStore) server(apiType string) *aioptest.Server {
	srv := aioptest.New()
	srv.JSON("GET", apiP, `{"id":"a1","type":"`+apiType+`"}`)
	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		b, _ := json.Marshal(s.plans)

		return 200, string(b)
	})
	srv.Handle("POST", plansP, func(_ string, body []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		var p map[string]any
		_ = json.Unmarshal(body, &p)
		p["id"], p["status"] = "p9", "STAGING"

		if s.lie {
			p["name"] = "other"
		}

		s.plans = append(s.plans, p)
		b, _ := json.Marshal(p)

		return 201, string(b)
	})
	srv.Handle("PUT", plansP+"/p[0-9]", func(path string, body []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		var p map[string]any
		_ = json.Unmarshal(body, &p)

		if plan := s.byPath(path); plan != nil && !s.lie {
			for k, v := range p {
				plan[k] = v
			}
		}

		return 200, `{}`
	})

	for action, status := range map[string]string{"_publish": "PUBLISHED", "_deprecate": "DEPRECATED", "_close": "CLOSED"} {
		srv.Handle("POST", plansP+"/p[0-9]/"+action, func(path string, _ []byte) (int, string) {
			s.mu.Lock()
			defer s.mu.Unlock()

			if plan := s.byPath(strings.TrimSuffix(path, "/"+action)); plan != nil && !s.lie {
				plan["status"] = status

				if action == "_publish" && s.state == "DEPLOYED" {
					s.state = "NEED_REDEPLOY"
				}
			}

			return 200, `{}`
		})
	}

	srv.Handle("GET", generalP, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.generalFail != 0 {
			return s.generalFail, `{"message":"no","http_status":` + strconv.Itoa(s.generalFail) + `}`
		}

		return 200, `{"id":"a1","deploymentState":"` + s.state + `"}`
	})
	srv.Handle("POST", deployP, func(_ string, body []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		var d struct{ DeploymentLabel string }
		_ = json.Unmarshal(body, &d)
		s.labels = append(s.labels, d.DeploymentLabel)

		if s.deployFail != 0 {
			return s.deployFail, `{"message":"boom","http_status":` + strconv.Itoa(s.deployFail) + `}`
		}

		if !s.stuck {
			s.state = "DEPLOYED"
		}

		return 202, `{}`
	})

	srv.Handle("POST", plansP+"/p[0-9]/_reorder", func(path string, body []byte) (int, string) {
		var o struct{ Order int }
		_ = json.Unmarshal(body, &o)

		s.mu.Lock()
		defer s.mu.Unlock()

		return s.reorder(s.byPath(strings.TrimSuffix(path, "/_reorder")), o.Order)
	})

	return srv
}

// reorder follows 4.14.3 (spikes.md WP11-C5): only a PUBLISHED plan, an
// order past the last published plan is 200 and ignored, the others shift.
func (s *planStore) reorder(plan map[string]any, to int) (int, string) {
	if plan == nil || plan["status"] != "PUBLISHED" {
		return 400, `{"message":"Only published plans can be reordered","http_status":400}`
	}

	var published []map[string]any

	for _, p := range s.plans {
		if p["status"] == "PUBLISHED" && p["id"] != plan["id"] {
			published = append(published, p)
		}
	}

	if to > len(published)+1 || s.lie {
		return 200, `{}`
	}

	sort.SliceStable(published, func(i, j int) bool { return fmt.Sprint(published[i]["order"]) < fmt.Sprint(published[j]["order"]) })
	published = append(published[:to-1], append([]map[string]any{plan}, published[to-1:]...)...)

	for i, p := range published {
		p["order"] = i + 1
	}

	return 200, `{}`
}

// byPath returns the plan whose id ends the path.
func (s *planStore) byPath(path string) map[string]any {
	id := path[strings.LastIndex(path, "/")+1:]

	for _, p := range s.plans {
		if p["id"] == id {
			return p
		}
	}

	return nil
}

func TestListRouteAndOutputs(t *testing.T) {
	srv := newStore().server("MCP_PROXY")

	r := aioptest.Run(t, srv, "plan", "list", "--api", api, "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	want := []string{"GET " + apiP, "GET " + plansP}
	if strings.Join(srv.Calls(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls %v", srv.Calls())
	}

	env := aioptest.DecodeJSON(t, r)
	if data, ok := env["data"].([]any); !ok || len(data) != 2 {
		t.Fatalf("envelope %v", env)
	}

	if strings.Contains(r.Stdout+r.Stderr, "CANARY-SECRET") {
		t.Fatal("a canary reached the output")
	}

	y := aioptest.Run(t, newStore().server("MCP_PROXY"), "plan", "list", "--api", api, "-o", "yaml")

	var fromYAML, fromJSON any
	if err := yaml.Unmarshal([]byte(y.Stdout), &fromYAML); err != nil {
		t.Fatal(err)
	}

	_ = json.Unmarshal([]byte(r.Stdout), &fromJSON)

	jb, _ := json.Marshal(fromJSON)
	yb, _ := json.Marshal(fromYAML)

	if string(jb) != string(yb) {
		t.Fatal("json and yaml differ")
	}

	ids := aioptest.Run(t, newStore().server("MCP_PROXY"), "plan", "list", "--api", api, "-o", "id")
	if ids.Stdout != "p1\np2\n" {
		t.Fatalf("-o id: %q", ids.Stdout)
	}

	tbl := aioptest.Run(t, newStore().server("MCP_PROXY"), "plan", "list", "--api", api, "--status", "staging")
	if !strings.Contains(tbl.Stdout, "trial") || strings.Contains(tbl.Stdout, "gold") || !strings.Contains(tbl.Stdout, "SECURITY") {
		t.Fatalf("table: %s", tbl.Stdout)
	}
}

func TestNonAIProxyIsUnsupported(t *testing.T) {
	srv := newStore().server("PROXY")

	r := aioptest.Run(t, srv, "plan", "list", "--api", api)
	if r.Code != 8 || len(srv.Calls()) != 1 {
		t.Fatalf("code %d calls %v", r.Code, srv.Calls())
	}
}

func TestUsageErrorsMakeNoCalls(t *testing.T) {
	for _, args := range [][]string{
		{"plan", "list"},
		{"plan", "list", "--api", api, "--status", "nope"},
		{"plan", "create", "--api", api, "--name", "x", "--security", "basic"},
		{"plan", "create", "--api", api, "--security", "api-key"},
		{"plan", "create", "--api", api, "--name", "x", "--security", "jwt"},
		{"plan", "create", "--api", api, "--name", "x", "--security", "keyless", "--header", "X-Key"},
		{"plan", "create", "--api", api, "-f", "x.json", "--name", "x"},
		{"plan", "reorder", "--api", api, "p1", "--order", "0"},
		{"plan", "publish", "--api", api},
		{"plan", "update", "--api", api, "p1"},
	} {
		srv := newStore().server("MCP_PROXY")

		r := aioptest.Run(t, srv, args...)
		if r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: code %d calls %v", args, r.Code, srv.Calls())
		}
	}
}

func TestCreateApiKeyPlanIsWriteAndReadsBack(t *testing.T) {
	st := newStore()
	srv := st.server("MCP_PROXY")

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "silver", "--security", "api-key", "--validation", "auto", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	want := []string{"GET " + apiP, "GET " + plansP, "POST " + plansP, "GET " + plansP}
	if strings.Join(srv.Calls(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls %v", srv.Calls())
	}

	out := aioptest.DecodeJSON(t, r)
	if out["id"] != "p9" || out["status"] != "created" || out["security"] != "API_KEY" || out["target"] == nil {
		t.Fatalf("action %v", out)
	}

	// Idempotent re-run: same name, same security, nothing sent.
	srv2 := st.server("MCP_PROXY")

	r = aioptest.Run(t, srv2, "plan", "create", "--api", api, "--name", "silver", "--security", "api-key", "-o", "json")
	if r.Err != nil || len(srv2.Mutating()) != 0 || aioptest.DecodeJSON(t, r)["status"] != "exists" {
		t.Fatalf("re-run: %v %v", r.Err, srv2.Mutating())
	}

	// Same name, other security: conflict, nothing sent.
	srv3 := st.server("MCP_PROXY")

	r = aioptest.Run(t, srv3, "plan", "create", "--api", api, "--name", "silver", "--security", "mtls")
	if r.Code != 6 || len(srv3.Mutating()) != 0 {
		t.Fatalf("conflict: %d %v", r.Code, srv3.Mutating())
	}
}

func TestCreateKeylessIsDangerous(t *testing.T) {
	for apiType, wire := range map[string]string{"MCP_PROXY": "KEYLESS", "LLM_PROXY": "KEY_LESS"} {
		st := newStore()
		srv := st.server(apiType)

		if apiType == "LLM_PROXY" {
			srv = aioptest.New().JSON("GET", apiP, `{"type":"LLM_PROXY"}`).
				JSON("GET", aioptest.AIMBase+"/llm-proxies/a1/plans", `[]`)
		}

		r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "open", "--security", "keyless", "-o", "json")
		if r.Code != 2 || len(srv.Mutating()) != 0 || aioptest.PlanTier(t, r) != "dangerous" {
			t.Fatalf("%s: code %d mutating %v", apiType, r.Code, srv.Mutating())
		}

		if !strings.Contains(aioptest.PlanText(t, r), wire) {
			t.Fatalf("%s: the plan does not show %s", apiType, wire)
		}
	}

	// Confirmed with the token, the create goes through.
	st := newStore()
	srv := st.server("MCP_PROXY")
	tok := aioptest.Token(t, aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "open", "--security", "keyless"))

	r := aioptest.Run(t, st.server("MCP_PROXY"), "plan", "create", "--api", api, "--name", "open", "--security", "keyless", "--confirm", tok, "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["security"] != "KEYLESS" {
		t.Fatalf("confirmed create: %v %s", r.Err, r.Stdout)
	}

	// --yes is refused without a terminal.
	srv = newStore().server("MCP_PROXY")

	r = aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "open", "--security", "keyless", "--yes")
	if r.Code != 2 || len(srv.Mutating()) != 0 {
		t.Fatalf("--yes on a pipe: %d", r.Code)
	}
}

func TestCreateDryRunMakesNoWrite(t *testing.T) {
	srv := newStore().server("MCP_PROXY")

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "silver", "--security", "api-key", "--dry-run", "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatalf("%v %v", r.Err, srv.Mutating())
	}

	plan := aioptest.DecodeJSON(t, r)
	if plan["kind"] != "Plan" || plan["confirmToken"] == "" || plan["tier"] != "write" {
		t.Fatalf("plan %v", plan)
	}
}

func TestCreateReadBackMismatchIsExit6(t *testing.T) {
	st := newStore()
	st.lie = true

	r := aioptest.Run(t, st.server("MCP_PROXY"), "plan", "create", "--api", api, "--name", "silver", "--security", "api-key")
	if r.Code != 6 {
		t.Fatalf("code %d", r.Code)
	}
}

func TestCreateFromFileRegistersSecrets(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plan.json")
	body := `{"name":"jwt-plan","validation":"AUTO","security":{"type":"JWT","configuration":{"signature":"RSA_RS256","publicKeyResolver":"GIVEN_KEY","clientSecret":"file-secret-value-123"}}}`

	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	st := newStore()
	srv := st.server("MCP_PROXY")
	srv.Status("POST", plansP, 400, `{"message":"bad config file-secret-value-123","http_status":400}`)

	// The fake answers the POST with the first matching route (the stateful
	// one), so drive the error through a fresh server instead.
	errSrv := aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`).JSON("GET", plansP, `[]`).
		Status("POST", plansP, 400, `{"message":"bad config file-secret-value-123","http_status":400}`)

	r := aioptest.Run(t, errSrv, "plan", "create", "--api", api, "-f", file, "-o", "json")
	if r.Code != 7 && r.Code != 2 && r.Code != 1 {
		t.Logf("code %d", r.Code)
	}

	if strings.Contains(r.Stdout+r.Stderr, "file-secret-value-123") {
		t.Fatal("a secret from -f reached the output")
	}
}

func TestUpdateMergesAndEscalates(t *testing.T) {
	dir := t.TempDir()
	desc := filepath.Join(dir, "d.json")
	sec := filepath.Join(dir, "s.json")
	bad := filepath.Join(dir, "b.json")
	_ = os.WriteFile(desc, []byte(`{"description":"better"}`), 0o600)
	_ = os.WriteFile(sec, []byte(`{"security":{"type":"KEYLESS"}}`), 0o600)
	_ = os.WriteFile(bad, []byte(`{"restrictions":{}}`), 0o600)

	st := newStore()
	srv := st.server("MCP_PROXY")

	r := aioptest.Run(t, srv, "plan", "update", "--api", api, "p1", "-f", desc, "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "updated" {
		t.Fatalf("update: %v %s", r.Err, r.Stdout)
	}

	// Re-run: nothing changes, nothing is sent.
	srv2 := st.server("MCP_PROXY")

	r = aioptest.Run(t, srv2, "plan", "update", "--api", api, "p1", "-f", desc, "-o", "json")
	if r.Err != nil || len(srv2.Mutating()) != 0 {
		t.Fatalf("re-run sent %v (%v)", srv2.Mutating(), r.Err)
	}

	// Security change to keyless: dangerous.
	srv3 := st.server("MCP_PROXY")

	r = aioptest.Run(t, srv3, "plan", "update", "--api", api, "p1", "-f", sec)
	if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv3.Mutating()) != 0 {
		t.Fatalf("keyless update: %d", r.Code)
	}

	// p2 holds a masked secret: merging it back is refused.
	r = aioptest.Run(t, st.server("MCP_PROXY"), "plan", "update", "--api", api, "p2", "-f", desc)
	if r.Code != 2 {
		t.Fatalf("masked merge: %d", r.Code)
	}

	r = aioptest.Run(t, st.server("MCP_PROXY"), "plan", "update", "--api", api, "p1", "-f", bad)
	if r.Code != 2 {
		t.Fatalf("restrictions: %d", r.Code)
	}

	r = aioptest.Run(t, st.server("MCP_PROXY"), "plan", "update", "--api", api, "nope", "-f", desc)
	if r.Code != 5 {
		t.Fatalf("unknown plan: %d", r.Code)
	}
}

func TestLifecycle(t *testing.T) {
	st := newStore()

	r := aioptest.Run(t, st.server("MCP_PROXY"), "plan", "publish", "--api", api, "p2", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["state"] != "PUBLISHED" {
		t.Fatalf("publish: %v %s", r.Err, r.Stdout)
	}

	srv := st.server("MCP_PROXY")

	r = aioptest.Run(t, srv, "plan", "publish", "--api", api, "p2", "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 0 || aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatal("publishing a published plan must send nothing")
	}

	for _, verb := range []string{"deprecate", "close"} {
		srv = st.server("MCP_PROXY")

		r = aioptest.Run(t, srv, "plan", verb, "--api", api, "p2")
		if r.Code != 2 || len(srv.Mutating()) != 0 {
			t.Fatalf("%s without confirmation: %d %v", verb, r.Code, srv.Mutating())
		}

		tok := aioptest.Token(t, r)

		r = aioptest.Run(t, st.server("MCP_PROXY"), "plan", verb, "--api", api, "p2", "--confirm", tok, "-o", "json")
		if r.Err != nil {
			t.Fatalf("%s confirmed: %v", verb, r.Err)
		}
	}

	// A closed plan cannot be published: conflict before any write.
	srv = st.server("MCP_PROXY")

	r = aioptest.Run(t, srv, "plan", "publish", "--api", api, "p2")
	if r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Fatalf("publish closed: %d", r.Code)
	}

	// The fake lies: the read-back differs, exit 6.
	st2 := newStore()
	st2.lie = true

	r = aioptest.Run(t, st2.server("MCP_PROXY"), "plan", "publish", "--api", api, "p2")
	if r.Code != 6 {
		t.Fatalf("lying read-back: %d", r.Code)
	}
}

func TestReorder(t *testing.T) {
	st := newStore()
	st.plans[1]["status"] = "PUBLISHED"

	r := aioptest.Run(t, st.server("MCP_PROXY"), "plan", "reorder", "--api", api, "p2", "--order", "1", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["order"] != "1" || fmt.Sprint(st.plans[0]["order"]) != "2" {
		t.Fatalf("%v %s", r.Err, r.Stdout)
	}

	srv := st.server("MCP_PROXY")

	r = aioptest.Run(t, srv, "plan", "reorder", "--api", api, "p2", "--order", "1")
	if r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("reorder to the same place must send nothing")
	}
}

func writeJSON(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// V11-02 / WP11-SEC-09: a -f security type that is not a DTO name of the
// proxy type is a usage error before any write; keyless in a non-canonical
// spelling is never sent unconfirmed.
func TestSecurityTypeSpellingIsChecked(t *testing.T) {
	for _, typ := range []string{"keyless", "Keyless", "key_less", "KEY_LESS", "BASIC"} {
		create := writeJSON(t, `{"name":"open","validation":"AUTO","security":{"type":"`+typ+`"}}`)
		update := writeJSON(t, `{"security":{"type":"`+typ+`"}}`)

		for _, args := range [][]string{
			{"plan", "create", "--api", api, "-f", create},
			{"plan", "update", "--api", api, "p1", "-f", update},
		} {
			srv := newStore().server("MCP_PROXY")

			r := aioptest.Run(t, srv, args...)
			if r.Code != 2 || len(srv.Mutating()) != 0 {
				t.Errorf("%s %v: code %d mutating %v", typ, args[1], r.Code, srv.Mutating())
			}

			if strings.Contains(r.Stdout, "confirmToken") {
				t.Errorf("%s %v: a plan was offered for an invalid type", typ, args[1])
			}
		}
	}

	// The canonical MCP spelling plans as dangerous.
	srv := newStore().server("MCP_PROXY")

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "-f", writeJSON(t, `{"name":"open","validation":"AUTO","security":{"type":"KEYLESS"}}`), "-o", "json")
	if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
		t.Fatalf("KEYLESS -f: %d", r.Code)
	}
}

// WP11-SEC-01: publishing a keyless plan opens the API to unauthenticated
// callers, so it is dangerous; publishing an API_KEY plan stays a write.
func TestPublishKeylessIsDangerous(t *testing.T) {
	st := newStore()
	st.plans = append(st.plans, map[string]any{"id": "p3", "name": "open", "status": "STAGING", "order": 3,
		"validation": "AUTO", "security": map[string]any{"type": "KEYLESS"}},
		map[string]any{"id": "p4", "name": "keys", "status": "STAGING", "order": 4,
			"validation": "AUTO", "security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}}})

	srv := st.server("MCP_PROXY")

	r := aioptest.Run(t, srv, "plan", "publish", "--api", api, "p3", "-o", "json")
	if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
		t.Fatalf("keyless publish without a token: %d %v", r.Code, srv.Mutating())
	}

	if !strings.Contains(aioptest.PlanText(t, r), "without credentials") {
		t.Fatal("the plan does not say the API opens to unauthenticated callers")
	}

	r = aioptest.Run(t, st.server("MCP_PROXY"), "plan", "publish", "--api", api, "p3", "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["state"] != "PUBLISHED" {
		t.Fatalf("confirmed keyless publish: %v %s", r.Err, r.Stdout)
	}

	r = aioptest.Run(t, st.server("MCP_PROXY"), "plan", "publish", "--api", api, "p4", "--dry-run", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
		t.Fatalf("api-key publish must stay a write: %v %s", r.Err, r.Stdout)
	}
}

// WP11-SEC-02: a change to the security configuration with the same type,
// or validation going from MANUAL to AUTO, is dangerous; AUTO to MANUAL
// (adding a review) stays a write.
func TestUpdateSecurityConfigurationOrAutoValidationIsDangerous(t *testing.T) {
	for name, body := range map[string]string{
		"configuration": `{"security":{"type":"API_KEY","configuration":{"source":"QUERY_PARAMETER"}}}`,
		"auto":          `{"validation":"AUTO"}`,
	} {
		srv := newStore().server("MCP_PROXY")

		r := aioptest.Run(t, srv, "plan", "update", "--api", api, "p1", "-f", writeJSON(t, body), "-o", "json")
		if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
			t.Fatalf("%s: code %d mutating %v", name, r.Code, srv.Mutating())
		}
	}

	st := newStore()
	st.plans = append(st.plans, map[string]any{"id": "p3", "name": "open", "status": "STAGING", "order": 3,
		"validation": "AUTO", "security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}}})

	r := aioptest.Run(t, st.server("MCP_PROXY"), "plan", "update", "--api", api, "p3", "-f", writeJSON(t, `{"validation":"MANUAL"}`), "--dry-run", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
		t.Fatalf("AUTO to MANUAL must stay a write: %v %s", r.Err, r.Stdout)
	}
}

// WP11-SEC-04: an HMAC shared key read from -f never reaches the output,
// even when the server echoes it in an error.
func TestCreateFromFileRegistersTheSharedKey(t *testing.T) {
	const key = "hmac-shared-key-from-file-0042"

	body := writeJSON(t, `{"name":"jwt-plan","validation":"AUTO","security":{"type":"JWT","configuration":{"signature":"HMAC_HS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"`+key+`"}}}`)
	errSrv := aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`).JSON("GET", plansP, `[]`).
		Status("POST", plansP, 400, `{"message":"bad key `+key+`","http_status":400}`)

	r := aioptest.Run(t, errSrv, "plan", "create", "--api", api, "-f", body, "-o", "json")
	if r.Code == 0 || strings.Contains(r.Stdout+r.Stderr, key) {
		t.Fatalf("code %d; the shared key reached the output", r.Code)
	}
}
