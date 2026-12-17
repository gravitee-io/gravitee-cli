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

// wp15 sweep target: shared policy groups of this run (D15.W3). DELETE
// removes a deployed group too (spikes WP15-R2). APIs of this run are
// covered by the base v2-apis target; user tokens go with the user.
func init() {
	registerSweepTarget(sweepTarget{
		"shared-policy-groups", "{V2}/shared-policy-groups", gamma.V2Page{}, "{V2}/shared-policy-groups/%s", []string{"name"},
	})
}
