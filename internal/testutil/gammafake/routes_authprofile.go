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

// authprofile routes (owner: wp4-llm). Bodies are synthetic in the shapes
// spike SB-LLM-4 recorded; no response ever carries a credential.
func init() {
	register("authprofile", func(s *Server) {
		ap := aimBase + "/auth-profiles"
		one := `{"id":"22222222-aaaa-4bbb-8ccc-000000000003","name":"str-82a353","strategy":"BEARER","origin":"USER",` +
			`"manageable":true,"serviceId":null,"credentialsRotatedAt":null,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`

		s.Handle(http.MethodGet, ap, JSON(`{"data":[`+one+`],"pagination":{"page":1,"perPage":10,"totalCount":1}}`))
		s.Handle(http.MethodGet, ap+"/{id}", JSON(one))
		s.Handle(http.MethodGet, ap+"/{id}/usages", JSON(`{"usages":[]}`))
		s.Handle(http.MethodPost, ap, created(one))
		s.Handle(http.MethodPut, ap+"/{id}", JSON(one))
		s.Handle(http.MethodDelete, ap+"/{id}", noContent)
		s.Handle(http.MethodPost, ap+"/{id}/_test", JSON(`{"providerId":"`+fakeProvider+`","providerName":"str-82a353","passed":true,"tested":true,"elapsedMillis":1}`))
	})
}
