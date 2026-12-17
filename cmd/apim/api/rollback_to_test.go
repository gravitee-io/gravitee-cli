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

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const (
	evGet   = "GET " + v2 + "/apis/api-1/events/e-1"
	apiGet  = "GET " + v2 + "/apis/api-1"
	rbPost  = "POST " + v2 + "/apis/api-1/_rollback"
	apiJSON = `{"id":"api-1","name":"Weather","deploymentState":"NEED_REDEPLOY"}`
)

func rollbackRoutes() map[string][]reply {
	return map[string][]reply{
		evGet:  ok(publishEvent("e-1", "1", "first")),
		apiGet: ok(apiJSON),
		rbPost: ok(""),
	}
}

func dryRunToken(t *testing.T, routes map[string][]reply) string {
	t.Helper()

	tc, r := newTC(t, routes, "json")

	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1", "--dry-run"); err != nil {
		t.Fatalf("dry run: %v", err)
	}

	if m := r.mutating(); len(m) != 0 {
		t.Fatalf("the dry run sent %v", m)
	}

	var plan struct {
		Tier         string   `json:"tier"`
		Command      string   `json:"command"`
		ConfirmToken string   `json:"confirmToken"`
		DryRun       bool     `json:"dryRun"`
		Notes        []string `json:"notes"`
		Items        []struct {
			Method, Path, Action string
		} `json:"items"`
	}

	if err := json.Unmarshal(tc.Out.Bytes(), &plan); err != nil {
		t.Fatalf("plan is not JSON: %s", tc.Out.String())
	}

	if plan.Tier != "dangerous" || !plan.DryRun || plan.ConfirmToken == "" || len(plan.Items) != 1 ||
		plan.Items[0].Method != "POST" || plan.Items[0].Path != v2+"/apis/api-1/_rollback" {
		t.Fatalf("plan = %+v", plan)
	}

	if !strings.Contains(strings.Join(plan.Notes, "\n"), `deployment #1 ("first")`) {
		t.Errorf("notes = %v", plan.Notes)
	}

	if strings.Contains(tc.Out.String(), "SECRET-PAYLOAD") {
		t.Fatal("the plan shows the event payload")
	}

	return plan.ConfirmToken
}

func TestRollbackToDryRunThenConfirm(t *testing.T) {
	token := dryRunToken(t, rollbackRoutes())

	routes := rollbackRoutes()
	routes[apiGet] = []reply{{body: apiJSON}, {body: `{"id":"api-1","deploymentState":"NEED_REDEPLOY"}`}}
	tc, r := newTC(t, routes, "json")

	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1", "--confirm", token); err != nil {
		t.Fatalf("confirmed run: %v", err)
	}

	if m := r.mutating(); len(m) != 1 || m[0] != rbPost {
		t.Fatalf("mutating calls = %v", m)
	}

	if body := string(r.bodies[rbPost]); body != `{"eventId":"e-1"}` {
		t.Errorf("body = %s", body)
	}

	var res map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &res); err != nil {
		t.Fatal(tc.Out.String())
	}

	if res["status"] != "rolled-back" || res["id"] != "api-1" || res["eventId"] != "e-1" || res["deploymentNumber"] != "1" ||
		res["deploymentState"] != "NEED_REDEPLOY" || res["target"] == nil {
		t.Errorf("result = %v", res)
	}
}

func TestRollbackToRefusesWithoutToken(t *testing.T) {
	for _, extra := range [][]string{nil, {"--yes"}} {
		tc, r := newTC(t, rollbackRoutes(), "table")

		err := testutil.Execute(newRollbackCmd(tc.Factory), append([]string{"api-1", "--to", "e-1"}, extra...)...)
		if exitCode(err) != 2 {
			t.Fatalf("%v: err = %v, want exit 2", extra, err)
		}

		ce, _ := clierr.As(err)
		if d, isMap := ce.Details.(map[string]any); !isMap || d["confirmToken"] == "" {
			t.Errorf("no token in the refusal: %+v", ce.Details)
		}

		if m := r.mutating(); len(m) != 0 {
			t.Fatalf("%v: sent %v before confirmation", extra, m)
		}
	}
}

func TestRollbackToRejectsAStaleOrForeignToken(t *testing.T) {
	token := dryRunToken(t, rollbackRoutes())

	routes := rollbackRoutes()
	routes[apiGet] = ok(`{"id":"api-1","name":"Weather changed since","deploymentState":"NEED_REDEPLOY"}`)
	tc, r := newTC(t, routes, "table")

	err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1", "--confirm", token)
	if exitCode(err) != 6 || len(r.mutating()) != 0 {
		t.Fatalf("changed API: err %v, calls %v", err, r.mutating())
	}

	tc, _ = newTC(t, rollbackRoutes(), "table")
	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1", "--confirm", "garbage"); exitCode(err) != 6 {
		t.Fatalf("malformed token: %v", err)
	}
}

func TestRollbackToValidatesTheDeployment(t *testing.T) {
	cases := map[string]struct {
		event string
		code  int
		want  string
	}{
		"not a deployment": {`{"id":"e-1","type":"START_API","properties":{"API_ID":"api-1"}}`, 2, "not a deployment"},
		"another API":      {`{"id":"e-1","type":"PUBLISH_API","properties":{"API_ID":"api-2"}}`, 2, "another API"},
		"bad JSON":         {`[`, 1, "failed to parse event"},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tc, r := newTC(t, map[string][]reply{evGet: ok(c.event)}, "table")

			err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1", "--dry-run")
			if exitCode(err) != c.code || !strings.Contains(err.Error(), c.want) || len(r.mutating()) != 0 {
				t.Fatalf("err = %v (exit %d)", err, exitCode(err))
			}
		})
	}

	tc, _ := newTC(t, map[string][]reply{evGet: {{status: 404, body: "not found"}}}, "table")

	err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1")
	if exitCode(err) != 5 || !strings.Contains(err.Error(), "deployment") {
		t.Fatalf("404: %v", err)
	}

	tc, _ = newTC(t, map[string][]reply{evGet: {{status: 500, body: "boom"}}}, "table")
	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1"); err == nil {
		t.Fatal("500: no error")
	}

	tc, _ = newTC(t, map[string][]reply{evGet: ok(publishEvent("e-1", "1", "")), apiGet: {{status: 500}}}, "table")
	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1"); err == nil {
		t.Fatal("API read failure: no error")
	}

	tc, r := newTC(t, nil, "table")
	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "a/b"); exitCode(err) != 2 || len(r.calls) != 0 {
		t.Fatalf("bad id: %v", err)
	}
}

func TestRollbackFlagRules(t *testing.T) {
	cases := [][]string{
		{"api-1"},
		{"api-1", "--to", "e-1", "--event-id", "e-1"},
		{"api-1", "--event-id", "e-1", "--dry-run"},
		{"api-1", "--event-id", "e-1", "--confirm", "x"},
	}

	for _, args := range cases {
		tc, r := newTC(t, nil, "table")

		if err := testutil.Execute(newRollbackCmd(tc.Factory), args...); exitCode(err) != 2 || len(r.calls) != 0 {
			t.Errorf("%v: err %v, calls %v", args, err, r.calls)
		}
	}
}

func TestRollbackConfirmedFailureIsReported(t *testing.T) {
	token := dryRunToken(t, rollbackRoutes())

	routes := rollbackRoutes()
	routes[rbPost] = []reply{{status: 400, body: "guardrail withdrawn"}}
	tc, _ := newTC(t, routes, "table")

	err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--to", "e-1", "--confirm", token)
	if err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestRollbackHelpPointsAtDeployments(t *testing.T) {
	cmd := newRollbackCmd(testutil.NewFactory(&testutil.NoOpClient).Factory)

	for _, want := range []string{"gctl apim api deployments", "--dry-run", "--confirm", "--event-id"} {
		if !strings.Contains(cmd.Long+cmd.Example, want) {
			t.Errorf("rollback --help lacks %q", want)
		}
	}

	if labelSuffix("") != "" || labelSuffix("x") != ` ("x")` {
		t.Error("labelSuffix")
	}
}
