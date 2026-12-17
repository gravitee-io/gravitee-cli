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
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// plan deprecate and reorder against the 05 §4.2 unit classes (wp11
// completion r1 s5).

// published is the store with p1 and p2 both PUBLISHED (orders 1, 2).
func published() *planStore {
	st := newStore()
	st.plans[1]["status"] = "PUBLISHED"

	return st
}

// Route class: deprecate plans twice (refusal, confirmed run), POSTs and
// reads back; reorder reads, POSTs and reads back; the re-runs read only.
func TestPlanDeprecateReorderDoDRoutes(t *testing.T) {
	st := published()
	srv := st.server("MCP_PROXY")
	refusal := aioptest.Run(t, srv, "plan", "deprecate", "--api", api, "p1")

	r := aioptest.Run(t, srv, "plan", "deprecate", "--api", api, "p1", "--confirm", aioptest.Token(t, refusal), "-o", "json")
	want := []string{readAPI, readPlans, readAPI, readPlans, "POST " + plansP + "/p1/_deprecate", readPlans}

	if r.Err != nil || !reflect.DeepEqual(srv.Calls(), want) || aioptest.DecodeJSON(t, r)["state"] != "DEPRECATED" {
		t.Fatalf("deprecate: %v\n got %v\nwant %v", r.Err, srv.Calls(), want)
	}

	srv = st.server("MCP_PROXY")
	if again := aioptest.Run(t, srv, "plan", "deprecate", "--api", api, "p1", "-o", "json"); again.Err != nil ||
		!reflect.DeepEqual(srv.Calls(), []string{readAPI, readPlans}) || aioptest.DecodeJSON(t, again)["status"] != "unchanged" {
		t.Fatalf("deprecate re-run: %v %v", again.Err, srv.Calls())
	}

	st = published()
	srv = st.server("MCP_PROXY")

	r = aioptest.Run(t, srv, "plan", "reorder", "--api", api, "p2", "--order", "1", "-o", "json")
	if want := []string{readAPI, readPlans, "POST " + plansP + "/p2/_reorder", readPlans}; r.Err != nil || !reflect.DeepEqual(srv.Calls(), want) {
		t.Fatalf("reorder: %v\n got %v\nwant %v", r.Err, srv.Calls(), want)
	}

	// The other published plan moved (4.14.3 renumbers, spikes.md WP11-C5).
	if fmt.Sprint(st.plans[0]["order"]) != "2" {
		t.Fatalf("p1 order after the reorder: %v", st.plans[0]["order"])
	}

	srv = st.server("MCP_PROXY")
	if again := aioptest.Run(t, srv, "plan", "reorder", "--api", api, "p2", "--order", "1", "-o", "json"); again.Err != nil ||
		!reflect.DeepEqual(srv.Calls(), []string{readAPI, readPlans}) || aioptest.DecodeJSON(t, again)["status"] != "unchanged" {
		t.Fatalf("reorder re-run: %v %v", again.Err, srv.Calls())
	}
}

// Tier class: deprecate is dangerous (no token 2, malformed or foreign
// token 6, reads only) and its plan says it cannot be undone; reorder is a
// write and notes the other plans move.
func TestPlanDeprecateReorderDoDTiers(t *testing.T) {
	r := aioptest.Run(t, published().server("MCP_PROXY"), "plan", "deprecate", "--api", api, "p1", "--dry-run", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "dangerous" || !strings.Contains(r.Stdout, "cannot be undone") {
		t.Fatalf("deprecate plan: %v %s", r.Err, r.Stdout)
	}

	r = aioptest.Run(t, published().server("MCP_PROXY"), "plan", "reorder", "--api", api, "p2", "--order", "1", "--dry-run", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" || !strings.Contains(r.Stdout, "move to make room") {
		t.Fatalf("reorder plan: %v %s", r.Err, r.Stdout)
	}

	other := aioptest.Token(t, aioptest.Run(t, published().server("MCP_PROXY"), "plan", "close", "--api", api, "p1"))

	for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
		args := []string{"plan", "deprecate", "--api", api, "p1"}
		if extra != "" {
			args = append(args, "--confirm", extra)
		}

		srv := published().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, args...); r.Code != code || len(srv.Mutating()) != 0 {
			t.Errorf("deprecate token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
		}
	}
}

// Output class: json and yaml equal, -o id prints the plan id.
func TestPlanDeprecateReorderDoDOutputs(t *testing.T) {
	args := []string{"plan", "reorder", "--api", api, "p2", "--order", "1"}
	js := aioptest.Run(t, published().server("MCP_PROXY"), append(args, "-o", "json")...)
	ym := aioptest.Run(t, published().server("MCP_PROXY"), append(args, "-o", "yaml")...)

	var fromJSON, fromYAML map[string]any
	if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
		t.Fatalf("decode: %s / %s", js.Stdout, ym.Stdout)
	}

	a, _ := json.Marshal(fromJSON)
	b, _ := json.Marshal(fromYAML)

	if string(a) != string(b) || fromJSON["order"] != "1" {
		t.Fatalf("json and yaml: %s / %s", a, b)
	}

	if id := aioptest.Run(t, published().server("MCP_PROXY"), append(args, "-o", "id")...); id.Stdout != "p2\n" {
		t.Fatalf("-o id: %q", id.Stdout)
	}
}

// Errors class: 401/403/404/500 on the type read or the plan list → exit
// 3/4/5/9 and no write; unknown plan exit 5; a plan in the wrong status
// is exit 6 before any write.
func TestPlanDeprecateReorderDoDErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"deprecate": {"plan", "deprecate", "--api", api, "p1"},
		"reorder":   {"plan", "reorder", "--api", api, "p2", "--order", "1"},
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

	for name, c := range map[string]struct {
		st   *planStore
		args []string
		code int
	}{
		"deprecate unknown":  {published(), []string{"plan", "deprecate", "--api", api, "p7"}, 5},
		"deprecate staging":  {newStore(), []string{"plan", "deprecate", "--api", api, "p2"}, 6},
		"reorder unknown":    {published(), []string{"plan", "reorder", "--api", api, "p7", "--order", "1"}, 5},
		"reorder staging":    {newStore(), []string{"plan", "reorder", "--api", api, "p2", "--order", "1"}, 6},
		"reorder past last":  {published(), []string{"plan", "reorder", "--api", api, "p2", "--order", "3"}, 2},
		"reorder deprecated": {deprecated(), []string{"plan", "reorder", "--api", api, "p2", "--order", "1"}, 6},
		"reorder only one":   {newStore(), []string{"plan", "reorder", "--api", api, "p1", "--order", "2"}, 2},
		"deprecate closed":   {closed(), []string{"plan", "deprecate", "--api", api, "p2"}, 6},
	} {
		srv := c.st.server("MCP_PROXY")
		if r := aioptest.Run(t, srv, c.args...); r.Code != c.code || len(srv.Mutating()) != 0 {
			t.Errorf("%s: exit %d (want %d), writes %v, %s", name, r.Code, c.code, srv.Mutating(), r.Stderr)
		}
	}
}

func deprecated() *planStore {
	st := published()
	st.plans[1]["status"] = "DEPRECATED"

	return st
}

func closed() *planStore {
	st := newStore()
	st.plans[1]["status"] = "CLOSED"

	return st
}

// Refusal class: missing or bad flags and ids exit 2 with no call.
func TestPlanDeprecateReorderDoDUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"deprecate no id":   {"plan", "deprecate", "--api", api},
		"deprecate no api":  {"plan", "deprecate", "p1"},
		"deprecate two ids": {"plan", "deprecate", "--api", api, "p1", "p2"},
		"reorder no order":  {"plan", "reorder", "--api", api, "p1"},
		"reorder zero":      {"plan", "reorder", "--api", api, "p1", "--order", "0"},
		"reorder negative":  {"plan", "reorder", "--api", api, "p1", "--order", "-1"},
		"reorder not int":   {"plan", "reorder", "--api", api, "p1", "--order", "first"},
		"reorder no api":    {"plan", "reorder", "p1", "--order", "1"},
		"reorder bad api":   {"plan", "reorder", "--api", "a/1", "p1", "--order", "1"},
	} {
		srv := published().server("MCP_PROXY")
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// Read-back class: accepted but not applied is exit 6 after one write.
func TestPlanDeprecateReorderDoDReadBackMismatch(t *testing.T) {
	st := published()
	st.lie = true
	srv := st.server("MCP_PROXY")
	refusal := aioptest.Run(t, srv, "plan", "deprecate", "--api", api, "p1")

	if r := aioptest.Run(t, srv, "plan", "deprecate", "--api", api, "p1", "--confirm", aioptest.Token(t, refusal)); r.Code != 6 ||
		len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
		t.Errorf("deprecate: exit %d, writes %v", r.Code, srv.Mutating())
	}

	st = published()
	st.lie = true
	srv = st.server("MCP_PROXY")

	if r := aioptest.Run(t, srv, "plan", "reorder", "--api", api, "p2", "--order", "1"); r.Code != 6 ||
		len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
		t.Errorf("reorder: exit %d, writes %v", r.Code, srv.Mutating())
	}
}
