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

package status

import (
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

const apis = `{"data":[` +
	`{"id":"m1","name":"zeta","type":"MCP_PROXY","state":"STARTED","lifecycleState":"PUBLISHED"},` +
	`{"id":"l1","name":"alpha","type":"LLM_PROXY","state":"STARTED"},` +
	`{"id":"h1","name":"http","type":"PROXY","state":"STARTED"},` +
	`{"id":"a1","name":"beta","type":"A2A_PROXY","state":"STOPPED"}],` +
	`"pagination":{"page":1,"perPage":100,"totalCount":4}}`

func server() *kit.Server {
	return kit.NewServer().
		On("GET", kit.V2+"/apis", kit.OK(apis)).
		On("GET", kit.AIM+"/deployable/m1/general", kit.OK(`{"deploymentState":"NEED_REDEPLOY"}`)).
		On("GET", kit.AIM+"/deployable/l1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`)).
		On("GET", kit.AIM+"/deployable/a1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`))
}

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewCommands(e.F)[0] }
}

func ids(t *testing.T, e *kit.Env) []string {
	t.Helper()

	var out []string

	data, _ := e.JSON(t)["data"].([]any)
	for _, d := range data {
		m, _ := d.(map[string]any)
		out = append(out, fmt.Sprint(m["id"], ":", m["deploymentState"]))
	}

	return out
}

// The join keeps AI types only (client-side filter), sorted by name.
func TestStatusJoinsDeploymentStates(t *testing.T) {
	e, root := newEnv(server())

	if code := e.Run(t, root()); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := strings.Join(ids(t, e), ","); got != "l1:DEPLOYED,a1:DEPLOYED,m1:NEED_REDEPLOY" {
		t.Fatalf("items = %s", got)
	}

	if e.Count("GET", kit.AIM+"/deployable/h1/general") != 0 {
		t.Fatal("a non-AI API was looked up")
	}
}

// Mutant guard: --not-deployed keeps exactly the APIs that are not DEPLOYED.
func TestNotDeployedAndExitCode(t *testing.T) {
	e, root := newEnv(server())

	if code := e.Run(t, root(), "--not-deployed"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := strings.Join(ids(t, e), ","); got != "m1:NEED_REDEPLOY" {
		t.Fatalf("items = %s", got)
	}

	e2, root2 := newEnv(server())
	if code := e2.Run(t, root2(), "--not-deployed", "--exit-code"); code != 10 {
		t.Fatalf("--exit-code with an undeployed API: exit = %d, want 10", code)
	}

	e3, root3 := newEnv(server())
	if code := e3.Run(t, root3(), "--type", "llm", "--exit-code"); code != 0 {
		t.Fatalf("--exit-code with every listed API deployed: exit = %d, want 0", code)
	}
}

func TestTypeFilter(t *testing.T) {
	e, root := newEnv(server())

	if code := e.Run(t, root(), "--type", "mcp", "--type", "a2a"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := strings.Join(ids(t, e), ","); got != "a1:DEPLOYED,m1:NEED_REDEPLOY" {
		t.Fatalf("items = %s", got)
	}

	e2, root2 := newEnv(server())
	if code := e2.Run(t, root2(), "--type", "http"); code != 2 || len(e2.Calls()) != 0 {
		t.Fatalf("bad type: exit %d calls %v", code, e2.Calls())
	}
}

func TestDeployableErrorFailsTheCommand(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.V2+"/apis", kit.OK(apis)).
		On("GET", kit.AIM+"/deployable/m1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`)).
		On("GET", kit.AIM+"/deployable/l1/general", kit.Status(500, `{"message":"boom"}`)).
		On("GET", kit.AIM+"/deployable/a1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root()); code != 9 {
		t.Fatalf("exit = %d, want 9", code)
	}
}

// Concurrency 4 under -race: many APIs, every state read exactly once.
func TestConcurrentStateReads(t *testing.T) {
	var b strings.Builder

	srv := kit.NewServer()
	b.WriteString(`{"data":[`)

	for i := range 40 {
		if i > 0 {
			b.WriteString(",")
		}

		fmt.Fprintf(&b, `{"id":"x%02d","name":"n%02d","type":"MCP_PROXY"}`, i, i)
		srv.On("GET", fmt.Sprintf("%s/deployable/x%02d/general", kit.AIM, i), kit.OK(`{"deploymentState":"DEPLOYED"}`))
	}

	b.WriteString(`],"pagination":{"page":1,"perPage":100,"totalCount":40}}`)
	srv.On("GET", kit.V2+"/apis", kit.OK(b.String()))

	e, root := newEnv(srv)
	if code := e.Run(t, root()); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if n := len(ids(t, e)); n != 40 || len(e.Calls()) != 41 {
		t.Fatalf("items %d calls %d", n, len(e.Calls()))
	}
}

// V1-01: an API deleted between the v2 list and its deployable read (its
// general and its v2 detail both 404) is left out; the command still
// succeeds and --exit-code judges only the APIs that exist.
func TestAPIDeletedDuringListingIsDropped(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.V2+"/apis", kit.OK(apis)).
		On("GET", kit.AIM+"/deployable/m1/general", kit.Status(404, `{"message":"not found"}`)).
		On("GET", kit.V2+"/apis/m1", kit.Status(404, `{"message":"not found"}`)).
		On("GET", kit.AIM+"/deployable/l1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`)).
		On("GET", kit.AIM+"/deployable/a1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "--exit-code"); code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}

	if got := strings.Join(ids(t, e), ","); got != "l1:DEPLOYED,a1:DEPLOYED" {
		t.Fatalf("items = %s", got)
	}
}

// V1-01 control: a 404 on the deployable read of an API that still exists
// (its v2 detail answers) stays fatal: dropping it would hide an API.
func TestDeployable404OnAnExistingAPIStaysFatal(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.V2+"/apis", kit.OK(apis)).
		On("GET", kit.AIM+"/deployable/m1/general", kit.Status(404, `{"message":"not found"}`)).
		On("GET", kit.V2+"/apis/m1", kit.OK(`{"id":"m1","type":"MCP_PROXY"}`)).
		On("GET", kit.AIM+"/deployable/l1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`)).
		On("GET", kit.AIM+"/deployable/a1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root()); code != 5 {
		t.Fatalf("exit = %d, want 5", code)
	}
}
