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
	"net/url"
	"regexp"
)

// Dashboards (owner: wp12-observe) with the 4.14.3 rules of spikes SB-OBS-2
// and WP12-R2S5: the client chooses the id; POST needs id and a module of
// 1-64 lowercase letters, digits or hyphens; a second POST of an id is a
// 500; every widget needs an id; keys other than the dashboard fields are
// dropped; a filter without "editable" is stored with editable false; an
// absent or null description is stored absent, absent widgets as null. PUT
// is a full replace behind If-Match, needs a title and keeps the module. The
// list filters on ?module= (a dashboard without a module only shows
// unfiltered).

var wp12ModuleRE = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// wp12DashboardFields are the keys the server stores.
var wp12DashboardFields = []string{"id", "module", "title", "description", "filters", "timeRange", "widgets"}

func wp12Dashboards(s *Server, obs string) {
	st := newWP12Store()
	st.ifMatch = true
	base := obs + "/dashboards"

	s.Handle(http.MethodGet, base, func(r *http.Request) Response { return st.dashboardList(r.URL.Query()) })
	s.Handle(http.MethodPost, base, func(r *http.Request) Response { return st.dashboardCreate(wp12Body(r)) })
	s.Handle(http.MethodGet, base+"/{id}", func(r *http.Request) Response {
		if m, ok := st.get(wp12Seg(r, -1)); ok {
			return wp12JSON(http.StatusOK, m)
		}

		return wp12NotFound()
	})
	s.Handle(http.MethodPut, base+"/{id}", func(r *http.Request) Response {
		id := wp12Seg(r, -1)

		cur, ok := st.get(id)
		if !ok {
			return wp12NotFound()
		}

		if resp, refused := st.checkIfMatch(r, cur); refused {
			return resp
		}

		body, bad := wp12DashboardBody(wp12Body(r))
		if bad != nil {
			return *bad
		}

		if t, _ := body["title"].(string); t == "" {
			return wp12JSON(http.StatusBadRequest, map[string]any{"message": "Dashboard title is required", "http_status": http.StatusBadRequest})
		}

		delete(body, "module") // a module change is ignored; put keeps the stored one
		st.put(id, body)
		m, _ := st.get(id)

		return wp12JSON(http.StatusOK, m)
	})
	s.Handle(http.MethodDelete, base+"/{id}", func(r *http.Request) Response {
		if st.del(wp12Seg(r, -1)) {
			return Response{Status: http.StatusNoContent}
		}

		return wp12NotFound()
	})
}

func wp12BadModule(m string) Response {
	return wp12JSON(http.StatusBadRequest, map[string]any{
		"message":     "Dashboard module '" + m + "' is invalid: expected 1 to 64 lowercase letters, digits or hyphens",
		"http_status": http.StatusBadRequest,
	})
}

func (st *wp12Store) dashboardList(q url.Values) Response {
	module := q.Get("module")
	if q.Has("module") && !wp12ModuleRE.MatchString(module) {
		return wp12BadModule(module)
	}

	all, _ := st.page()["data"].([]any)
	data := make([]any, 0, len(all))

	for _, it := range all {
		if m, _ := it.(map[string]any); module == "" || m["module"] == module {
			data = append(data, it)
		}
	}

	return wp12JSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{
		"page": 1, "perPage": 20, "pageCount": 1, "pageItemsCount": len(data), "totalCount": len(data),
	}})
}

func (st *wp12Store) dashboardCreate(in map[string]any) Response {
	body, bad := wp12DashboardBody(in)
	if bad != nil {
		return *bad
	}

	id, _ := body["id"].(string)
	if id == "" {
		return wp12JSON(http.StatusBadRequest, map[string]any{"message": "Dashboard id is required", "http_status": http.StatusBadRequest})
	}

	module, sent := body["module"].(string)

	switch {
	case !sent || module == "":
		return wp12BadRequest("observability.dashboard.module_required", "Dashboard module is required")
	case !wp12ModuleRE.MatchString(module):
		return wp12BadModule(module)
	}

	if _, taken := st.get(id); taken {
		return wp12JSON(http.StatusInternalServerError, map[string]any{"message": "An unexpected error occurred", "http_status": http.StatusInternalServerError})
	}

	return wp12JSON(http.StatusCreated, st.create(body, "dash"))
}

// wp12DashboardBody keeps the stored keys and applies the server defaults;
// a widget without an id is a 400.
func wp12DashboardBody(in map[string]any) (map[string]any, *Response) {
	out := map[string]any{}

	for _, k := range wp12DashboardFields {
		if v, ok := in[k]; ok && v != nil {
			out[k] = v
		}
	}

	if _, ok := out["widgets"]; !ok {
		out["widgets"] = nil
	}

	widgets, _ := out["widgets"].([]any)
	for _, w := range widgets {
		if m, _ := w.(map[string]any); m == nil || m["id"] == nil || m["id"] == "" {
			resp := wp12JSON(http.StatusBadRequest, map[string]any{"message": "Every dashboard widget requires a non-blank id", "http_status": http.StatusBadRequest})

			return nil, &resp
		}
	}

	filters, _ := out["filters"].([]any)
	if filters == nil {
		filters = []any{}
	}

	for i, it := range filters {
		if m, ok := it.(map[string]any); ok {
			if _, set := m["editable"]; !set {
				c := map[string]any{"editable": false}
				for k, v := range m {
					c[k] = v
				}

				filters[i] = c
			}
		}
	}

	out["filters"] = filters

	return out, nil
}
