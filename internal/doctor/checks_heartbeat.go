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
	"fmt"
	"time"

	"gravitee.io/gctl/internal/client"
)

// HeartbeatMaxAge is the oldest heartbeat AI-GW-001 accepts from a running
// gateway: gateways send one every 5 seconds by default (gravitee.yml
// services.heartbeat.delay); a minute absorbs a slow beat and clock skew.
const HeartbeatMaxAge = time.Minute

func init() {
	register(Check{
		ID: "AI-GW-001", Severity: SeverityWarning, Title: "Gateways send heartbeats",
		Description: "Every gateway instance the management API lists as running (GET {V1ENV}/instances) sent a " +
			"heartbeat in the last minute, and none is in state UNKNOWN (heartbeat lost). A gateway that stopped " +
			"beating may have lost its repository (MongoDB) and serve a stale configuration. APIM does not expose " +
			"sync lag or reporter errors, so this is the closest health signal.",
		Run: checkHeartbeats,
	})
}

// heartbeatInstance is the part of a v1 gateway instance AI-GW-001 reads.
type heartbeatInstance struct {
	ID            string `json:"id"`
	Hostname      string `json:"hostname"`
	State         string `json:"state"`
	LastHeartbeat int64  `json:"last_heartbeat_at"`
}

func checkHeartbeats(e *Env) []Finding {
	c, _ := Lookup("AI-GW-001")

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read gateway instances")}
	}

	data, err := e.ext.DoctorGatewayInstances()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	var page struct {
		Content []heartbeatInstance `json:"content"`
	}

	if err := json.Unmarshal(data, &page); err != nil {
		return []Finding{skip(c, "the gateway instances could not be parsed")}
	}

	now := e.opts.Now()

	var (
		out     []Finding
		running int
	)

	for _, i := range page.Content {
		if i.State != "STARTED" && i.State != "UNKNOWN" {
			continue
		}

		running++

		age := now.Sub(time.UnixMilli(i.LastHeartbeat))
		if i.State == "STARTED" && age <= HeartbeatMaxAge {
			continue
		}

		res := &Resource{Kind: "Gateway"}
		if client.ValidatePrintableID(i.ID) == nil {
			res.ID = i.ID
		}

		msg := fmt.Sprintf("the gateway has not sent a heartbeat for %s (state %s): it may have lost its repository "+
			"and serve a stale configuration", age.Round(time.Second), i.State)

		out = append(out, fail(c, c.Severity, msg, res,
			map[string]any{"gateway.heartbeatFresh": false, "gateway.heartbeatAgeSeconds": int(age.Seconds())},
			nil, []string{"gctl", "apim", "instance", "list", "--include-stopped"}))
	}

	if running == 0 {
		return []Finding{fail(c, c.Severity, "no gateway instance is running: nothing serves traffic", nil,
			map[string]any{"gateways.running": 0}, nil, []string{"gctl", "apim", "instance", "list", "--include-stopped"})}
	}

	if len(out) == 0 {
		return []Finding{pass(c, plural(running, "running gateway", "running gateways")+" sent a heartbeat in the last minute")}
	}

	return out
}
