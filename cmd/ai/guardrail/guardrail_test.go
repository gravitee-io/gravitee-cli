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

package guardrail_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/cmd/ai/guardrail"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

const grP = aioptest.GammaBase + "/guardrails"

type grStore struct {
	g        map[string]any
	deployed map[string]any
	// revs holds the content of the deployments made through the fake
	// (d2, d3, …); d1 is deployed.
	revs map[string]map[string]any
	apis []map[string]any
	gone bool
	// stuck makes every write answer 200 without changing anything
	// (read-back mismatch tests).
	stuck bool
	// noRestore makes a rollback move the version only.
	noRestore bool
	mu        sync.Mutex
}

func newStore(state string) *grStore {
	return &grStore{
		g: map[string]any{
			"id": "g1", "name": "guard", "phase": "REQUEST", "apiTypes": []any{"llm-proxy"}, "lifecycleState": state, "version": 2,
			"policies": []any{
				map[string]any{"name": "creds", "policy": "guardrail-llm-rule", "enabled": true, "configuration": map[string]any{"action": "BLOCK"}},
				map[string]any{"name": "pii", "policy": "pii-filter", "enabled": true, "configuration": map[string]any{}},
			},
			"resources": []any{map[string]any{"name": "model", "type": "ai-model", "configuration": map[string]any{"apiKey": "CANARY-SECRET-41"}}},
		},
		apis: []map[string]any{{"id": "api-1", "name": "assistant"}},
	}
}

func (s *grStore) server() *aioptest.Server {
	srv := aioptest.New()
	srv.Handle("GET", grP+`\?.*`, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		data := []any{}
		if !s.gone {
			data = append(data, s.g)
		}

		b, _ := json.Marshal(map[string]any{"data": data, "pagination": map[string]any{"totalCount": len(data), "page": 1, "perPage": 100}})

		return 200, string(b)
	})
	srv.Handle("GET", grP+"/g1", func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.gone {
			return 404, `{"message":"not found","http_status":404}`
		}

		b, _ := json.Marshal(s.g)

		return 200, string(b)
	})
	srv.Handle("GET", grP+`/g1/apis\?.*`, func(string, []byte) (int, string) {
		b, _ := json.Marshal(map[string]any{"data": s.apis, "pagination": map[string]any{"totalCount": len(s.apis)}})

		return 200, string(b)
	})
	srv.Handle("GET", grP+`/g1/deployments/d[0-9]+`, func(path string, _ []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		d := s.rev(path[strings.LastIndex(path, "/")+1:])
		if d == nil {
			return 404, `{"message":"no","http_status":404}`
		}

		b, _ := json.Marshal(d)

		return 200, string(b)
	})
	srv.Handle("POST", grP, func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)

		s.mu.Lock()
		defer s.mu.Unlock()

		b["id"], b["lifecycleState"], b["version"] = "g1", "UNDEPLOYED", 1
		s.g, s.gone = b, false
		out, _ := json.Marshal(b)

		return 201, string(out)
	})
	srv.Handle("PUT", grP+"/g1", func(_ string, body []byte) (int, string) {
		if s.stuck {
			return 200, `{}`
		}

		var b map[string]any
		_ = json.Unmarshal(body, &b)

		s.mu.Lock()
		defer s.mu.Unlock()

		for k, v := range b {
			s.g[k] = v
		}

		v, _ := s.g["version"].(int)
		s.g["version"] = v + 1

		return 200, `{}`
	})
	srv.Handle("POST", grP+"/g1/_deploy", func(string, []byte) (int, string) {
		if s.stuck {
			return 200, `{}`
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		// Every deploy is a new revision: d1 first, then d2, d3, …
		content := map[string]any{"name": s.g["name"], "phase": s.g["phase"], "apiTypes": s.g["apiTypes"], "policies": s.g["policies"], "resources": s.g["resources"]}
		rev := "d1"

		if s.deployed != nil {
			if s.revs == nil {
				s.revs = map[string]map[string]any{}
			}

			rev = "d" + strconv.Itoa(len(s.revs)+2)
			s.revs[rev] = content
		} else {
			s.deployed = content
		}

		s.g["lifecycleState"], s.g["deployedRevisionId"] = "DEPLOYED", rev

		return 200, `{}`
	})
	srv.Handle("POST", grP+"/g1/_undeploy", func(string, []byte) (int, string) {
		if s.stuck {
			return 200, `{}`
		}

		s.mu.Lock()
		s.g["lifecycleState"] = "UNDEPLOYED"
		s.mu.Unlock()

		return 200, `{}`
	})
	srv.Handle("GET", grP+`/g1/deployments\?.*`, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		data := []any{}
		if s.deployed != nil {
			data = append(data, map[string]any{"id": "d1", "label": "first", "deployedAt": "2026-12-15T10:00:00Z",
				"deployedBy": map[string]any{"id": "u1", "displayName": "Ada"}})
		}

		b, _ := json.Marshal(map[string]any{"data": data, "pagination": map[string]any{"totalCount": len(data), "page": 1, "perPage": 10}})

		return 200, string(b)
	})
	srv.Handle("POST", grP+"/g1/deployments/d[0-9]+/_rollback", func(path string, _ []byte) (int, string) {
		if s.stuck {
			return 200, `{}`
		}

		s.mu.Lock()
		v, _ := s.g["version"].(int)
		s.g["version"] = v + 1

		// The deployment's content becomes the current version.
		d := s.rev(strings.TrimSuffix(path[strings.Index(path, "/deployments/")+len("/deployments/"):], "/_rollback"))
		for _, k := range []string{"phase", "apiTypes", "policies", "resources"} {
			if d != nil && !s.noRestore {
				s.g[k] = d[k]
			}
		}

		if s.g["lifecycleState"] == "DEPLOYED" {
			s.g["lifecycleState"] = "PENDING"
		}
		s.mu.Unlock()

		return 200, `{}`
	})
	srv.Handle("DELETE", grP+"/g1", func(string, []byte) (int, string) {
		s.mu.Lock()
		s.gone = true
		s.mu.Unlock()

		return 204, ``
	})

	return srv
}

// rev returns the content of deployment id (nil when unknown).
func (s *grStore) rev(id string) map[string]any {
	if id == "d1" {
		return s.deployed
	}

	return s.revs[id]
}

func writeFile(t *testing.T, name, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestReadsAndRedaction(t *testing.T) {
	st := newStore("DEPLOYED")

	for _, args := range [][]string{{"list"}, {"get", "g1"}, {"apis", "g1"}} {
		for _, format := range []string{"json", "yaml", "table"} {
			r := aioptest.Run(t, st.server(), append(append([]string{"guardrail"}, args...), "-o", format)...)
			if r.Err != nil {
				t.Fatalf("%v %s: %v", args, format, r.Err)
			}

			if strings.Contains(r.Stdout, "CANARY-SECRET") {
				t.Fatalf("%v %s: canary in output", args, format)
			}
		}
	}

	srv := st.server()
	if r := aioptest.Run(t, srv, "guardrail", "list", "--page", "2", "--per-page", "5", "-o", "json"); r.Err != nil ||
		srv.Calls()[0] != "GET "+grP+"?page=2&perPage=5" {
		t.Fatalf("paging: %v %v", r.Err, srv.Calls())
	}
}

func TestCreateFromFlagsIsIdempotent(t *testing.T) {
	pol := writeFile(t, "p.json", `[{"name":"x","policy":"guardrail-llm-rule","enabled":true,"configuration":{"action":"BLOCK","apiKey":"file-secret-value-9"}}]`)
	st := newStore("UNDEPLOYED")
	st.gone = true

	srv := st.server()
	r := aioptest.Run(t, srv, "guardrail", "create", "--name", "guard", "--phase", "request", "--api-type", "llm-proxy", "--policy-file", pol, "-o", "json")

	if r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "created" {
		t.Fatalf("%v %s", r.Err, r.Stdout)
	}

	if strings.Contains(r.Stdout+r.Stderr, "file-secret-value-9") {
		t.Fatal("a policy secret reached the output")
	}

	srv = st.server()

	r = aioptest.Run(t, srv, "guardrail", "create", "--name", "guard", "--phase", "REQUEST", "--api-type", "llm-proxy", "--policy-file", pol, "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 0 || aioptest.DecodeJSON(t, r)["status"] != "exists" {
		t.Fatalf("re-run: %v %v", r.Err, srv.Mutating())
	}

	for _, args := range [][]string{
		{"--name", "x", "--phase", "MIDDLE", "--api-type", "llm-proxy", "--policy-file", pol},
		{"--name", "x", "--phase", "REQUEST", "--policy-file", pol},
		{"--name", "x", "--phase", "REQUEST", "--api-type", "http", "--policy-file", pol},
		{"--phase", "REQUEST", "--api-type", "llm-proxy", "--policy-file", pol},
		{"-f", pol, "--name", "x"},
	} {
		srv = st.server()
		if r = aioptest.Run(t, srv, append([]string{"guardrail", "create"}, args...)...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: %d %v", args, r.Code, srv.Calls())
		}
	}
}

func TestUpdateIsConditionalAndEscalates(t *testing.T) {
	desc := writeFile(t, "d.json", `{"description":"new"}`)
	drop := writeFile(t, "x.json", `{"policies":[{"name":"creds","policy":"guardrail-llm-rule","enabled":false,"configuration":{"action":"BLOCK"}}],"resources":[]}`)
	st := newStore("DEPLOYED")

	// The current resources hold a masked secret: a merge that keeps them
	// is refused.
	if r := aioptest.Run(t, st.server(), "guardrail", "update", "g1", "-f", desc); r.Code != 2 {
		t.Fatalf("masked merge: %d", r.Code)
	}

	srv := st.server()
	r := aioptest.Run(t, srv, "guardrail", "update", "g1", "-f", drop, "-o", "json")

	if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
		t.Fatalf("weakening a deployed guardrail: %d %v", r.Code, srv.Mutating())
	}

	if !strings.Contains(aioptest.PlanText(t, r), "pii-filter/pii") {
		t.Fatal("the plan does not name the lost policy")
	}

	r = aioptest.Run(t, st.server(), "guardrail", "update", "g1", "-f", drop, "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["version"] != "3" {
		t.Fatalf("confirmed update: %v %s", r.Err, r.Stdout)
	}

	srv = st.server()
	if r = aioptest.Run(t, srv, "guardrail", "update", "g1", "-f", drop, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("an unchanged update must send nothing")
	}

	// On an UNDEPLOYED guardrail the same change is a plain write.
	und := newStore("UNDEPLOYED")
	if r = aioptest.Run(t, und.server(), "guardrail", "update", "g1", "-f", drop, "-o", "json"); r.Err != nil {
		t.Fatalf("undeployed update: %v", r.Err)
	}

	if r = aioptest.Run(t, st.server(), "guardrail", "update", "g1", "-f", writeFile(t, "b.json", `{"id":"other"}`)); r.Code != 2 {
		t.Fatalf("unknown field: %d", r.Code)
	}
}

func TestDeployPlanListsTheReach(t *testing.T) {
	st := newStore("UNDEPLOYED")

	r := aioptest.Run(t, st.server(), "guardrail", "deploy", "g1", "--dry-run", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	plan := aioptest.DecodeJSON(t, r)

	notes, _ := json.Marshal(plan["notes"])
	if !strings.Contains(string(notes), "reaches 1 API") || !strings.Contains(string(notes), "api-1") {
		t.Fatalf("the plan does not list the reach: %s", notes)
	}

	r = aioptest.Run(t, st.server(), "guardrail", "deploy", "g1", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["state"] != "DEPLOYED" {
		t.Fatalf("deploy: %v %s", r.Err, r.Stdout)
	}

	srv := st.server()
	if r = aioptest.Run(t, srv, "guardrail", "deploy", "g1", "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("redeploying an unchanged guardrail must send nothing")
	}
}

func TestUndeployRollbackDelete(t *testing.T) {
	st := unreferenced(newStore("DEPLOYED"))
	st.g["deployedRevisionId"] = "d1"
	st.deployed = map[string]any{"phase": "REQUEST"}

	for _, args := range [][]string{{"undeploy", "g1"}, {"rollback", "g1", "d1"}, {"delete", "g1"}} {
		srv := st.server()
		r := aioptest.Run(t, srv, append(append([]string{"guardrail"}, args...), "-o", "json")...)

		if r.Code != 2 || len(srv.Mutating()) != 0 || aioptest.PlanTier(t, r) != "dangerous" {
			t.Fatalf("%v without a token: %d", args, r.Code)
		}

		r = aioptest.Run(t, st.server(), append(append([]string{"guardrail"}, args...), "--confirm", aioptest.Token(t, r), "-o", "json")...)
		if r.Err != nil {
			t.Fatalf("%v confirmed: %v", args, r.Err)
		}
	}

	if r := aioptest.Run(t, st.server(), "guardrail", "get", "g1"); r.Code != 5 {
		t.Fatalf("after delete: %d", r.Code)
	}
}

// deployedStore is a DEPLOYED guardrail whose deployed revision d1 equals
// its current state; tests then change the draft.
func deployedStore() *grStore {
	st := newStore("DEPLOYED")
	st.g["deployedRevisionId"] = "d1"
	st.deployed = map[string]any{}

	for _, k := range []string{"name", "phase", "apiTypes", "policies", "resources"} {
		b, _ := json.Marshal(st.g[k])

		var v any
		_ = json.Unmarshal(b, &v)
		st.deployed[k] = v
	}

	st.deployed["label"], st.deployed["deployedAt"] = "first", "2026-12-15T10:00:00Z"

	return st
}

// Deploy compares the draft with the deployed revision; a draft that
// removes, disables or reconfigures an enabled policy, or changes phase, API
// types or resources, is dangerous to deploy.
func TestDeployOfAWeakeningDraftIsDangerous(t *testing.T) {
	policy := func(g map[string]any, i int) map[string]any {
		list, _ := g["policies"].([]any)
		p, _ := list[i].(map[string]any)

		return p
	}
	cases := map[string]struct {
		edit func(g map[string]any)
		want string
	}{
		"policy removed": {func(g map[string]any) {
			list, _ := g["policies"].([]any)
			g["policies"] = list[:1]
		}, "pii-filter/pii"},
		"policy disabled":       {func(g map[string]any) { policy(g, 1)["enabled"] = false }, "pii-filter/pii"},
		"configuration changed": {func(g map[string]any) { policy(g, 0)["configuration"] = map[string]any{"action": "LOG"} }, "guardrail-llm-rule/creds"},
		"phase changed":         {func(g map[string]any) { g["phase"] = "RESPONSE" }, "phase"},
		"apiType removed":       {func(g map[string]any) { g["apiTypes"] = []any{} }, "apiTypes"},
		"resource changed":      {func(g map[string]any) { g["resources"] = []any{} }, "resources"},
	}

	for name, c := range cases {
		st := deployedStore()
		c.edit(st.g)
		srv := st.server()

		r := aioptest.Run(t, srv, "guardrail", "deploy", "g1", "-o", "json")
		if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
			t.Errorf("%s: code %d mutating %v", name, r.Code, srv.Mutating())

			continue
		}

		if !strings.Contains(aioptest.PlanText(t, r), c.want) {
			t.Errorf("%s: the plan does not name %q", name, c.want)
		}
	}

	// Adding a policy only strengthens the guardrail: a write.
	st := deployedStore()
	list, _ := st.g["policies"].([]any)
	st.g["policies"] = append(list, map[string]any{"name": "more", "policy": "pii-filter", "enabled": true})

	r := aioptest.Run(t, st.server(), "guardrail", "deploy", "g1", "--dry-run", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
		t.Fatalf("adding a policy: %v %s", r.Err, r.Stdout)
	}

	// The deployed revision cannot be read: fail closed.
	st = deployedStore()
	st.deployed = nil
	st.g["phase"] = "RESPONSE"

	r = aioptest.Run(t, st.server(), "guardrail", "deploy", "g1", "-o", "json")
	if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" {
		t.Fatalf("unreadable deployed revision: %d", r.Code)
	}

	c, _, err := guardrail.NewGuardrailCmd(&factory.Factory{}).Find([]string{"deploy"})
	if err != nil || cmdmeta.MaxTierOf(c) != cmdmeta.TierDangerous {
		t.Fatalf("deploy max tier: %v", err)
	}
}

// On a DEPLOYED guardrail, update escalates on every change the deploy
// check sees, not only a removed or disabled policy.
func TestUpdateOfADeployedGuardrailSeesConfigurationAndPhase(t *testing.T) {
	res := `"resources":[{"name":"model","type":"ai-model","configuration":{"apiKey":"new-file-key-0001"}}]`
	for name, body := range map[string]string{
		"configuration": `{"policies":[{"name":"creds","policy":"guardrail-llm-rule","enabled":true,"configuration":{"action":"LOG"}},` +
			`{"name":"pii","policy":"pii-filter","enabled":true,"configuration":{}}],` + res + `}`,
		"phase": `{"phase":"RESPONSE",` + res + `}`,
	} {
		srv := deployedStore().server()

		r := aioptest.Run(t, srv, "guardrail", "update", "g1", "-f", writeFile(t, "u.json", body), "-o", "json")
		if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
			t.Errorf("%s: code %d mutating %v", name, r.Code, srv.Mutating())
		}
	}
}

// While an API references the guardrail the server refuses the undeploy
// (409): gctl refuses at plan time, dry-run included (exit 6, no token,
// nothing sent), names the API and the detach command.
func TestUndeployRefusedWhileReferenced(t *testing.T) {
	st := newStore("DEPLOYED")

	for _, extra := range [][]string{{"--dry-run"}, nil} {
		srv := st.server()
		r := aioptest.Run(t, srv, append([]string{"guardrail", "undeploy", "g1", "-o", "json"}, extra...)...)

		ce, ok := clierr.As(r.Err)
		if !ok || ce.Code != clierr.CodeConflict || len(srv.Mutating()) != 0 || r.Stdout != "" {
			t.Fatalf("%v: err %v, writes %v, stdout %q", extra, r.Err, srv.Mutating(), r.Stdout)
		}

		if !strings.Contains(ce.Message, "api-1 (assistant)") ||
			!strings.Contains(ce.Hint, "gctl ai llm-proxy set api-1 --section guardrails") {
			t.Fatalf("message %q hint %q", ce.Message, ce.Hint)
		}
	}
}
