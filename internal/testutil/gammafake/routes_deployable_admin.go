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

// Deployable settings and administration routes (owner: wp11-platform).
// general is registered by WP0 (routes_discovery.go).
func init() {
	register("deployable_admin", func(s *Server) {
		dep := gammaEnv + "/modules/aim/deployable/{id}"

		reads := map[string]string{
			"/properties": "aim.deployable.properties.proxy", "/properties/dynamic-provider": "aim.deployable.dynamic-properties.proxy",
			"/cors": "aim.deployable.cors.proxy", "/failover": "aim.deployable.failover.proxy",
			"/analytics": "aim.deployable.analytics.proxy", "/resources": "aim.deployable.resources.proxy",
			"/declared-resources": "aim.deployable.declared-resources.proxy", "/subscription-settings": "aim.deployable.subscription-settings.proxy",
			"/notifications": "aim.deployable.notifications.proxy", "/scoring": "aim.deployable.scoring.proxy",
			"/response-templates": "aim.deployable.response-templates-400.proxy", "/audit": "aim.deployable.audit.proxy", "/audit/events": "aim.deployable.audit-events.proxy", "/lineage": "aim.deployable.lineage.llm",
			"/alerts": "aim.deployable.alerts.proxy", "/alerts/status": "aim.deployable.alerts-status.proxy",
			"/alerts/catalog": "aim.deployable.alerts-catalog.proxy", "/alerts/notifiers": "aim.deployable.alerts-notifiers.proxy",
			"/alerts/values/plans": "aim.deployable.alerts-values-plans.proxy", "/groups/members": "aim.deployable.groups-members.proxy",
		}

		for path, fx := range reads {
			s.Handle(http.MethodGet, dep+path, Fixture(fx))
		}

		for _, path := range []string{"/general", "/properties", "/properties/dynamic-provider", "/cors", "/failover", "/analytics",
			"/response-templates", "/resources", "/subscription-settings", "/notifications", "/groups"} {
			s.Handle(http.MethodPut, dep+path, JSON(`{}`))
		}

		s.Handle(http.MethodPatch, dep, Fixture("aim.deployable.general.proxy"))
		s.Handle(http.MethodDelete, dep, func(*http.Request) Response { return Response{Status: http.StatusNoContent} })

		for _, path := range []string{"/_rollback", "/_transfer-ownership", "/deployment-request", "/scoring/_evaluate", "/members",
			"/metadata", "/notifications/generic", "/alerts"} {
			s.Handle(http.MethodPost, dep+path, JSON(`{"id":"fake-created","status":"PENDING"}`))
		}

		for _, path := range []string{"/members/{mid}", "/metadata/{key}", "/notifications/generic/{nid}", "/alerts/{aid}"} {
			s.Handle(http.MethodPut, dep+path, JSON(`{}`))
			s.Handle(http.MethodDelete, dep+path, func(*http.Request) Response { return Response{Status: http.StatusNoContent} })
		}

		// Synthetic (not recorded): the recorded API has one member, no
		// metadata of its own and no alert, which the examples need.
		s.Handle(http.MethodGet, dep+"/members", JSON(`{"members":[
			{"id":"06eda839-e274-5ff5-a84a-50b810207585","displayName":"owner","primaryOwner":true,"roleName":"PRIMARY_OWNER"},
			{"id":"4e5f6a7b-8c9d-5e0f-a1b2-c3d4e5f6a7b8","displayName":"member","primaryOwner":false,"roleName":"USER"}]}`))
		s.Handle(http.MethodGet, dep+"/metadata", JSON(`{"data":[{"key":"team","name":"team","format":"STRING","value":"platform"}],
			"page":1,"perPage":100,"totalCount":1,"pageCount":1}`))
		s.Handle(http.MethodGet, dep+"/alerts/{aid}", JSON(`{"id":"5d2e8c1a-3b4f-5a6b-9c7d-8e9f0a1b2c3d","name":"latency",
			"severity":"INFO","source":"REQUEST","type":"MISSING_DATA","conditions":[]}`))
		s.Handle(http.MethodGet, dep+"/alerts/{aid}/events", JSON(`{"data":[],"page":1,"perPage":10,"totalCount":0,"pageCount":0}`))
		// Synthetic, keys as observed on 4.14.3 (spikes.md WP11 r1s3): the
		// PUBLISH_API events of an API, newest first; payload is the whole
		// definition as a string.
		event := `{"id":"6f772455-a045-4c01-b724-55a0458c01ff","type":"PUBLISH_API","createdAt":"2026-12-15T17:47:30.231Z",
			"environmentIds":["DEFAULT"],"initiator":{"id":"06eda839-e274-5ff5-a84a-50b810207585"},
			"properties":{"DEPLOYMENT_NUMBER":"1","DEPLOYMENT_LABEL":"first"},"payload":"{\"id\":\"api\"}"}`
		s.Handle(http.MethodGet, v2Env+"/apis/{id}/events/{eid}", JSON(event))
		s.Handle(http.MethodGet, v2Env+"/apis/{id}/events", JSON(`{"data":[`+event+`],"pagination":{"page":1,"perPage":1,"pageCount":1,"pageItemsCount":1,"totalCount":1}}`))
		s.Handle(http.MethodGet, gammaEnv+"/modules/aim/deployable/api-roles", Fixture("aim.deployable.api-roles"))
		s.Handle(http.MethodGet, gammaEnv+"/modules/aim/deployable/groups", Fixture("aim.deployable.groups"))
	})
}
