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

package doctor

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// stack serves every doctor read over the real gamma service; undeployed
// makes api1 NEED_REDEPLOY.
func stack(undeployed bool) *kit.Server {
	state := "DEPLOYED"
	if undeployed {
		state = "NEED_REDEPLOY"
	}

	return kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(`[{"id":"apim","version":"4.14.3"},{"id":"aim","version":"6.0.0"},{"id":"authz","version":"3.25.3"},{"id":"edge","version":"3.0.1"}]`)).
		On("GET", "/management/organizations/DEFAULT/user", kit.OK(`{"id":"u"}`)).
		On("GET", kit.V2+"/apis", kit.OK(`{"data":[{"id":"api1","name":"one","type":"MCP_PROXY"}],"pagination":{"totalCount":1,"perPage":100}}`)).
		On("GET", kit.AIM+"/deployable/api1/general", kit.OK(`{"deploymentState":"`+state+`"}`)).
		On("GET", kit.V2+"/apis/api1", kit.OK(`{"id":"api1","flows":[]}`)).
		On("GET", kit.AIM+"/mcp-proxies/api1", kit.OK(`{"fgaEnabled":false}`)).
		On("GET", kit.Gamma+"/modules/authz/pdps", kit.OK(`[{"id":"p","status":"PUBLISHED"}]`)).
		On("GET", kit.Gamma+"/modules/authz/policies", kit.OK(`{"data":[],"total":0}`)).
		On("GET", kit.Gamma+"/modules/authz/users/sync", kit.OK(`{"status":"SUCCESS","completedAt":"2999-01-01T00:00:00Z"}`)).
		On("GET", kit.AIM+"/llm-proxies", kit.OK(`{"content":[],"totalElements":0}`)).
		On("GET", kit.Edge+"/configuration/validation", kit.OK(`{"apps":[]}`)).
		On("GET", kit.Edge+"/daemon-authentication", kit.OK(`{"methods":{"keyless":false}}`)).
		On("GET", v1env+"/instances", kit.OK(`{"content":[{"id":"gw","state":"STARTED","last_heartbeat_at":4102444800000}],"totalElements":1}`)).
		On("GET", v1env+"/platform/events", kit.OK(`{"content":[{"properties":{"api_id":"api1","deployment_number":"1"},"created_at":1}],"totalElements":1}`))
}

const v1env = "/management/organizations/DEFAULT/environments/DEFAULT"

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewCommands(e.F)[0] }
}

func TestDoctorPassesAndPrintsTheReport(t *testing.T) {
	e, root := newEnv(stack(false))

	if code := e.Run(t, root()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	r := e.JSON(t)
	checks, _ := r["checks"].([]any)
	if r["kind"] != "DoctorReport" || len(checks) != 17 {
		t.Fatalf("report = %s", e.Out.String())
	}

	for _, c := range checks {
		if m, _ := c.(map[string]any); m["id"] == "AI-DEPLOY-003" && m["status"] != "pass" {
			t.Fatalf("AI-DEPLOY-003 = %v, want pass", m)
		}
	}

	if e.Count("GET", kit.Gamma+"/modules") != 1 {
		t.Fatalf("modules read %d times, want once", e.Count("GET", kit.Gamma+"/modules"))
	}

	for _, c := range e.Rec.Calls() {
		if c.Mutating() {
			t.Fatalf("doctor made a mutating call: %s", c)
		}
	}
}

// Mutant guard: an error-severity failure exits 10, after printing.
func TestDoctorErrorFailureExits10(t *testing.T) {
	e, root := newEnv(stack(true))

	if code := e.Run(t, root()); code != 10 {
		t.Fatalf("exit = %d, want 10", code)
	}

	var r struct {
		Checks []struct {
			ID          string `json:"id"`
			Status      string `json:"status"`
			Remediation string `json:"remediation"`
		} `json:"checks"`
	}

	if err := json.Unmarshal(e.Out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}

	for _, c := range r.Checks {
		if c.Status == "fail" && c.Remediation == "" {
			t.Fatalf("%s fails without a remediation", c.ID)
		}
	}
}

func TestDoctorTableAndFilters(t *testing.T) {
	e, root := newEnv(stack(true))
	e.F.OutputFormat = "table"

	if code := e.Run(t, root(), "--check", "AI-DEPLOY-001"); code != 10 {
		t.Fatalf("exit = %d", code)
	}

	out := e.Out.String()
	if !strings.Contains(out, "FAIL   error    AI-DEPLOY-001") || !strings.Contains(out, "remediation: gctl ai mcp-proxy deploy api1") {
		t.Fatalf("table = %q", out)
	}

	e2, root2 := newEnv(stack(true))
	if code := e2.Run(t, root2(), "--skip", "AI-DEPLOY-001,AI-DEPLOY-002"); code != 0 {
		t.Fatalf("--skip exit = %d", code)
	}
}

func TestDoctorUsageErrorsMakeNoCall(t *testing.T) {
	for _, args := range [][]string{{"--check", "AI-NOPE"}, {"--api", "a/b"}, {"extra"}} {
		e, root := newEnv(stack(false))
		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}

	e, root := newEnv(stack(false))
	e.F.OutputFormat = "id"

	if code := e.Run(t, root()); code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("-o id: exit %d calls %v", code, e.Calls())
	}
}

func TestListChecksMakesNoCall(t *testing.T) {
	e, root := newEnv(kit.NewServer())

	if code := e.Run(t, root(), "--list-checks"); code != 0 || len(e.Calls()) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	checks, _ := e.JSON(t)["checks"].([]any)
	if len(checks) != 17 {
		t.Fatalf("%d checks listed", len(checks))
	}
}

// Management API down (every read 503): AI-CONN-001 runs anyway and fails,
// the other checks skip, the report is printed and the run exits 9
// (retryable), not 0 with everything skipped.
func TestDoctorServerDownExits9(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.Status(503, `{"message":"unavailable"}`)).
		On("GET", "/management/organizations/DEFAULT/user", kit.Status(503, `{"message":"unavailable"}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root()); code != 9 {
		t.Fatalf("exit = %d, want 9: %s", code, e.Err.String())
	}

	r := e.JSON(t)
	checks, _ := r["checks"].([]any)

	for _, c := range checks {
		m, _ := c.(map[string]any)

		want := "skip"
		if m["id"] == "AI-CONN-001" {
			want = "fail"
		}

		if m["status"] != want {
			t.Fatalf("%v = %v, want %s", m["id"], m["status"], want)
		}
	}

	if !strings.Contains(e.Err.String(), "TRANSIENT") {
		t.Fatalf("stderr %s", e.Err.String())
	}
}

func TestDoctorUnauthorizedExits3(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(`[{"id":"aim","version":"6.0.0"}]`)).
		On("GET", "/management/organizations/DEFAULT/user", kit.Status(401, ""))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "--check", "AI-CONN-001"); code != 3 {
		t.Fatalf("exit = %d, want 3", code)
	}
}
