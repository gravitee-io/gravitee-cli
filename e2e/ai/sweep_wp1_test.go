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
	"sync"

	"gravitee.io/gctl/internal/gamma"
)

// wp1-discovery sweep targets: only this run's dr-e2e-<runid8>- objects are
// ever matched (sweepMatches).
func init() {
	registerSweepTarget(sweepTarget{
		name: "credentials", list: "{GAMMA}/credentials", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/credentials/%s", fields: []string{"name"},
	})
	registerSweepTarget(sweepTarget{
		name: "agent-identity-providers", list: "{GAMMA}/modules/aim/catalog/agent-identity-providers", adapter: gamma.AIMPage{},
		deleteFmt: "{GAMMA}/modules/aim/catalog/agent-identity-providers/%s", fields: []string{"name"},
	})
	// SB-EDGE-1: an edge API is a v2 LLM_PROXY with a published plan; the
	// verified delete is the AIM deployable route with kind=LLM.
	registerSweepTarget(sweepTarget{
		name: "edge-apis", list: "{V2}/apis", adapter: gamma.V2Page{},
		deleteFmt: "{GAMMA}/modules/aim/deployable/%s?kind=LLM", fields: []string{"name"},
	})
}

var w1AMSweepOnce sync.Once

// w1RegisterAMAgentSweep adds the AM agents of one domain (N2). It runs from
// the test, because the AM environment and domain ids are read live.
func w1RegisterAMAgentSweep(amEnv, domain string) {
	w1AMSweepOnce.Do(func() {
		base := "{GAMMA}/modules/aim/identity/environments/" + url.PathEscape(amEnv) + "/domains/" + url.PathEscape(domain) + "/agents"
		registerSweepTarget(sweepTarget{name: "am-agents", list: base, adapter: w1AMItems{}, deleteFmt: base + "/%s", fields: []string{"name"}})
	})
}

// w1AMItems is the AIM identity envelope {items,page,perPage,total}, 0-based.
type w1AMItems struct{}

func (w1AMItems) Query(p, n int) url.Values {
	return url.Values{"page": {strconv.Itoa(max(p-1, 0))}, "perPage": {strconv.Itoa(n)}}
}

func (w1AMItems) Paged() bool { return true }

func (w1AMItems) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Items   []json.RawMessage `json:"items"`
		Total   int               `json:"total"`
		PerPage int               `json:"perPage"`
	}

	err := json.Unmarshal(body, &env)

	return env.Items, env.Total, env.PerPage, err
}
