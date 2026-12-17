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

package gammafake

import "net/http"

// Discovery, deployable and analytics routes (owner: WP0).
func init() {
	register("discovery", func(s *Server) {
		const gamma = "/gamma/organizations/{org}/environments/{env}"

		const v2 = "/management/v2/organizations/{org}/environments/{env}"

		s.Handle(http.MethodGet, gamma+"/modules", Fixture("modules"))
		s.Handle(http.MethodGet, gamma+"/modules/aim/_settings", Fixture("aim.settings"))
		s.Handle(http.MethodGet, "/management/organizations/{org}/user", Fixture("mgmt.user"))
		s.Handle(http.MethodGet, v2+"/apis", ByQuery("page", map[string]string{"1": "v2.apis.page1"}, "v2.apis.past-end"))
		s.Handle(http.MethodGet, gamma+"/modules/aim/deployable/{id}/general", Fixture("aim.deployable.general.proxy"))
		s.Handle(http.MethodGet, v2+"/apis/{id}/plans", Fixture("v2.api.plans.proxy"))
		s.Handle(http.MethodGet, v2+"/apis/{id}/analytics/requests-count", Fixture("v2.analytics.requests-count.proxy"))
		s.Handle(http.MethodGet, v2+"/apis/{id}/analytics/response-status-ranges", Fixture("v2.analytics.status-ranges.proxy"))
		s.Handle(http.MethodGet, "/management/organizations/{org}/environments/{env}/modules/aim/catalog/items", Fixture("mgmt.wrong-base-404"))
	})
}
