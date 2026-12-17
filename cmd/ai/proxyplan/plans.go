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
	"encoding/json"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Plan statuses.
const (
	statusStaging    = "STAGING"
	statusPublished  = "PUBLISHED"
	statusDeprecated = "DEPRECATED"
	statusClosed     = "CLOSED"
)

var columns = []aicmd.Column{
	aiop.Col("ID", "id"), aiop.Col("NAME", "name"), aiop.Col("STATUS", "status"),
	aiop.Col("SECURITY", "security.type"), aiop.Col("VALIDATION", "validation"), aiop.Col("ORDER", "order"),
}

// proxyPlans is the plan list of one proxy, read once.
type proxyPlans struct {
	t     gamma.ProxyType
	apiID string
	items []map[string]any
	raw   []json.RawMessage
}

func loadPlans(f *factory.Factory, apiID string) (*proxyPlans, error) {
	if err := aiop.RequireAPI(apiID); err != nil {
		return nil, err
	}

	t, err := f.AI().ResolveProxyType(apiID)
	if err != nil {
		return nil, err
	}

	data, err := f.AI().ListProxyPlans(t, apiID)
	if err != nil {
		return nil, err
	}

	raw, err := aiop.RawArray(data)
	if err != nil {
		return nil, err
	}

	items, err := aiop.DecodeArray(data)
	if err != nil {
		return nil, err
	}

	return &proxyPlans{t: t, apiID: apiID, items: items, raw: raw}, nil
}

// find returns the plan with id and its raw JSON.
func (p *proxyPlans) find(id string) (map[string]any, json.RawMessage, error) {
	for i, it := range p.items {
		if aiop.Str(it, "id") == id {
			return it, p.raw[i], nil
		}
	}

	return nil, nil, clierr.NotFound("plan %q not found on API %q", clierr.Sanitize(id), clierr.Sanitize(p.apiID)).
		WithHint("list the plans with 'gctl ai plan list --api " + p.apiID + "'")
}

// byName returns the first plan that is not closed and carries name.
func (p *proxyPlans) byName(name string) map[string]any {
	for _, it := range p.items {
		if aiop.Str(it, "name") == name && aiop.Str(it, "status") != statusClosed {
			return it
		}
	}

	return nil
}

func (p *proxyPlans) path(segs ...string) string {
	return aiop.P(aiop.AIM, append([]string{p.t.Collection(), p.apiID, "plans"}, segs...)...)
}

// reread reads the plan list again and returns the plan with id.
func reread(f *factory.Factory, p *proxyPlans, id string) (map[string]any, error) {
	again, err := loadPlansOfType(f, p.t, p.apiID)
	if err != nil {
		return nil, err
	}

	plan, _, err := again.find(id)

	return plan, err
}

func loadPlansOfType(f *factory.Factory, t gamma.ProxyType, apiID string) (*proxyPlans, error) {
	data, err := f.AI().ListProxyPlans(t, apiID)
	if err != nil {
		return nil, err
	}

	raw, err := aiop.RawArray(data)
	if err != nil {
		return nil, err
	}

	items, err := aiop.DecodeArray(data)
	if err != nil {
		return nil, err
	}

	return &proxyPlans{t: t, apiID: apiID, items: items, raw: raw}, nil
}

func planFields(apiID string, plan map[string]any) map[string]any {
	return map[string]any{
		"apiId": apiID, "name": aiop.Str(plan, "name"), "state": aiop.Str(plan, "status"),
		"security": aiop.Str(plan, "security.type"), "validation": aiop.Str(plan, "validation"),
		"order": aiop.Str(plan, "order"),
	}
}
