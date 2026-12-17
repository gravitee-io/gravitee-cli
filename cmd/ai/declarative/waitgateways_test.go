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

package declarative

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

// Apply --wait-gateways reports the gateway sync of each API the
// run changed, with a stderr hint for one that cannot be confirmed.
func TestWaitGatewaysReportsEachChangedAPI(t *testing.T) {
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	now := at
	old := syncClock
	syncClock = apim.SyncWait{Now: func() time.Time { return now }, Sleep: func(d time.Duration) { now = now.Add(d) }}

	t.Cleanup(func() { syncClock = old })

	fc := &client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		switch {
		case strings.Contains(p, "/apis/a1/events"), strings.Contains(p, "/apis/a2/events"):
			return []byte(`{"data":[{"createdAt":"2026-12-16T09:00:00Z"}]}`), nil
		case strings.HasSuffix(p, "/apis/a1"):
			return []byte(`{"tags":["aws"]}`), nil
		case strings.HasSuffix(p, "/apis/a2"):
			return []byte(`{"tags":["edge"]}`), nil
		case strings.Contains(p, "/instances"):
			return []byte(fmt.Sprintf(`{"content":[{"id":"g","hostname":"gw","tags":["aws"],"last_heartbeat_at":%d}],"totalElements":1}`,
				at.Add(15*time.Second).UnixMilli())), nil
		}

		return nil, fmt.Errorf("unexpected %s", p)
	}}

	tc := testutil.NewFactory(fc)
	res := apply.NewResult("gctl ai apply", aicmd.Target{})
	res.Items = []*apply.Item{
		{Kind: "ApiV4Definition", ID: "a1", Action: apply.ActionUpdate, Status: apply.StatusApplied},
		{Kind: "McpProxy", ID: "a2", Action: apply.ActionCreate, Status: apply.StatusApplied},
		{Kind: "Application", ID: "app", Action: apply.ActionCreate, Status: apply.StatusApplied},
		{Kind: "ApiV4Definition", ID: "a3", Action: apply.ActionNoop, Status: apply.StatusUnchanged},
	}

	waitGateways(tc.Factory, res, &applyOpts{timeout: time.Minute, margin: 10 * time.Second})

	if len(res.GatewaySync) != 2 || res.GatewaySync[0].APIID != "a1" || !res.GatewaySync[0].Confirmed || res.GatewaySync[1].Confirmed {
		t.Fatalf("reports %+v", res.GatewaySync)
	}

	buf, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	errOut := buf.String()
	if !strings.Contains(errOut, "Hint: gateway pickup of API 'a2' not confirmed: no running gateway deploys this API") || strings.Contains(errOut, "'a1'") {
		t.Fatalf("stderr %q", errOut)
	}
}

func TestApplyWaitGatewaysFlags(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc})

	for _, args := range [][]string{
		{"apply", "-f", dir, "--timeout", "5s"},
		{"apply", "-f", dir, "--sync-margin", "5s"},
		{"apply", "-f", dir, "--wait-gateways", "--timeout", "0s"},
	} {
		if r := runCmd(t, newStore().client(), "json", nil, args...); r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
			t.Fatalf("%v: %v %v", args, r.err, r.mutating())
		}
	}

	// No API among the changes: nothing to wait for, no gatewaySync.
	r := runCmd(t, newStore().client(), "json", nil, "apply", "-f", dir, "--wait-gateways")
	if r.err != nil || strings.Contains(r.stdout(), "gatewaySync") {
		t.Fatalf("%v\n%s", r.err, r.stdout())
	}
}
