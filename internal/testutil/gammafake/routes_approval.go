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

// approval routes: rules and notifications are writable stores (a PUT
// needs the current version, as on 4.14.3); the approval "ap-pending"
// can be decided once.
func init() {
	register("approval", func(s *Server) {
		aim := observeGamma + "/modules/aim"

		newObserveStore().crud(s, aim+"/approval-rules", "rule", true)
		newObserveStore().crud(s, aim+"/approval-notifications", "notif", true)

		s.Handle(http.MethodGet, aim+"/approval-rules/_capabilities", JSON(`{"canManageBroadRules":true}`))
		s.Handle(http.MethodGet, aim+"/approval-rules/_catalog-tools", JSON(`{"data":[],"pagination":{"page":1,"perPage":20,"totalCount":0}}`))
		s.Handle(http.MethodGet, aim+"/approval-rules/_saved-notifications", JSON(`{"data":[],"pagination":{"page":1,"perPage":20,"totalCount":0}}`))
		s.Handle(http.MethodGet, aim+"/approval-notifications/_capabilities", JSON(`{"emailEnabled":false}`))

		approvals := newObserveStore()
		approvals.create(map[string]any{
			"id": "ap-pending", "status": "PENDING", "apiId": "api-1", "toolName": "placeholder_tool", "canDecide": true,
			"caller": map[string]any{"applicationId": "app-1"}, "rule": map[string]any{"id": "rule-0", "name": "placeholder"},
		}, "ap")

		s.Handle(http.MethodGet, aim+"/approvals", func(*http.Request) Response { return observeJSON(200, approvals.page()) })
		s.Handle(http.MethodGet, aim+"/approvals/_export", func(*http.Request) Response {
			return observeJSON(200, approvals.page()["data"])
		})
		s.Handle(http.MethodGet, aim+"/approvals/{id}", func(r *http.Request) Response {
			if m, ok := approvals.get(observeSeg(r, -1)); ok {
				return observeJSON(200, m)
			}

			return observeNotFound()
		})
		s.Handle(http.MethodPost, aim+"/approvals/{id}/_decide", func(r *http.Request) Response {
			id := observeSeg(r, -2)
			m, ok := approvals.get(id)

			if !ok {
				return observeNotFound()
			}

			if m["status"] != "PENDING" {
				return Response{Status: http.StatusConflict, Body: []byte(`{"message":"not pending","http_status":409}`)}
			}

			body := observeBody(r)
			verdict, _ := body["verdict"].(string)
			m["status"], m["decision"] = map[string]string{"APPROVE": "APPROVED", "REJECT": "REJECTED"}[verdict], body

			return observeJSON(200, m)
		})
		s.Handle(http.MethodPost, aim+"/approvals/{id}/_end", func(r *http.Request) Response {
			if m, ok := approvals.get(observeSeg(r, -2)); ok {
				m["grant"] = map[string]any{"ended": true}

				return observeJSON(200, m)
			}

			return observeNotFound()
		})
	})
}
