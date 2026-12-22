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

// Application picker route, and the management v1 application create
// behind 'ai application create' (it answers the example's name; the
// search is the export route's _paged page).
func init() {
	register("application", func(s *Server) {
		const v1env = "/management/organizations/{org}/environments/{env}"

		s.Handle(http.MethodGet, "/gamma/organizations/{org}/environments/{env}/modules/aim/applications", Fixture("aim.applications"))
		s.Handle(http.MethodPost, v1env+"/applications",
			JSON(`{"id":"3f2c9b1e-7a4d-4c8e-9b2f-0d1e2f3a4b5c","name":"team-assistant","description":"team-assistant",`+
				`"type":"SIMPLE","status":"ACTIVE"}`))
	})
}
