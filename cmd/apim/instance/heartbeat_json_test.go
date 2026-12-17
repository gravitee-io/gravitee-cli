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

package instance

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"gravitee.io/gctl/internal/testutil"
)

// FB-44: -o json carries heartbeatAgeSeconds and stale per instance; the
// server's last_heartbeat_at is kept.
func TestListJSONHeartbeatFields(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	old := instanceNow
	instanceNow = func() time.Time { return now }

	t.Cleanup(func() { instanceNow = old })

	fresh := fmt.Sprintf(`{"id":"gw-f","state":"STARTED","last_heartbeat_at":%d}`, now.Add(-3*time.Second).UnixMilli())
	late := fmt.Sprintf(`{"id":"gw-l","state":"STARTED","last_heartbeat_at":%d}`, now.Add(-45*time.Second).UnixMilli())
	stopped := `{"id":"gw-s","state":"STOPPED"}`

	for _, args := range [][]string{{"list", "--include-stopped", "-o", "json"}, {"list", "--include-stopped", "--all", "-o", "json"}} {
		tc, _ := fake(t, map[string]func() ([]byte, error){
			base + "?includeStopped=true&page=0&size=10": body(pageOf(0, 3, fresh, late, stopped)),
		})
		tc.Factory.OutputFormat = "json"

		if err := testutil.Execute(NewInstanceCmd(tc.Factory), args...); err != nil {
			t.Fatal(err)
		}

		var items []map[string]any

		var env struct {
			Data []map[string]any `json:"data"`
		}

		if json.Unmarshal(tc.Out.Bytes(), &env) == nil && env.Data != nil {
			items = env.Data
		} else if err := json.Unmarshal(tc.Out.Bytes(), &items); err != nil {
			t.Fatalf("%v: %s", args, tc.Out.String())
		}

		if len(items) != 3 || items[0]["heartbeatAgeSeconds"] != float64(3) || items[0]["stale"] != false ||
			items[1]["heartbeatAgeSeconds"] != float64(45) || items[1]["stale"] != true ||
			items[2]["stale"] != false || items[2]["heartbeatAgeSeconds"] != nil || items[0]["last_heartbeat_at"] == nil {
			t.Fatalf("%v: items = %v", args, items)
		}
	}
}

// An item that is not an object is kept as sent.
func TestWithHeartbeatKeepsNonObjects(t *testing.T) {
	o := &listOptions{staleAfter: time.Minute}

	out := o.withHeartbeat([]json.RawMessage{json.RawMessage(`"x"`), json.RawMessage(`null`)})
	if string(out[0]) != `"x"` || string(out[1]) != `null` {
		t.Fatalf("out = %s %s", out[0], out[1])
	}
}
