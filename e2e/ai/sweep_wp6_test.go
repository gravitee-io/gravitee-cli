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
	"gravitee.io/gctl/internal/gamma"
)

// Sweep targets of wp6-declarative: the objects its live tests create that
// the base targets do not cover. Providers are listed before auth profiles:
// an auth profile in use by a provider cannot be deleted (SB-LLM-4).
func init() {
	org, env := orgEnv()
	v1 := "/management/organizations/" + org + "/environments/" + env

	// Automation deletes archive an application (spike S3): an archived one
	// leaves the active list, which is what the sweeper reads.
	registerSweepTarget(sweepTarget{"applications", v1 + "/applications", gamma.BareArray{}, v1 + "/applications/%s", []string{"name"}})
	registerSweepTarget(sweepTarget{"subscription-forms", "{V2}/subscription-forms", gamma.BareArray{}, "{V2}/subscription-forms/%s", []string{"name"}})
	registerSweepTarget(sweepTarget{"aim-providers", "{GAMMA}/modules/aim/providers", gamma.AIMPage{}, "{GAMMA}/modules/aim/providers/%s", []string{"name", "slug"}})
	registerSweepTarget(sweepTarget{"aim-auth-profiles", "{GAMMA}/modules/aim/auth-profiles", gamma.AIMPage{}, "{GAMMA}/modules/aim/auth-profiles/%s", []string{"name"}})
}
