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

// Sweep targets of wp11-platform: run guardrails, and run applications
// (deleting an application archives it, which removes it from the list).
func init() {
	registerSweepTarget(sweepTarget{
		name: "guardrails", list: "{GAMMA}/guardrails", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/guardrails/%s", fields: []string{"name"},
	})

	org, env := orgEnv()
	v1 := "/management/organizations/" + url.PathEscape(org) + "/environments/" + url.PathEscape(env)

	registerSweepTarget(sweepTarget{
		name: "applications", list: "{GAMMA}/modules/aim/applications", adapter: gamma.BareArray{},
		deleteFmt: v1 + "/applications/%s", fields: []string{"name"},
	})

	// The disposable environment group and user of P11.5 (fence_wp11).
	registerSweepTarget(sweepTarget{
		name: "env-groups", list: v1 + "/configuration/groups", adapter: gamma.BareArray{},
		deleteFmt: v1 + "/configuration/groups/%s", fields: []string{"name"},
	})

	v1org := "/management/organizations/" + url.PathEscape(org)

	registerSweepTarget(sweepTarget{
		name: "users", list: v1org + "/users", adapter: runUsersPage{},
		deleteFmt: v1org + "/users/%s", fields: []string{"firstname", "email"},
	})
}

// runUsersPage lists the users of this run: the management v1 users search
// (q, 1-based page, size; {data, page{total_elements, per_page}}). Deleting
// a user archives it; an ARCHIVED user is no longer a sweep candidate (like
// an archived application, the server has no purge route).
type runUsersPage struct{}

func (runUsersPage) Query(p, n int) url.Values {
	return url.Values{"q": {"dr-e2e-" + runID}, "page": {strconv.Itoa(p)}, "size": {strconv.Itoa(n)}}
}

func (runUsersPage) Paged() bool { return true }

func (runUsersPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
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
