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
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// plan create, list, publish, close and update against the 05 §4.2 unit
// classes (wp11 completion r1 s4).

var (
	readAPI     = "GET " + apiP
	readPlans   = "GET " + plansP
	readGeneral = "GET " + generalP
)

// Route class: the exact calls of each leaf, its confirmed run and its
// re-run (W and D re-runs read only).
func TestPlanDoDRoutes(t *testing.T) {
	st := newStore()
	desc := writeJSON(t, `{"description":"better"}`)

	// publish also reads the proxy's deploymentState before the publish and
	// after it (R2-C16).
	for name, c := range map[string]struct {
		args        []string
		want, rerun []string
	}{
		"create": {[]string{"plan", "create", "--api", api, "--name", "silver", "--security", "api-key"},
			[]string{readAPI, readPlans, "POST " + plansP, readPlans}, []string{readAPI, readPlans}},
		"publish": {[]string{"plan", "publish", "--api", api, "p2"},
			[]string{readAPI, readPlans, readGeneral, "POST " + plansP + "/p2/_publish", readPlans, readGeneral},
			[]string{readAPI, readPlans, readGeneral}},
		"update": {[]string{"plan", "update", "--api", api, "p1", "-f", desc},
			[]string{readAPI, readPlans, "PUT " + plansP + "/p1", readPlans}, []string{readAPI, readPlans}},
	} {
		srv := st.server("MCP_PROXY")

		if r := aioptest.Run(t, srv, append(c.args, "-o", "json")...); r.Err != nil || !reflect.DeepEqual(srv.Calls(), c.want) {
			t.Errorf("%s: %v\n got %v\nwant %v", name, r.Err, srv.Calls(), c.want)
		}

		srv = st.server("MCP_PROXY")
		if r := aioptest.Run(t, srv, append(c.args, "-o", "json")...); r.Err != nil || !reflect.DeepEqual(srv.Calls(), c.rerun) {
			t.Errorf("%s re-run: %v %v", name, r.Err, srv.Calls())
		}
	}

	// close (D): the plan reads twice (refusal, confirmed run), POST, read
	// back; the re-run finds it CLOSED (the AIM list keeps closed plans,
	// spikes.md WP11-C4) and sends nothing.
	srv := st.server("MCP_PROXY")
	refusal := aioptest.Run(t, srv, "plan", "close", "--api", api, "p1")

	r := aioptest.Run(t, srv, "plan", "close", "--api", api, "p1", "--confirm", aioptest.Token(t, refusal), "-o", "json")
	want := []string{readAPI, readPlans, readAPI, readPlans, "POST " + plansP + "/p1/_close", readPlans}

	if r.Err != nil || !reflect.DeepEqual(srv.Calls(), want) || aioptest.DecodeJSON(t, r)["state"] != "CLOSED" {
		t.Fatalf("close: %v\n got %v\nwant %v", r.Err, srv.Calls(), want)
	}

	srv = st.server("MCP_PROXY")
	if r := aioptest.Run(t, srv, "plan", "close", "--api", api, "p1", "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(srv.Calls(), []string{readAPI, readPlans}) || aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatalf("close re-run: %v %v", r.Err, srv.Calls())
	}

	// LLM and A2A proxies use their own collection.
	for apiType, coll := range map[string]string{"LLM_PROXY": "llm-proxies", "A2A_PROXY": "a2a-proxies"} {
		srv := aioptest.New().JSON("GET", apiP, `{"type":"`+apiType+`"}`).JSON("GET", aioptest.AIMBase+"/"+coll+"/a1/plans", `[]`)
		if r := aioptest.Run(t, srv, "plan", "list", "--api", api, "-o", "json"); r.Err != nil ||
			!reflect.DeepEqual(srv.Calls(), []string{readAPI, "GET " + aioptest.AIMBase + "/" + coll + "/a1/plans"}) {
			t.Errorf("%s list: %v %v", apiType, r.Err, srv.Calls())
		}
	}
}

// Tier class: close is dangerous and refused without a token, with a
// malformed or another leaf's token, with reads only; a token of the write
// plan does not confirm the same leaf once its plan escalated.
func TestPlanDoDTiers(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"create":         {[]string{"plan", "create", "--api", api, "--name", "silver", "--security", "api-key"}, "write"},
		"create keyless": {[]string{"plan", "create", "--api", api, "--name", "open", "--security", "keyless"}, "dangerous"},
		"publish":        {[]string{"plan", "publish", "--api", api, "p2"}, "write"},
		"update":         {[]string{"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"description":"x"}`)}, "write"},
		"update auto":    {[]string{"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"validation":"AUTO"}`)}, "dangerous"},
		"close":          {[]string{"plan", "close", "--api", api, "p2"}, "dangerous"},
	} {
		srv := newStore().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, append(c.args, "--dry-run", "-o", "json")...); r.Err != nil ||
			aioptest.DecodeJSON(t, r)["tier"] != c.want || len(srv.Mutating()) != 0 {
			t.Errorf("%s: %v %s", name, r.Err, r.Stdout)
		}
	}

	other := aioptest.Token(t, aioptest.Run(t, newStore().server("MCP_PROXY"), "plan", "deprecate", "--api", api, "p1"))

	for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
		args := []string{"plan", "close", "--api", api, "p2"}
		if extra != "" {
			args = append(args, "--confirm", extra)
		}

		srv := newStore().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, args...); r.Code != code || len(srv.Mutating()) != 0 {
			t.Errorf("close token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
		}
	}

	// Escalation fixture: the publish of an API_KEY plan plans as write;
	// once the plan is keyless the same command is dangerous and the
	// write plan's token does not confirm it.
	st := newStore()
	st.plans[1]["security"] = map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}}
	tok, _ := aioptest.DecodeJSON(t, aioptest.Run(t, st.server("MCP_PROXY"), "plan", "publish", "--api", api, "p2", "--dry-run", "-o", "json"))["confirmToken"].(string)

	st.plans[1]["security"] = map[string]any{"type": "KEYLESS"}
	srv := st.server("MCP_PROXY")

	if r := aioptest.Run(t, srv, "plan", "publish", "--api", api, "p2", "--confirm", tok); r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Fatalf("write token on the keyless publish: exit %d, writes %v", r.Code, srv.Mutating())
	}
}

// Output class for the write results: json and yaml equal, -o id prints
// the plan id.
func TestPlanDoDOutputs(t *testing.T) {
	for name, args := range map[string][]string{
		"create":  {"plan", "create", "--api", api, "--name", "silver", "--security", "api-key"},
		"publish": {"plan", "publish", "--api", api, "p2"},
		"update":  {"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"description":"x"}`)},
	} {
		js := aioptest.Run(t, newStore().server("MCP_PROXY"), append(args, "-o", "json")...)
		ym := aioptest.Run(t, newStore().server("MCP_PROXY"), append(args, "-o", "yaml")...)

		var fromJSON, fromYAML map[string]any
		if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
			t.Fatalf("%s decode: %s / %s", name, js.Stdout, ym.Stdout)
		}

		a, _ := json.Marshal(fromJSON)
		b, _ := json.Marshal(fromYAML)

		if string(a) != string(b) {
			t.Errorf("%s: json and yaml differ", name)
		}

		id := aioptest.Run(t, newStore().server("MCP_PROXY"), append(args, "-o", "id")...)
		if want := asStr(fromJSON["id"]) + "\n"; id.Stdout != want || want == "\n" {
			t.Errorf("%s -o id: %q (want %q)", name, id.Stdout, want)
		}
	}
}

func asStr(v any) string {
	s, _ := v.(string)

	return s
}

// Errors class: the type read, then the plan list, answering
// 401/403/404/500 gives exit 3/4/5/9 and no write.
func TestPlanDoDErrors(t *testing.T) {
	desc := writeJSON(t, `{"description":"x"}`)

	for name, args := range map[string][]string{
		"list":    {"plan", "list", "--api", api},
		"create":  {"plan", "create", "--api", api, "--name", "silver", "--security", "api-key"},
		"publish": {"plan", "publish", "--api", api, "p2"},
		"close":   {"plan", "close", "--api", api, "p2"},
		"update":  {"plan", "update", "--api", api, "p1", "-f", desc},
	} {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			body := `{"message":"x","http_status":` + strconv.Itoa(status) + `}`

			for _, srv := range []*aioptest.Server{
				aioptest.New().Status("GET", apiP, status, body),
				aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`).Status("GET", plansP, status, body),
			} {
				if r := aioptest.Run(t, srv, args...); r.Code != code || len(srv.Mutating()) != 0 {
					t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
				}
			}
		}
	}

	// A plan id that is not on the API: exit 5 before any write.
	for _, args := range [][]string{{"plan", "publish", "--api", api, "p7"}, {"plan", "close", "--api", api, "p7"}} {
		srv := newStore().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, args...); r.Code != 5 || len(srv.Mutating()) != 0 {
			t.Errorf("%v: exit %d", args, r.Code)
		}
	}
}

// Refusal class: malformed ids, missing arguments and bad flags exit 2
// with no call.
func TestPlanDoDUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"list bad api":     {"plan", "list", "--api", "a/1"},
		"list arg":         {"plan", "list", "--api", api, "p1"},
		"create bad api":   {"plan", "create", "--api", "a?1", "--name", "x", "--security", "api-key"},
		"create bad sec":   {"plan", "create", "--api", api, "--name", "x", "--security", "open"},
		"create bad valid": {"plan", "create", "--api", api, "--name", "x", "--security", "api-key", "--validation", "maybe"},
		"publish no api":   {"plan", "publish", "p1"},
		"publish two ids":  {"plan", "publish", "--api", api, "p1", "p2"},
		"close no id":      {"plan", "close", "--api", api},
		"close no api":     {"plan", "close", "p1"},
		"update no file":   {"plan", "update", "--api", api, "p1"},
		"update bad sec":   {"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"security":"API_KEY"}`)},
		"update id field":  {"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"id":"p2"}`)},
	} {
		srv := newStore().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// Read-back class: a write the server accepted but did not apply, or
// applied differently, is exit 6 after exactly one write.
func TestPlanDoDReadBackMismatch(t *testing.T) {
	lying := func() *planStore {
		st := newStore()
		st.lie = true

		return st
	}

	for name, args := range map[string][]string{
		"update description":     {"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"description":"x"}`)},
		"update tags":            {"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"tags":["t1"]}`)},
		"update characteristics": {"plan", "update", "--api", api, "p1", "-f", writeJSON(t, `{"characteristics":["fast"]}`)},
	} {
		srv := lying().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, args...); r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
			t.Errorf("%s: exit %d, writes %v, %s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}

	// close: accepted, still PUBLISHED.
	srv := lying().server("MCP_PROXY")
	refusal := aioptest.Run(t, srv, "plan", "close", "--api", api, "p1")

	if r := aioptest.Run(t, srv, "plan", "close", "--api", api, "p1", "--confirm", aioptest.Token(t, refusal)); r.Code != 6 || len(srv.Mutating()) != 1 {
		t.Errorf("close: exit %d, writes %v", r.Code, srv.Mutating())
	}

	// create: the server keeps the plan but drops the custom header of the
	// security configuration (every field sent is read back).
	srv = aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`)
	created := false

	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		if !created {
			return 200, `[]`
		}

		return 200, `[{"id":"p9","name":"silver","status":"STAGING","validation":"MANUAL","security":{"type":"API_KEY","configuration":{"source":"HEADER"}}}]`
	})
	srv.Handle("POST", plansP, func(string, []byte) (int, string) {
		created = true

		return 201, `{"id":"p9"}`
	})

	if r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "silver", "--security", "api-key", "--header", "X-Key"); r.Code != 6 ||
		len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
		t.Fatalf("create without the header: exit %d, writes %v, %s", r.Code, srv.Mutating(), r.Stderr)
	}
}

// Idempotency: the server adds defaults to a security configuration
// (apiKeyHeaderPresentWhenCustomEnabled, spikes.md WP11-C4), so the re-run of
// a security update sends nothing; a new secret never matches a masked one.
func TestPlanUpdateReRunToleratesServerDefaults(t *testing.T) {
	st := newStore()
	st.plans[0]["security"] = map[string]any{"type": "API_KEY", "configuration": map[string]any{
		"source": "HEADER", "enableCustomApiKeyHeader": true, "apiKeyHeader": "X-Key", "apiKeyHeaderPresentWhenCustomEnabled": true,
	}}

	sec := writeJSON(t, `{"security":{"type":"API_KEY","configuration":{"source":"HEADER","enableCustomApiKeyHeader":true,"apiKeyHeader":"X-Key"}}}`)
	srv := st.server("MCP_PROXY")

	if r := aioptest.Run(t, srv, "plan", "update", "--api", api, "p1", "-f", sec, "-o", "json"); r.Err != nil ||
		len(srv.Mutating()) != 0 || aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatalf("re-run with the server's extra key: %v %v", r.Err, srv.Mutating())
	}

	// p2's clientSecret reads back masked: a new secret is a change.
	jwt := writeJSON(t, `{"security":{"type":"JWT","configuration":{"signature":"RSA_RS256","clientSecret":"new-secret-value-0099"}}}`)
	srv = newStore().server("MCP_PROXY")

	if r := aioptest.Run(t, srv, "plan", "update", "--api", api, "p2", "-f", jwt, "-o", "json"); r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" {
		t.Fatalf("new secret over a masked one: exit %d", r.Code)
	}
}
