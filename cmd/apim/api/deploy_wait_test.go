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
	"time"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const (
	latestQ = "GET " + v2 + "/apis/api-1/events?page=1&perPage=5&types=PUBLISH_API"
	deployP = "POST " + v2 + "/apis/api-1/deployments"
)

// fakeClock makes the poll loop instant and deterministic.
func fakeClock(t *testing.T) {
	t.Helper()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	oldNow, oldSleep := deployNow, deploySleep

	deployNow = func() time.Time { return now }
	deploySleep = func(d time.Duration) { now = now.Add(d) }

	t.Cleanup(func() { deployNow, deploySleep = oldNow, oldSleep })
}

func TestDeployWaitReportsTheNewDeployment(t *testing.T) {
	fakeClock(t)

	tc, r := newTC(t, map[string][]reply{
		latestQ: {
			{body: page(publishEvent("e-1", "1", ""))},
			{body: page(publishEvent("e-1", "1", ""))},
			{body: page(publishEvent("e-2", "2", "release 2"), publishEvent("e-1", "1", ""))},
		},
		deployP: ok(""),
		apiGet:  {{body: `{"deploymentState":"NEED_REDEPLOY"}`}, {body: `{"deploymentState":"DEPLOYED"}`}},
	}, "json")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--label", "release 2", "--wait"); err != nil {
		t.Fatal(err)
	}

	var d map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &d); err != nil {
		t.Fatal(tc.Out.String())
	}

	if d["status"] != "deployed" || d["eventId"] != "e-2" || d["deploymentNumber"] != float64(2) ||
		d["deploymentLabel"] != "release 2" || d["deploymentState"] != "DEPLOYED" || d["deployedAt"] == "" {
		t.Errorf("result = %v", d)
	}

	if body := string(r.bodies[deployP]); body != `{"deploymentLabel":"release 2"}` {
		t.Errorf("deploy body = %s", body)
	}

	if m := r.mutating(); len(m) != 1 {
		t.Errorf("mutating = %v", m)
	}
}

func TestDeployWaitFirstDeploymentAndTableOutput(t *testing.T) {
	fakeClock(t)

	tc, _ := newTC(t, map[string][]reply{
		latestQ: {{body: page()}, {body: page(publishEvent("e-1", "1", "v1"))}},
		deployP: ok(""),
		apiGet:  ok(`{"deploymentState":"DEPLOYED"}`),
	}, "table")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(tc.Out.String(), `deployed: deployment #1 ("v1"), event e-1`) {
		t.Errorf("table = %q", tc.Out.String())
	}

	tc, _ = newTC(t, map[string][]reply{
		latestQ: {{body: page()}, {body: page(publishEvent("e-1", "1", ""))}},
		deployP: ok(""),
		apiGet:  ok(`{"deploymentState":"DEPLOYED"}`),
	}, "id")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err != nil || tc.Out.String() != "api-1\n" {
		t.Errorf("id output %q, err %v", tc.Out.String(), err)
	}
}

func TestDeployWaitWithoutNumbersUsesTheEventID(t *testing.T) {
	fakeClock(t)

	noNum := func(id string) string {
		return `{"id":"` + id + `","type":"PUBLISH_API","createdAt":"2026-12-01T10:00:00Z"}`
	}
	tc, _ := newTC(t, map[string][]reply{
		latestQ: {{body: page(noNum("old"))}, {body: page(noNum("old"))}, {body: page(noNum("new"))}},
		deployP: ok(""),
		apiGet:  ok(`{"deploymentState":"DEPLOYED"}`),
	}, "json")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err != nil || !strings.Contains(tc.Out.String(), `"eventId": "new"`) {
		t.Fatalf("out %s err %v", tc.Out.String(), err)
	}
}

func TestDeployWaitTimesOut(t *testing.T) {
	fakeClock(t)

	tc, r := newTC(t, map[string][]reply{
		latestQ: ok(page(publishEvent("e-1", "1", ""))),
		deployP: ok(""),
	}, "table")

	err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait", "--timeout", "5s")
	if exitCode(err) != 9 || !strings.Contains(err.Error(), "within 5s") {
		t.Fatalf("err = %v (exit %d)", err, exitCode(err))
	}

	if n := r.count(latestQ); n < 5 || n > 8 {
		t.Errorf("polled %d times in 5s at 1s", n)
	}

	// Regression (review V15-3): the deploy was sent, so the timeout must not
	// invite a blind retry that records a second deployment.
	if ce := clierr.Classify(err); ce.Retryable() || !strings.Contains(ce.Hint, "do not retry the deploy") {
		t.Errorf("retryable = %v, hint %q", ce.Retryable(), ce.Hint)
	}
}

// Regression (review V15-7): --timeout without --wait used to be ignored.
func TestDeployTimeoutNeedsWait(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{deployP: ok("")}, "table")

	err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--timeout", "3s")
	if exitCode(err) != 2 || len(r.calls) != 0 || !strings.Contains(err.Error(), "--timeout applies to --wait only") {
		t.Errorf("err = %v (exit %d), calls %v", err, exitCode(err), r.calls)
	}
}

func TestDeployWaitErrors(t *testing.T) {
	fakeClock(t)

	tc, r := newTC(t, nil, "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait", "--timeout", "0s"); exitCode(err) != 2 || len(r.calls) != 0 {
		t.Errorf("--timeout 0: %v", err)
	}

	tc, r = newTC(t, map[string][]reply{latestQ: {{status: 403, body: "no"}}}, "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err == nil || len(r.mutating()) != 0 {
		t.Errorf("unreadable events: %v, %v", err, r.mutating())
	}

	tc, _ = newTC(t, map[string][]reply{latestQ: ok(page()), deployP: {{status: 400, body: "no plan"}}}, "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err == nil || !strings.Contains(err.Error(), "published plan") {
		t.Errorf("400: %v", err)
	}

	tc, _ = newTC(t, map[string][]reply{
		latestQ: {{body: page()}, {body: page(publishEvent("e-1", "1", ""))}}, deployP: ok(""), apiGet: ok(`[`),
	}, "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err == nil {
		t.Error("bad API JSON: no error")
	}

	tc, _ = newTC(t, map[string][]reply{
		latestQ: {{body: page()}, {body: page(publishEvent("e-1", "1", ""))}}, deployP: ok(""), apiGet: {{status: 500}},
	}, "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err == nil {
		t.Error("API read 500: no error")
	}

	tc, _ = newTC(t, map[string][]reply{latestQ: ok(`{"data":["x"]}`)}, "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err == nil {
		t.Error("bad event: no error")
	}

	tc, _ = newTC(t, map[string][]reply{
		latestQ: {{body: page()}, {body: page(publishEvent("e-1", "1", ""))}}, deployP: ok(""), apiGet: ok(`{"deploymentState":"DEPLOYED"}`),
	}, "xml")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait"); err == nil {
		t.Error("-o xml: no error")
	}
}

func TestDeployWithoutWaitIsUnchanged(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{deployP: ok("")}, "table")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1"); err != nil {
		t.Fatal(err)
	}

	// The only write is the deployment; the reads after it are the
	// best-effort gateway tag check (wp15 round 2), never a wait.
	if m := r.mutating(); len(m) != 1 || m[0] != deployP || r.count(latestQ) != 0 || !strings.Contains(tc.Out.String(), "deployment requested") {
		t.Errorf("calls %v, out %q", r.calls, tc.Out.String())
	}
}
