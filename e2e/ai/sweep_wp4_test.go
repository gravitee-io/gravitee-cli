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

import "gravitee.io/gctl/internal/gamma"

// wp4-llm sweep targets (07 §8.2): providers and auth profiles of this run,
// and LLM proxies through the deployable route (the LLM resource has no
// DELETE; ?kind=LLM is required, SB-LLM-1). The parked `ai workspace` group
// creates nothing, so it has no target.
func init() {
	registerSweepTarget(sweepTarget{"providers", "{GAMMA}/modules/aim/providers", gamma.AIMPage{}, "{GAMMA}/modules/aim/providers/%s", []string{"name", "slug"}})
	registerSweepTarget(sweepTarget{"auth-profiles", "{GAMMA}/modules/aim/auth-profiles", gamma.AIMPage{}, "{GAMMA}/modules/aim/auth-profiles/%s", []string{"name"}})
	registerSweepTarget(sweepTarget{
		"llm-proxies-deployable", "{GAMMA}/modules/aim/llm-proxies", gamma.SpringPage{},
		"{GAMMA}/modules/aim/deployable/%s?kind=LLM", []string{"name", "contextPath"},
	})
}
