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

import (
	"net/http"
	"strings"
)

// UnreferencedGuardrailID is a guardrail no API references (its apis page
// is empty): the one 'guardrail undeploy' can plan, as the server refuses
// to undeploy a guardrail an API still runs.
const UnreferencedGuardrailID = "4f1d2e3c-6b7a-5c8d-9e0f-a1b2c3d4e5f6"

// Guardrail routes.
func init() {
	register("guardrail", func(s *Server) {
		gr := gammaEnv + "/guardrails"
		s.Handle(http.MethodGet, gr, Fixture("gamma.guardrails"))
		s.Handle(http.MethodPost, gr, Fixture("gamma.guardrail"))
		s.Handle(http.MethodGet, gr+"/{id}", Fixture("gamma.guardrail"))
		s.Handle(http.MethodPut, gr+"/{id}", Fixture("gamma.guardrail"))
		s.Handle(http.MethodDelete, gr+"/{id}", func(*http.Request) Response { return Response{Status: http.StatusNoContent} })
		apis := Fixture("gamma.guardrail.apis")
		s.Handle(http.MethodGet, gr+"/{id}/apis", func(r *http.Request) Response {
			if strings.Contains(r.URL.Path, "/guardrails/"+UnreferencedGuardrailID+"/") {
				return Response{Status: http.StatusOK, Body: []byte(`{"data":[],"pagination":{"page":1,"pageCount":0,` +
					`"pageItemsCount":0,"perPage":100,"totalCount":0}}`)}
			}

			return apis(r)
		})
		s.Handle(http.MethodGet, gr+"/{id}/deployments", Fixture("gamma.guardrail.deployments"))
		s.Handle(http.MethodGet, gr+"/{id}/deployments/{depId}", Fixture("gamma.guardrail.deployment"))

		for _, path := range []string{"/{id}/_deploy", "/{id}/_undeploy", "/{id}/deployments/{depId}/_rollback"} {
			s.Handle(http.MethodPost, gr+path, Fixture("gamma.guardrail"))
		}
	})
}
