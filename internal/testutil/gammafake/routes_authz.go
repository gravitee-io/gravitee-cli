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

// authz routes (owner: WP2). Reads serve the recorded 4.14.3 fixtures where
// one exists, otherwise a canned body in the shape the WP2 spikes recorded
// (SB-AZ-1…5, S5). Writes answer like the server does, without state: a
// create returns a fixed id, a delete 204.
func init() {
	register("authz", func(s *Server) {
		const a = "/gamma/organizations/{org}/environments/{env}/modules/authz"

		const (
			pdp    = `{"id":"870ceb01-a3be-4402-8a30-9f342083f6c1","name":"fake-pdp","status":"PUBLISHED","strict":false,"targetPdpId":"fake-pdp"}`
			schema = `{"id":"0f77eb64-f4af-4d40-8d7d-41224dcb2b07","name":"fake-schema","schema":"entity Thing;","targets":["fake-pdp"],"parses":true,"warnings":[]}`
			conn   = `{"id":"1129e3dd-8555-4fb9-a892-0944de21ac43","name":"fake-dir","slug":"fake-dir","source":"scim.fake-dir",` +
				`"baseUrl":"https://directory.example.com/scim","authType":"BEARER","enabled":false,"scope":"BOTH","syncLimit":1000}`
			run    = `{"id":"5d1c2a8e-1b2c-4d3e-8f90-123456789abc","connectionId":"1129e3dd-8555-4fb9-a892-0944de21ac43","kind":"SYNC","status":"SUCCESS","processed":0}`
			impact = `{"broken":[],"brokenTotal":0,"fixed":[],"fixedTotal":0,"conflicts":[]}`
		)

		// Policies.
		s.Handle(http.MethodGet, a+"/policies", ByQuery("page", map[string]string{"0": "authz.policies.page0-400", "1": "authz.policies.page1"}, "authz.policies.past-end"))
		s.Handle(http.MethodGet, a+"/policies/{id}", Fixture("authz.policy"))
		s.Handle(http.MethodPost, a+"/policies", authzStatus(http.StatusCreated, `{"id":"91a2aead-3956-473d-9932-4e4c0b37dd6f","status":"DRAFT"}`))
		s.Handle(http.MethodPut, a+"/policies/{id}", Fixture("authz.policy"))
		s.Handle(http.MethodPost, a+"/policies/{id}/deploy", Fixture("authz.policy"))
		s.Handle(http.MethodPost, a+"/policies/{id}/disable", Fixture("authz.policy"))
		s.Handle(http.MethodDelete, a+"/policies/{id}", authzStatus(http.StatusNoContent, ""))
		s.Handle(http.MethodPost, a+"/policies/validate", JSON(`{"valid":true,"violations":[]}`))
		s.Handle(http.MethodPost, a+"/evaluate", JSON(`{"results":[{"decision":"FORBID","reasons":[],"errors":[]}]}`))
		s.Handle(http.MethodGet, a+"/users/sync", Fixture("authz.users-sync"))
		s.Handle(http.MethodPost, a+"/users/sync", authzStatus(http.StatusAccepted, `{"jobId":"a66122f7-c763-4361-b6d4-31304a893d61","status":"QUEUED"}`))

		// Entities.
		s.Handle(http.MethodGet, a+"/entities", Fixture("authz.entities.page1"))
		s.Handle(http.MethodGet, a+"/entities/{id}", Fixture("authz.entity"))
		s.Handle(http.MethodPost, a+"/entities", Fixture("authz.entity"))
		s.Handle(http.MethodPut, a+"/entities/{id}", Fixture("authz.entity"))
		s.Handle(http.MethodDelete, a+"/entities/{id}", JSON(`{"deletedEntityIds":[],"detachedEntityIds":[],"totalAffected":0}`))
		s.Handle(http.MethodGet, a+"/entities/_facets", JSON(`{"entityTypes":["Group","MCPTool"],"sources":["local"]}`))
		s.Handle(http.MethodGet, a+"/entities/_children-counts", JSON(`{"data":[]}`))
		s.Handle(http.MethodGet, a+"/entities/_import/_limits", JSON(`{"maxEntities":1000}`))
		s.Handle(http.MethodPost, a+"/entities/_import", JSON(`{"outcome":"PREVIEW","planHash":"fake","blockingErrors":[],"rows":[],"skipped":[],"stubs":[],"unchanged":[]}`))
		s.Handle(http.MethodPost, a+"/entities/_bulk", JSON(`{"status":"ok","created":0,"replaced":0,"failed":0,"results":[],"errors":[]}`))
		s.Handle(http.MethodPost, a+"/entities/_bulk-delete", JSON(`{"deletedEntityIds":[],"failures":[]}`))
		s.Handle(http.MethodPost, a+"/entities/_bulk-active", JSON(`{"updatedEntityIds":[],"notFoundEntityIds":[]}`))

		// PDPs and endpoints.
		s.Handle(http.MethodGet, a+"/pdps", Fixture("authz.pdps"))
		s.Handle(http.MethodGet, a+"/pdps/{id}", Fixture("authz.pdp"))
		s.Handle(http.MethodGet, a+"/pdps/{id}/schema-problems", Fixture("authz.pdp.schema-problems"))
		s.Handle(http.MethodGet, a+"/pdps/{id}/draft-policy-problems", JSON(`[]`))
		s.Handle(http.MethodGet, a+"/pdps/sharding-tags", JSON(`[]`))
		s.Handle(http.MethodPost, a+"/pdps", authzStatus(http.StatusCreated, pdp))
		s.Handle(http.MethodDelete, a+"/pdps/{id}", authzStatus(http.StatusNoContent, ""))
		s.Handle(http.MethodPut, a+"/pdps/{id}/strict", JSON(pdp))
		s.Handle(http.MethodGet, a+"/pdps/{id}/endpoints", JSON(`[]`))
		s.Handle(http.MethodPost, a+"/pdps/{id}/endpoints", authzStatus(http.StatusCreated, `{"id":"bd3589e4-3afa-48f6-b589-e43afaf8f693","path":"/fake/"}`))
		s.Handle(http.MethodDelete, a+"/pdps/{id}/endpoints/{endpointId}", authzStatus(http.StatusNoContent, ""))

		// Schemas.
		s.Handle(http.MethodGet, a+"/schema", JSON(`{"schema":""}`))
		s.Handle(http.MethodGet, a+"/schema/parsed", JSON(`{}`))
		s.Handle(http.MethodPut, a+"/schema", JSON(`{"schema":"entity Thing;"}`))
		s.Handle(http.MethodDelete, a+"/schema", authzStatus(http.StatusNoContent, ""))
		s.Handle(http.MethodPost, a+"/schema/validate", JSON(`{"valid":true,"errors":[]}`))
		s.Handle(http.MethodGet, a+"/schemas", JSON(`[`+schema+`]`))
		s.Handle(http.MethodPost, a+"/schemas", authzStatus(http.StatusCreated, schema))
		s.Handle(http.MethodPut, a+"/schemas/{id}", JSON(schema))
		s.Handle(http.MethodDelete, a+"/schemas/{id}", authzStatus(http.StatusNoContent, ""))
		s.Handle(http.MethodGet, a+"/schemas/{id}/parsed", JSON(`{"":{"entityTypes":{"Thing":{}},"actions":{}}}`))
		s.Handle(http.MethodGet, a+"/schemas/{id}/delete-impact", JSON(impact))
		s.Handle(http.MethodPost, a+"/schemas/impact", JSON(impact))

		// SCIM. The server never returns a token.
		s.Handle(http.MethodGet, a+"/scim/connections", JSON(`[`+conn+`]`))
		s.Handle(http.MethodGet, a+"/scim/connections/_limits", JSON(`{"maxSyncLimit":1000}`))
		s.Handle(http.MethodGet, a+"/scim/connections/{id}", JSON(conn))
		s.Handle(http.MethodGet, a+"/scim/connections/{id}/_capabilities", JSON(`{"outcome":"FAILED","discovered":false,"fallback":false,"detail":"not reachable"}`))
		s.Handle(http.MethodPost, a+"/scim/connections", authzStatus(http.StatusCreated, conn))
		s.Handle(http.MethodPut, a+"/scim/connections/{id}", JSON(conn))
		s.Handle(http.MethodDelete, a+"/scim/connections/{id}", authzStatus(http.StatusNoContent, ""))
		s.Handle(http.MethodPost, a+"/scim/connections/_test", JSON(`{"reachable":false,"authorized":false,"overLimit":false,"appliedLimit":1000}`))
		s.Handle(http.MethodPost, a+"/scim/connections/_discover", JSON(`{"outcome":"FAILED","discovered":false}`))
		s.Handle(http.MethodPost, a+"/scim/connections/{id}/_discover", JSON(`{"failure":null,"read":{"outcome":"FAILED","discovered":false,"fallback":false,"detail":"not reachable"}}`))
		s.Handle(http.MethodGet, a+"/scim/syncs/{id}", JSON(run))
		s.Handle(http.MethodPost, a+"/scim/syncs/{id}", authzStatus(http.StatusAccepted, run))
		s.Handle(http.MethodDelete, a+"/scim/syncs/{id}", authzStatus(http.StatusConflict, `{"error":"ScimSyncNotRunning","message":"no sync in flight"}`))
		s.Handle(http.MethodPost, a+"/scim/syncs/{id}/_purge", authzStatus(http.StatusAccepted, authzPurgeRun))
		s.Handle(http.MethodGet, a+"/scim/syncs/runs", JSON(`{"data":[`+run+`],"page":1,"perPage":25,"total":1}`))
		s.Handle(http.MethodGet, a+"/scim/syncs/runs/_latest", JSON(`[`+run+`]`))
		s.Handle(http.MethodGet, a+"/scim/syncs/runs/{id}", authzRunByID(run))
	})
}

// authzPurgeRunID is the run a purge answers (authzPurgeRun).
const authzPurgeRunID = "9a6c0f3e-2d4b-4c5a-8e7f-0a1b2c3d4e5f"

const authzPurgeRun = `{"id":"` + authzPurgeRunID + `","connectionId":"1129e3dd-8555-4fb9-a892-0944de21ac43",` +
	`"kind":"PURGE","status":"RUNNING","deleted":0}`

// authzRunByID serves the purge run under its id and run for any other id,
// so a purge reads back its own run.
func authzRunByID(run string) Handler {
	return func(r *http.Request) Response {
		if strings.HasSuffix(r.URL.Path, "/"+authzPurgeRunID) {
			return Response{Status: http.StatusOK, Body: []byte(authzPurgeRun)}
		}

		return Response{Status: http.StatusOK, Body: []byte(run)}
	}
}

// authzStatus serves a fixed body with a status (an empty body when body is "").
func authzStatus(status int, body string) Handler {
	return func(*http.Request) Response {
		if body == "" {
			return Response{Status: status}
		}

		return Response{Status: status, Body: []byte(body)}
	}
}
