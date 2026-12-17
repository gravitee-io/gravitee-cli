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

// WP2 sweep targets (07 §6.2): policies and entities are base targets; PDPs,
// named schemas and SCIM connections are added here. Schemas come before
// PDPs (a schema targets a PDP scope).
func init() {
	registerSweepTarget(sweepTarget{"authz-schemas", "{GAMMA}/modules/authz/schemas", gamma.BareArray{}, "{GAMMA}/modules/authz/schemas/%s", []string{"name"}})
	registerSweepTarget(sweepTarget{"authz-scim-connections", "{GAMMA}/modules/authz/scim/connections", gamma.BareArray{}, "{GAMMA}/modules/authz/scim/connections/%s", []string{"name", "slug"}})
	registerSweepTarget(sweepTarget{"authz-pdps", "{GAMMA}/modules/authz/pdps", gamma.BareArray{}, "{GAMMA}/modules/authz/pdps/%s", []string{"name", "targetPdpId"}})
}
