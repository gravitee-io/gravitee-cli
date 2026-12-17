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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/url"
	"strconv"

	"gravitee.io/gctl/internal/gamma"
)

// wp12-observe sweep targets: this run's dashboards, approval rules and
// notifications, and ESM connections (dr-e2e-<runid8>- only).
func init() {
	registerSweepTarget(sweepTarget{name: "dashboards", list: "{GAMMA}/observability/dashboards", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/observability/dashboards/%s", fields: []string{"title", "id"}})
	registerSweepTarget(sweepTarget{name: "approval-rules", list: "{GAMMA}/modules/aim/approval-rules", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/modules/aim/approval-rules/%s", fields: []string{"name"}})
	registerSweepTarget(sweepTarget{name: "approval-notifications", list: "{GAMMA}/modules/aim/approval-notifications", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/modules/aim/approval-notifications/%s", fields: []string{"name"}})
	registerSweepTarget(sweepTarget{name: "esm-connections", list: "{GAMMA}/modules/esm/kafka-explorer/connections", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/modules/esm/kafka-explorer/connections/%s", fields: []string{"name"}})
	// APIM environment groups created for the ESM group leaves.
	org, env := orgEnv()
	v1 := "/management/organizations/" + org + "/environments/" + env
	registerSweepTarget(sweepTarget{name: "env-groups", list: v1 + "/configuration/groups", adapter: gamma.BareArray{},
		deleteFmt: v1 + "/configuration/groups/%s", fields: []string{"name"}})
	// Metric definitions: one unpaged {data} list, deleted by name.
	registerSweepTarget(sweepTarget{name: "metric-definitions", list: "{GAMMA}/observability/metric-definitions", adapter: metricDefinitionsList{},
		deleteFmt: "{GAMMA}/observability/metric-definitions/record?name=%s", fields: []string{"name"}})

	// The disposable user of O12.10 (fence_wp12): DELETE archives it, an
	// ARCHIVED user is no longer a candidate (wp11 registers the same
	// target; one of them can go at integration).
	v1org := "/management/organizations/" + url.PathEscape(org)
	registerSweepTarget(sweepTarget{name: "users", list: v1org + "/users", adapter: wp12UsersPage{},
		deleteFmt: v1org + "/users/%s", fields: []string{"firstname", "email"}})

	sweepIDField["metric-definitions"] = "name"
	sweepMatchers["metric-definitions"] = func(v, run string) bool { return metricNameIsThisRuns(v, "dr-e2e-"+run+"-") }
}

// metricDefinitionsList decodes GET …/metric-definitions: {data, refreshedAt,
// truncated}, everything at once.
type metricDefinitionsList struct{}

func (metricDefinitionsList) Query(int, int) url.Values { return url.Values{} }

func (metricDefinitionsList) Paged() bool { return false }

func (metricDefinitionsList) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Data []json.RawMessage `json:"data"`
	}

	err := json.Unmarshal(body, &env)

	return env.Data, len(env.Data), 0, err
}

// wp12UsersPage lists the users of this run: the management v1 users
// search (q, 1-based page, size; {data, page{total_elements, per_page}}),
// without the ARCHIVED ones (deleting a user archives it; there is no purge
// route).
type wp12UsersPage struct{}

func (wp12UsersPage) Query(p, n int) url.Values {
	return url.Values{"q": {"dr-e2e-" + runID}, "page": {strconv.Itoa(p)}, "size": {strconv.Itoa(n)}}
}

func (wp12UsersPage) Paged() bool { return true }

func (wp12UsersPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Data []json.RawMessage `json:"data"`
		Page struct {
			PerPage       int `json:"per_page"`
			TotalElements int `json:"total_elements"`
		} `json:"page"`
	}

	if err := json.Unmarshal(body, &env); err != nil {
		return nil, 0, 0, err
	}

	active := make([]json.RawMessage, 0, len(env.Data))

	for _, raw := range env.Data {
		var u struct {
			Status string `json:"status"`
		}

		if json.Unmarshal(raw, &u) == nil && u.Status != "ARCHIVED" {
			active = append(active, raw)
		}
	}

	return active, env.Page.TotalElements, env.Page.PerPage, nil
}
