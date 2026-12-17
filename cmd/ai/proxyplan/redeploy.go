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

package proxyplan

import (
	"net/http"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Deployment states of a proxy (AIM deployable general).
const (
	stateDeployed     = "DEPLOYED"
	stateNeedRedeploy = "NEED_REDEPLOY"
)

// deployLabel is the deployment label of a 'plan publish --deploy'.
const deployLabel = "gctl ai plan publish"

// redeploy is the deploy decision of a plan publish: on 4.14.3 publishing a
// plan leaves a DEPLOYED proxy NEED_REDEPLOY (spikes.md WP11-R2S1), so the
// gateway serves the plan only after a deploy. --deploy deploys afterwards,
// but only when the proxy was DEPLOYED before (SEC-06: a deploy publishes
// every pending change, not only this one).
type redeploy struct {
	f      *factory.Factory
	t      gamma.ProxyType
	apiID  string
	before string
	// deploy is set when the run deploys after the publish.
	deploy bool
	// asked is the --deploy flag.
	asked bool
}

func newRedeploy(f *factory.Factory, p *proxyPlans, asked bool) (*redeploy, error) {
	before, err := f.AI().DeploymentState(p.apiID)
	if err != nil {
		return nil, err
	}

	return &redeploy{f: f, t: p.t, apiID: p.apiID, before: before, asked: asked,
		deploy: asked && before == stateDeployed}, nil
}

// deployCommand is the gctl leaf that deploys this proxy.
func (r *redeploy) deployCommand() string {
	return "gctl ai " + strings.TrimSuffix(r.t.Collection(), "ies") + "y deploy " + r.apiID
}

func (r *redeploy) items() []aicmd.PlanItem {
	if !r.deploy {
		return nil
	}

	return []aicmd.PlanItem{{
		Action: "deploy", Method: http.MethodPost, Path: aiop.P(aiop.V2, "apis", r.apiID, "deployments"), Kind: "Deployable",
		ID: r.apiID, Description: "deploy the proxy when the publish leaves it NEED_REDEPLOY, so the gateway serves the plan",
	}}
}

func (r *redeploy) notes() []string {
	notes := []string{"deploymentState before the publish: " + r.before}

	switch {
	case r.deploy:
		notes = append(notes, "the proxy is deployed after the publish (it had no other pending change)")
	case r.asked:
		notes = append(notes, "not deployed afterwards: the proxy was "+r.before+" before the publish, and a deploy would "+
			"also publish the earlier pending change; review it, then run '"+r.deployCommand()+"'")
	case r.before == stateDeployed:
		notes = append(notes, "the publish leaves the proxy NEED_REDEPLOY: the gateway serves the plan only after a deploy "+
			"(--deploy, or '"+r.deployCommand()+"')")
	}

	return notes
}

// after reads the state once the plan is published, deploys when planned and
// returns the observed state. A planned deploy that does not end DEPLOYED is
// a read-back mismatch (exit 6).
func (r *redeploy) after() (string, error) {
	state, err := r.f.AI().DeploymentState(r.apiID)
	if err != nil {
		return "", err
	}

	if r.deploy && state != stateDeployed {
		if _, err = r.f.AI().DeployAPI(r.apiID, deployLabel); err != nil {
			return "", err
		}

		if state, err = r.f.AI().DeploymentState(r.apiID); err != nil {
			return "", err
		}

		if state != stateDeployed {
			return "", aiop.Mismatch("deploymentState", stateDeployed, state)
		}
	}

	r.warn(state)

	return state, nil
}

// warn tells a human on stderr that the gateway does not serve the plan yet.
func (r *redeploy) warn(state string) {
	if state == stateNeedRedeploy {
		aicmd.NewPrinter(r.f).Warn("the proxy is NEED_REDEPLOY: the gateway serves the plan only after '%s'", r.deployCommand())
	}
}
