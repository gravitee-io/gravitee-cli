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
	"strconv"
	"time"

	"gravitee.io/gctl/internal/gamma"
)

// SyncGrace is how old a deployment must be before AI-DEPLOY-003 expects
// every running gateway to have reported after it. Gateways sync and send a
// heartbeat every 5 seconds by default (gravitee.yml services.sync.delay and
// services.heartbeat.delay); the margin absorbs both and some clock skew.
const SyncGrace = time.Minute

// maxEventPages bounds the PUBLISH_API event pages one run reads.
const maxEventPages = 20

func init() {
	register(Check{
		ID: "AI-DEPLOY-003", Severity: SeverityWarning, Title: "Gateways reported after the latest deployment",
		Requires: []string{"aim"}, APIScoped: true,
		Description: "Every running gateway instance (GET {V1ENV}/instances) sent a heartbeat after the latest " +
			"deployment of each deployed AI API (PUBLISH_API events, GET {V1ENV}/platform/events). A gateway that has " +
			"not reported since may still serve an older revision. APIM does not expose the revision each gateway " +
			"runs, so this compares heartbeat and deployment times; deployments younger than one minute are not judged.",
		Run: checkGatewaysReported,
	})
}

// instance is the part of a v1 gateway instance the check reads.
type instance struct {
	State         string `json:"state"`
	LastHeartbeat int64  `json:"last_heartbeat_at"`
}

// publishEvent is the part of a v1 PUBLISH_API platform event the check reads.
type publishEvent struct {
	Properties map[string]any `json:"properties"`
	CreatedAt  int64          `json:"created_at"`
}

type eventPage struct {
	Content       []publishEvent `json:"content"`
	TotalElements int            `json:"totalElements"`
}

func checkGatewaysReported(e *Env) []Finding {
	c, _ := Lookup("AI-DEPLOY-003")

	apis, err := e.AIAPIs()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	states, errs, _ := e.States()
	firstAbort(errs)

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read gateway instances")}
	}

	running, err := runningGateways(e.ext)
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	if len(running) == 0 {
		return []Finding{fail(c, c.Severity, "no gateway instance is running (state STARTED): no deployment reaches traffic",
			nil, map[string]any{"gateways.running": 0}, nil, []string{"gctl", "apim", "instance", "list", "--include-stopped"})}
	}

	oldest := running[0].LastHeartbeat
	for _, i := range running {
		oldest = min(oldest, i.LastHeartbeat)
	}

	latest, err := latestDeployments(e.ext, oldest, e.opts.Now().UnixMilli())
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	out, checked := staleDeployments(e, c, apis, states, errs, running, latest)

	if len(out) == 0 {
		return []Finding{pass(c, fmt.Sprintf("%s reported after the latest deployment of every deployed AI API (%s checked)",
			plural(len(running), "running gateway", "running gateways"), plural(checked, "API", "APIs")))}
	}

	return out
}

// staleDeployments returns one finding per deployed AI API whose latest
// deployment (older than SyncGrace) is newer than the last heartbeat of a
// running gateway, and the number of deployed APIs checked.
func staleDeployments(e *Env, c Check, apis []API, states map[string]string, errs map[string]error,
	running []instance, latest map[string]publishEvent,
) ([]Finding, int) {
	var out []Finding

	checked := 0
	now := e.opts.Now()

	for _, a := range apis {
		if e.Gone(a.ID) || errs[a.ID] != nil || states[a.ID] != Deployed {
			continue // AI-DEPLOY-001 reports undeployed and unreadable APIs
		}

		checked++

		ev, ok := latest[a.ID]
		if !ok || now.Sub(time.UnixMilli(ev.CreatedAt)) < SyncGrace {
			continue
		}

		stale := 0

		for _, i := range running {
			if i.LastHeartbeat < ev.CreatedAt {
				stale++
			}
		}

		if stale > 0 {
			out = append(out, fail(c, c.Severity, fmt.Sprintf("%s not reported since deployment #%s of this API: "+
				"they may still serve an older revision", plural(stale, "running gateway has", "running gateways have"),
				deploymentNumber(ev)),
				apiResource(a), map[string]any{"gateways.reportedSinceDeployment": false, "gateways.stale": stale},
				[]string{"gctl", "apim", "instance", "list"},
				[]string{"gctl", "apim", "api", "deployments", "{id}"}, a.ID))
		}
	}

	return out, checked
}

// runningGateways returns the STARTED instances of the first instance page.
func runningGateways(ext gamma.DiscoveryExt) ([]instance, error) {
	data, err := ext.DoctorGatewayInstances()
	if err != nil {
		return nil, err
	}

	var page struct {
		Content []instance `json:"content"`
	}

	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("failed to parse the gateway instances: %w", err)
	}

	var out []instance

	for _, i := range page.Content {
		if i.State == "STARTED" {
			out = append(out, i)
		}
	}

	return out, nil
}

// latestDeployments returns, per API id, its newest PUBLISH_API event
// created between from and to (at most maxEventPages pages).
func latestDeployments(ext gamma.DiscoveryExt, from, to int64) (map[string]publishEvent, error) {
	out := map[string]publishEvent{}

	for page := range maxEventPages {
		data, err := ext.DoctorPublishEvents(from, to, page)
		if err != nil {
			return nil, err
		}

		var p eventPage
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("failed to parse the deployment events: %w", err)
		}

		for _, ev := range p.Content {
			id, _ := ev.Properties["api_id"].(string)
			if cur, ok := out[id]; id != "" && (!ok || ev.CreatedAt > cur.CreatedAt) {
				out[id] = ev
			}
		}

		if len(p.Content) == 0 || (page+1)*gamma.DoctorEventPageSize >= p.TotalElements {
			break
		}
	}

	return out, nil
}

// deploymentNumber is the event's deployment number, digits only.
func deploymentNumber(ev publishEvent) string {
	s, _ := ev.Properties["deployment_number"].(string)

	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return "?"
	}

	return strconv.Itoa(n)
}
