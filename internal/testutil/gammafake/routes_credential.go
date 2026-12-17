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

// credential routes (owner: wp1-discovery): a synthetic vault entry whose
// secretReferences the service masks.
func init() {
	register("credential", func(s *Server) {
		const creds = "/gamma/organizations/{org}/environments/{env}/credentials" //nolint:gosec // a route template, not a credential

		item := `{"id":"cred-1","name":"key","strategy":"API_KEY","configuration":{"headerName":"X-Api-Key"},"secretReferences":{"value":{"reference":"/fake/ref","managed":true}},"managed":true}`

		s.Handle(http.MethodGet, creds, JSON(`{"data":[`+item+`],"pagination":{"page":1,"perPage":10,"totalCount":1,"pageCount":1}}`))
		s.Handle(http.MethodGet, creds+"/{id}", JSON(item))
		s.Handle(http.MethodGet, creds+"/{id}/consumers", JSON(`{"data":[]}`))
	})
}
