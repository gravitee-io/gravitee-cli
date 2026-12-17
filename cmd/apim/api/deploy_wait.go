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
	"strconv"
	"time"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const (
	defaultDeployTimeout = 60 * time.Second
	deployPollInterval   = time.Second
)

// Seams for tests.
var (
	deployNow   = time.Now
	deploySleep = time.Sleep
)

type waitOptions struct {
	enabled  bool
	gateways bool
	timeout  time.Duration
	margin   time.Duration
}

// deployment is what --wait reports.
type deployment struct {
	ID              string `json:"id"`
	Status          string `json:"status"`
	EventID         string `json:"eventId"`
	DeploymentNum   int    `json:"deploymentNumber"`
	DeploymentLabel string `json:"deploymentLabel,omitempty"`
	DeployedAt      string `json:"deployedAt"`
	DeploymentState string `json:"deploymentState"`
	// GatewaySync is set by --wait-gateways.
	GatewaySync *apim.SyncReport `json:"gatewaySync,omitempty"`
}

// runDeployWait reads the latest deployment number, requests the deploy,
// then polls until a higher number exists and the API reads DEPLOYED.
func runDeployWait(f *factory.Factory, apiID, label string, w waitOptions) error {
	if w.timeout <= 0 {
		return clierr.Usage("--timeout must be positive")
	}

	beforeNum, beforeEv, err := latestDeployment(f, apiID)
	if err != nil {
		return err
	}

	if err := requestDeploy(f, apiID, label); err != nil {
		return err
	}

	deadline := deployNow().Add(w.timeout)

	for {
		d, ok, err := deployedAfter(f, apiID, beforeNum, cmdutil.StringField(beforeEv, "id"))
		if err != nil {
			return err
		}

		if ok {
			if w.gateways {
				d.GatewaySync = waitGateways(f, d, deadline, w.margin)
			}

			return printDeployment(f, d)
		}

		if !deployNow().Before(deadline) {
			// Not retryable (review V15-3): the deploy was sent, and a blind
			// retry records a second deployment.
			return clierr.Transient("API %q: no new deployment reported within %s", apiID, w.timeout).
				WithRetryable(false).
				WithHint("the deployment may still have been recorded: do not retry the deploy; check 'gctl apim api deployments " +
					apiID + "' and deploy again only if no new deployment is listed")
		}

		deploySleep(deployPollInterval)
	}
}

// deployedAfter reports the newest deployment once it is newer than the one
// read before the deploy (a higher number, or another event when the server
// writes no numbers) and the API reads DEPLOYED.
func deployedAfter(f *factory.Factory, apiID string, beforeNum int, beforeID string) (deployment, bool, error) {
	num, ev, err := latestDeployment(f, apiID)
	if err != nil || ev == nil {
		return deployment{}, false, err
	}

	if id := cmdutil.StringField(ev, "id"); num < beforeNum || (num == beforeNum && id == beforeID) {
		return deployment{}, false, nil
	}

	apiRaw, err := f.APIM().GetAPI(apiID)
	if err != nil {
		return deployment{}, false, err
	}

	var api struct {
		DeploymentState string `json:"deploymentState"`
	}

	if err := json.Unmarshal(apiRaw, &api); err != nil {
		return deployment{}, false, fmt.Errorf("failed to parse response: %w", err)
	}

	if api.DeploymentState != "DEPLOYED" {
		return deployment{}, false, nil
	}

	return deployment{
		ID: apiID, Status: "deployed", EventID: cmdutil.StringField(ev, "id"), DeploymentNum: num,
		DeploymentLabel: eventProperty(ev, "DEPLOYMENT_LABEL"), DeployedAt: cmdutil.TimestampField(ev, "createdAt"),
		DeploymentState: api.DeploymentState,
	}, true, nil
}

// latestDeployment returns the highest deployment number of the API and its
// event (the newest event when none carries a number); 0 and nil when the
// API was never deployed.
func latestDeployment(f *factory.Factory, apiID string) (int, map[string]any, error) {
	resp, err := f.APIM().ListAPIEvents(apiID, apim.ListEventsParams{
		Types: []string{apim.EventTypePublishAPI}, Page: 1, PerPage: 5,
	})
	if err != nil {
		return 0, nil, err
	}

	best, bestEv := 0, map[string]any(nil)

	for _, raw := range resp.Data {
		var ev map[string]any
		if err := json.Unmarshal(raw, &ev); err != nil {
			return 0, nil, fmt.Errorf("failed to parse event: %w", err)
		}

		n, _ := strconv.Atoi(eventProperty(ev, "DEPLOYMENT_NUMBER"))
		if bestEv == nil || n > best {
			best, bestEv = n, ev
		}
	}

	return best, bestEv, nil
}

// waitGateways waits, until the deadline, for the running gateways that
// deploy the API to show a heartbeat margin after the deployment.
func waitGateways(f *factory.Factory, d deployment, deadline time.Time, margin time.Duration) *apim.SyncReport {
	at, ok := apim.InstanceTime(d.DeployedAt)
	if !ok {
		at = deployNow()
	}

	rep := apim.SyncWait{Now: deployNow, Sleep: deploySleep, Timeout: deadline.Sub(deployNow()), Margin: margin}.
		Wait(f.APIM(), d.ID, at)

	return &rep
}

func printDeployment(f *factory.Factory, d deployment) error {
	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if d.GatewaySync != nil && !d.GatewaySync.Confirmed {
		p.PrintHint("%s", apim.SyncHint(*d.GatewaySync))
	}

	switch {
	case printer.IsStructured(p.Format):
		return p.PrintDetail(d)
	case p.Format == printer.FormatID:
		p.PrintMessage("%s", d.ID)

		return nil
	}

	label := ""
	if d.DeploymentLabel != "" {
		label = fmt.Sprintf(" (%q)", d.DeploymentLabel)
	}

	p.PrintMessage("API '%s' deployed: deployment #%d%s, event %s, at %s.", d.ID, d.DeploymentNum, label, d.EventID, d.DeployedAt)

	if d.GatewaySync != nil && d.GatewaySync.Confirmed {
		p.PrintMessage("Gateways synced: %d gateway(s) reported a heartbeat after the deployment.", len(d.GatewaySync.Gateways))
	}

	return nil
}
