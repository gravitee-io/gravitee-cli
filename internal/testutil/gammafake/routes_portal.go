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

// Developer-portal routes (owner: wp6-declarative). Synthetic bodies with
// the key sets recorded by spike SB-PORTAL-1 (values are placeholders).
func init() {
	register("portal", func(s *Server) {
		const v2 = "/management/v2/organizations/{org}/environments/{env}"

		const portal = `{"id":"0f0f0f0f-0000-4000-8000-000000000001","name":"Developer Portal","default":true,` +
			`"logoUrl":"https://portal.example.com/logo","publishedApisCount":0,"url":"https://portal.example.com"}`

		const form = `{"id":"550e8400-e29b-41d4-a716-446655440000","name":"Default form","enabled":false,` +
			`"gmdContent":"<gmd-input name=\"k\" fieldKey=\"k\"/>","apiIds":[]}`

		s.Handle(http.MethodGet, v2+"/portals", JSON(`{"data":[`+portal+`],"pagination":{"page":1,"perPage":10,"pageCount":1,"pageItemsCount":1,"totalCount":1},"links":{}}`))
		s.Handle(http.MethodGet, v2+"/portals/{id}", JSON(portal))
		s.Handle(http.MethodGet, v2+"/portals/{id}/navigation-items", JSON(`{"items":[`+
			`{"id":"0f0f0f0f-0000-4000-8000-000000000002","type":"LINK","title":"Docs","url":"https://docs.example.com",`+
			`"area":"TOP_NAVBAR","order":0,"published":true,"visibility":"PUBLIC","rootId":"0f0f0f0f-0000-4000-8000-000000000002"},`+
			`{"id":"0f0f0f0f-0000-4000-8000-000000000003","type":"FOLDER","title":"APIs","area":"TOP_NAVBAR","order":1,`+
			`"published":true,"visibility":"PUBLIC","rootId":"0f0f0f0f-0000-4000-8000-000000000003"}]}`))
		s.Handle(http.MethodGet, v2+"/portal-categories", JSON(`[]`))
		s.Handle(http.MethodGet, v2+"/subscription-forms", JSON(`[`+form+`]`))
		s.Handle(http.MethodGet, v2+"/subscription-forms/_template", JSON(`{"gmdContent":"<gmd-input name=\"app\" fieldKey=\"app_name\"/>"}`))
		s.Handle(http.MethodGet, v2+"/subscription-forms/{id}", JSON(form))
	})
}
