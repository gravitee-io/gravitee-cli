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

// gammaEnv and v2Env are the env-scoped bases of the wp11 routes.
const (
	gammaEnv = "/gamma/organizations/{org}/environments/{env}"
	v2Env    = "/management/v2/organizations/{org}/environments/{env}"
)

// aiCollections are the AIM proxy collections that share plan and
// subscription routes.
var aiCollections = []string{"llm-proxies", "mcp-proxies", "a2a-proxies"}

// Plan routes and the v2 API detail used for proxy-type resolution (owner:
// wp11-platform). Reads serve the recorded fixtures; writes answer with the
// recorded plan so a read-back finds it.
func init() {
	register("proxyplan", func(s *Server) {
		s.Handle(http.MethodGet, v2Env+"/apis/{id}", Fixture("v2.api.mcp-proxy"))

		for _, c := range aiCollections {
			px := gammaEnv + "/modules/aim/" + c + "/{id}"
			s.Handle(http.MethodGet, px+"/plans", Fixture("aim.mcp-proxy.plans"))
			s.Handle(http.MethodPost, px+"/plans", JSON(`{"id":"2d07ee29-bb88-5b31-a90f-fd80fd5c2555","status":"STAGING"}`))
			s.Handle(http.MethodPut, px+"/plans/{planId}", JSON(`{}`))

			for _, a := range []string{"_publish", "_deprecate", "_close", "_reorder"} {
				s.Handle(http.MethodPost, px+"/plans/{planId}/"+a, JSON(`{}`))
			}
		}
	})
}
