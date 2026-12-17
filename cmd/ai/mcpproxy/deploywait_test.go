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

package mcpproxy

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

var deployAt = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

func fakeSyncClock(t *testing.T) {
	t.Helper()

	now := deployAt
	old := syncClock
	syncClock = apim.SyncWait{Now: func() time.Time { return now }, Sleep: func(d time.Duration) { now = now.Add(d) }}

	t.Cleanup(func() { syncClock = old })
}

func deployServer(heartbeats ...time.Duration) *mcpclitest.Server {
	pages := []string{}
	for _, hb := range heartbeats {
		pages = append(pages, fmt.Sprintf(`{"content":[{"id":"g1","hostname":"gw-a","tags":[],"last_heartbeat_at":%d}],"totalElements":1}`,
			deployAt.Add(hb).UnixMilli()))
	}

	return newServer().
		On("GET", aimP+"/deployable/p1/general", general("NEED_REDEPLOY"), general("DEPLOYED")).
		On("POST", v2P+"/apis/p1/deployments", ``).
		On("GET", "/management/v2/environments/DEFAULT/apis/p1/events", `{"data":[{"id":"e1","createdAt":"2026-12-16T09:00:00Z"}]}`).
		On("GET", "/management/v2/environments/DEFAULT/apis/p1", `{"id":"p1","tags":[]}`).
		On("GET", instR, pages...)
}

// Deploy --wait-gateways reports the gateway sync in the result.
func TestDeployWaitGateways(t *testing.T) {
	fakeSyncClock(t)

	s := deployServer(2*time.Second, 12*time.Second)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "deploy", "p1", "--wait-gateways"); err != nil {
		t.Fatal(err)
	}

	a := mcpclitest.Action(t, e)
	sync, _ := a["gatewaySync"].(map[string]any)

	if sync["confirmed"] != true || a["deploymentState"] != "DEPLOYED" || strings.Contains(e.Err.String(), "Hint") {
		t.Fatalf("action %v, stderr %q", a, e.Err.String())
	}

	fakeSyncClock(t)

	s = deployServer(0)
	e = s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "deploy", "p1", "--wait-gateways", "--timeout", "4s"); err != nil {
		t.Fatal(err)
	}

	a = mcpclitest.Action(t, e)
	if sync, _ = a["gatewaySync"].(map[string]any); sync["confirmed"] != false ||
		!strings.Contains(e.Err.String(), "Hint: gateway pickup of API 'p1' not confirmed") {
		t.Fatalf("action %v, stderr %q", a, e.Err.String())
	}

	// Without --wait-gateways nothing is read after the deploy.
	s = deployServer(0)
	if err := s.Factory("json").Run(NewMCPProxyCmd, "deploy", "p1"); err != nil || strings.Contains(strings.Join(s.Calls(), " "), "instances") {
		t.Fatalf("err %v, calls %v", err, s.Calls())
	}
}

func TestDeployWaitGatewaysFlagRules(t *testing.T) {
	for _, args := range [][]string{
		{"deploy", "p1", "--timeout", "5s"},
		{"deploy", "p1", "--sync-margin", "5s"},
		{"deploy", "p1", "--wait-gateways", "--timeout", "0s"},
	} {
		s := deployServer(0)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v", args, code, s.Calls())
		}
	}

	// An API never deployed: not confirmed, said why.
	fakeSyncClock(t)

	s := deployServer(0).On("GET", "/management/v2/environments/DEFAULT/apis/p1/events", `{"data":[]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "deploy", "p1", "--wait-gateways"); err != nil || !strings.Contains(e.Err.String(), "the API has no deployment") {
		t.Fatalf("err %v, stderr %q", err, e.Err.String())
	}

	s = deployServer(0).Fail("GET", "/management/v2/environments/DEFAULT/apis/p1/events", 500, `{}`)
	e = s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "deploy", "p1", "--wait-gateways"); err != nil || !strings.Contains(e.Err.String(), "the deployments could not be read") {
		t.Fatalf("err %v, stderr %q", err, e.Err.String())
	}
}
