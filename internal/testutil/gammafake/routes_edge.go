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

// edge routes (owner: wp1-discovery). Recorded 4.14.3 fixtures where one
// exists; synthetic bodies (no secret, no customer data) otherwise.
func init() {
	register("edge", func(s *Server) {
		const edge = "/gamma/organizations/{org}/environments/{env}/modules/edge"

		s.Handle(http.MethodGet, edge+"/configuration", Fixture("edge.configuration"))
		s.Handle(http.MethodGet, edge+"/configuration/validation", Fixture("edge.validation"))
		s.Handle(http.MethodPost, edge+"/configuration/_validate", Fixture("edge.validation"))
		s.Handle(http.MethodGet, edge+"/daemon", Fixture("edge.daemon"))
		// daemon-authentication: routes_edge_daemonauth.go (stateful).
		s.Handle(http.MethodGet, edge+"/agents",
			JSON(`[{"id":"claude-code","name":"Claude Code","configurable":true,"defaults":{"routes":[{"path":"/v1/messages","apiPath":""}]}}]`))
		s.Handle(http.MethodGet, edge+"/apis", JSON(`{"items":[{"id":"edge-api-1","name":"edge api","paths":["/edge"],"plans":[]}],"matchingApis":1,"truncated":false}`))
		s.Handle(http.MethodGet, edge+"/apis/{id}", JSON(`[{"id":"edge-api-1","name":"edge api","paths":["/edge"],`+
			`"plans":[{"id":"edge-plan-1","name":"jwt","securityType":"jwt","status":"PUBLISHED"}]}]`))
		s.Handle(http.MethodGet, edge+"/apis/{id}/plans/{planId}/subscriptions",
			JSON(`[{"subscriptionId":"edge-sub-1","applicationId":"edge-app-1","applicationName":"edge app"}]`))
		s.Handle(http.MethodGet, edge+"/platform-urls", JSON(`{}`))
	})
}
