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
	"fmt"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/testutil"
)

const instancesQ = "GET /management/organizations/DEFAULT/environments/DEFAULT/instances?includeStopped=false&page=0&size=100"

// deployedAt is the createdAt of publishEvent("e-2", "2", ...).
var deployedAt = time.Date(2026, 12, 1, 10, 2, 0, 0, time.UTC)

// gwPage is an instance page with one gateway tagged aws whose heartbeat
// is deployedAt + after.
func gwPage(after time.Duration) string {
	return fmt.Sprintf(`{"content":[{"id":"g1","hostname":"gw-a","state":"STARTED","tags":["aws"],"last_heartbeat_at":%d}],"totalElements":1}`,
		deployedAt.Add(after).UnixMilli())
}

// gatewayClock starts the fake clock at the deployment time.
func gatewayClock(t *testing.T) {
	t.Helper()

	now := deployedAt
	oldNow, oldSleep := deployNow, deploySleep

	deployNow = func() time.Time { return now }
	deploySleep = func(d time.Duration) { now = now.Add(d) }

	t.Cleanup(func() { deployNow, deploySleep = oldNow, oldSleep })
}

func gatewayRoutes(apiTags string, instances ...string) map[string][]reply {
	inst := []reply{{body: gwPage(0)}} // read by the post-deploy tag warning
	for _, b := range instances {
		inst = append(inst, reply{body: b})
	}

	return map[string][]reply{
		latestQ:    {{body: page(publishEvent("e-1", "1", ""))}, {body: page(publishEvent("e-2", "2", ""))}},
		deployP:    ok(""),
		apiGet:     ok(`{"id":"api-1","deploymentState":"DEPLOYED","tags":[` + apiTags + `]}`),
		instancesQ: inst,
	}
}

func syncOf(t *testing.T, out []byte) map[string]any {
	t.Helper()

	var d map[string]any
	if err := json.Unmarshal(out, &d); err != nil {
		t.Fatalf("out %s", out)
	}

	s, _ := d["gatewaySync"].(map[string]any)

	return s
}

// --wait-gateways polls the heartbeats until the gateway that
// deploys the API reports one 10 s (two sync cycles) after the deployment.
func TestDeployWaitGatewaysConfirmsOnceTheHeartbeatPassesTheMargin(t *testing.T) {
	gatewayClock(t)

	tc, r := newTC(t, gatewayRoutes(`"aws"`, gwPage(4*time.Second), gwPage(11*time.Second)), "json")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait-gateways"); err != nil {
		t.Fatal(err)
	}

	s := syncOf(t, tc.Out.Bytes())
	gws, _ := s["gateways"].([]any)

	if len(gws) != 1 {
		t.Fatalf("gatewaySync = %v", s)
	}

	first, _ := gws[0].(map[string]any)
	if s["confirmed"] != true || first["status"] != "synced" || s["deployedAt"] != "2026-12-01T10:02:00Z" {
		t.Fatalf("gatewaySync = %v", s)
	}

	if r.count(instancesQ) != 3 || strings.Contains(stderrOf(tc), "not confirmed") {
		t.Fatalf("instance reads %d, stderr %q", r.count(instancesQ), stderrOf(tc))
	}
}

func TestDeployWaitGatewaysUnconfirmedIsAHintNotAFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		apiTags, inst, want string
		args                []string
	}{
		"no gateway deploys it": {`"onprem"`, gwPage(time.Hour), "no running gateway deploys this API (its sharding tags are [onprem])", nil},
		"stale heartbeat":       {`"aws"`, gwPage(-time.Hour), "have a stale heartbeat", nil},
		"timeout":               {`"aws"`, gwPage(0), "showed no heartbeat 10s after the deployment within", []string{"--timeout", "5s"}},
		"custom margin":         {`"aws"`, gwPage(0), "showed no heartbeat 1m0s after", []string{"--timeout", "3s", "--sync-margin", "1m"}},
	} {
		t.Run(name, func(t *testing.T) {
			gatewayClock(t)

			c, _ := newTC(t, gatewayRoutes(tc.apiTags, tc.inst), "json")

			err := testutil.Execute(newDeployCmd(c.Factory), append([]string{"api-1", "--wait-gateways"}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}

			s := syncOf(t, c.Out.Bytes())
			if s["confirmed"] != false || !strings.Contains(fmt.Sprint(s["reason"]), tc.want) {
				t.Fatalf("gatewaySync = %v", s)
			}

			if e := stderrOf(c); !strings.Contains(e, "Hint: gateway pickup of API 'api-1' not confirmed") || !strings.Contains(e, tc.want) {
				t.Fatalf("stderr = %q", e)
			}
		})
	}
}

func TestDeployWaitGatewaysTableAndUnreadableInstances(t *testing.T) {
	gatewayClock(t)

	tc, _ := newTC(t, gatewayRoutes(`"aws"`, gwPage(12*time.Second)), "table")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait-gateways"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(tc.Out.String(), "Gateways synced: 1 gateway(s)") {
		t.Fatalf("table = %q", tc.Out.String())
	}

	routes := gatewayRoutes(`"aws"`)
	routes[instancesQ] = []reply{{status: 500, body: "boom"}}

	tc, _ = newTC(t, routes, "json")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait-gateways"); err != nil {
		t.Fatal(err)
	}

	if s := syncOf(t, tc.Out.Bytes()); s["confirmed"] != false || !strings.Contains(fmt.Sprint(s["reason"]), "could not be read") {
		t.Fatalf("gatewaySync = %v", s)
	}
}

func TestDeployWaitGatewaysFlagRules(t *testing.T) {
	tc, r := newTC(t, nil, "json")

	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--sync-margin", "5s"); exitCode(err) != 2 || len(r.calls) != 0 {
		t.Fatalf("--sync-margin without --wait-gateways: exit %d, calls %v", exitCode(err), r.calls)
	}

	// --wait-gateways implies --wait, so --timeout is accepted with it.
	gatewayClock(t)

	tc, _ = newTC(t, gatewayRoutes(`"aws"`, gwPage(time.Minute)), "json")
	if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1", "--wait-gateways", "--timeout", "30s"); err != nil {
		t.Fatal(err)
	}
}
