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

// Subscription routes.
func init() {
	register("subscription", func(s *Server) {
		for _, c := range aiCollections {
			subs := gammaEnv + "/modules/aim/" + c + "/{id}/subscriptions"
			s.Handle(http.MethodGet, subs, Fixture("aim.mcp-proxy.subscriptions"))
			s.Handle(http.MethodPost, subs, JSON(`{"id":"13045dc0-0343-5f6e-8fab-700e1779e7a5","status":"ACCEPTED"}`))
			s.Handle(http.MethodGet, subs+"/_export", func(*http.Request) Response {
				return Response{Status: http.StatusOK, Body: []byte("Plan;Application;Status\n"), Header: http.Header{"Content-Type": {"text/csv"}}}
			})
			s.Handle(http.MethodGet, subs+"/{subId}", Fixture("aim.mcp-proxy.subscription"))

			for _, a := range []string{"_accept", "_reject", "_pause", "_resume", "_close", "_transfer", "_change_end_date"} {
				s.Handle(http.MethodPost, subs+"/{subId}/"+a, Fixture("aim.mcp-proxy.subscription"))
			}

			s.Handle(http.MethodPost, subs+"/{subId}/api-keys/_renew", JSON(`{"id":"k-new","key":"fake-key-not-secret","createdAt":"2026-01-01T00:00:00Z"}`))
			s.Handle(http.MethodPost, subs+"/{subId}/api-keys/{keyId}/_revoke", func(*http.Request) Response { return Response{Status: http.StatusNoContent} })
			s.Handle(http.MethodPost, subs+"/{subId}/api-keys/{keyId}/_set_expiry", func(*http.Request) Response { return Response{Status: http.StatusNoContent} })
		}

		// Synthetic key list (the recorded one is empty): one usable key
		// whose value is a placeholder, never a real key.
		s.Handle(http.MethodGet, v2Env+"/apis/{id}/subscriptions/{subId}/api-keys", JSON(`{"data":[
			{"id":"83d5c945-20cc-417f-95c9-4520cca17f3c","key":"fake-key-placeholder","createdAt":"2026-01-01T00:00:00Z",
			 "revoked":false,"expired":false}],"pagination":{"totalCount":1}}`))

		// The management v2 subscription (its metadata, which the AIM
		// detail lacks), on the apim service's env-scoped v2 path, and its
		// create (the route 'ai subscription create --metadata' uses).
		v2NoOrg := "/management/v2/environments/{env}/apis/{id}/subscriptions"
		s.Handle(http.MethodGet, v2NoOrg+"/{subId}", JSON(`{"id":"13045dc0-0343-5f6e-8fab-700e1779e7a5","status":"ACCEPTED",`+
			`"metadata":{"team":"payments"}}`))
		s.Handle(http.MethodPost, v2NoOrg, JSON(`{"id":"13045dc0-0343-5f6e-8fab-700e1779e7a5","status":"ACCEPTED",`+
			`"metadata":{"team":"payments"}}`))
	})
}
