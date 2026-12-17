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
	"path"
	"strings"
)

// The one console application, and its subscription to every API, the
// export routes serve.
const (
	FakeAppID          = "4e5f6a7b-8c9d-4eaf-9b0c-1d2e3f4a5b6c"
	FakeSubscriptionID = "5f6a7b8c-9d0e-4f1a-8b2c-3d4e5f6a7b8c"
)

// Management routes a console export reads (not recorded: the shapes of
// the 4.14 v1 application and v2 subscription reads): one application,
// and one ACCEPTED subscription of it to the plan of every API.
func init() {
	register("export", func(s *Server) {
		const v1 = "/management/organizations/{org}/environments/{env}"

		app := `{"id":"` + FakeAppID + `","name":"Fake App","description":"fake","type":"SIMPLE","status":"ACTIVE",` +
			`"settings":{"app":{"type":"web","client_id":"fake-client"}}}`

		s.Handle(http.MethodGet, v1+"/applications/_paged", JSON(`{"data":[`+app+`],"page":{"current":1,"total_pages":1}}`))
		s.Handle(http.MethodGet, v1+"/applications/{id}", JSON(app))
		sub := func(api string) string {
			return `{"id":"` + FakeSubscriptionID + `","api":{"id":"` + api + `"},"plan":{"id":"` + FakePlanID +
				`"},"application":{"id":"` + FakeAppID + `"},"status":"ACCEPTED"}`
		}

		s.Handle(http.MethodGet, v2Env+"/apis/{id}/subscriptions", func(r *http.Request) Response {
			api := path.Base(strings.TrimSuffix(r.URL.Path, "/subscriptions"))

			return Response{Status: http.StatusOK, Body: []byte(`{"data":[` + sub(api) +
				`],"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":1}}`)}
		})
		s.Handle(http.MethodGet, v2Env+"/apis/{id}/subscriptions/{subId}", func(r *http.Request) Response {
			return Response{Status: http.StatusOK, Body: []byte(sub(path.Base(path.Dir(path.Dir(r.URL.Path)))))}
		})
	})
}
