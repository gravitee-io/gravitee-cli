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

// Dashboards with the 4.14.3 rules of a live probe: the client chooses the
// id; POST needs id and a module of 1-64 lowercase letters, digits or
// hyphens; a second POST of an id is a 500; every widget needs an id; keys
// other than the dashboard fields are dropped; a filter without "editable"
// is stored with editable false; an absent or null description is stored
// absent, absent widgets as null. PUT is a full replace behind If-Match,
// needs a title and keeps the module. The list filters on ?module= (a
// dashboard without a module only shows unfiltered).

var observeModuleRE = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// observeDashboardFields are the keys the server stores.
var observeDashboardFields = []string{"id", "module", "title", "description", "filters", "timeRange", "widgets"}

func observeDashboards(s *Server, obs string) {
	st := newObserveStore()
	st.ifMatch = true
	base := obs + "/dashboards"

	s.Handle(http.MethodGet, base, func(r *http.Request) Response { return st.dashboardList(r.URL.Query()) })
	s.Handle(http.MethodPost, base, func(r *http.Request) Response { return st.dashboardCreate(observeBody(r)) })
	s.Handle(http.MethodGet, base+"/{id}", func(r *http.Request) Response {
		if m, ok := st.get(observeSeg(r, -1)); ok {
			return observeJSON(http.StatusOK, m)
		}

		return observeNotFound()
	})
	s.Handle(http.MethodPut, base+"/{id}", func(r *http.Request) Response {
		id := observeSeg(r, -1)

		cur, ok := st.get(id)
		if !ok {
			return observeNotFound()
		}

		if resp, refused := st.checkIfMatch(r, cur); refused {
			return resp
		}

		body, bad := observeDashboardBody(observeBody(r))
		if bad != nil {
			return *bad
		}

		if t, _ := body["title"].(string); t == "" {
			return observeJSON(http.StatusBadRequest, map[string]any{"message": "Dashboard title is required", "http_status": http.StatusBadRequest})
		}

		delete(body, "module") // a module change is ignored; put keeps the stored one
		st.put(id, body)
		m, _ := st.get(id)

		return observeJSON(http.StatusOK, m)
	})
	s.Handle(http.MethodDelete, base+"/{id}", func(r *http.Request) Response {
		if st.del(observeSeg(r, -1)) {
			return Response{Status: http.StatusNoContent}
		}

		return observeNotFound()
	})
}

func observeBadModule(m string) Response {
	return observeJSON(http.StatusBadRequest, map[string]any{
		"message":     "Dashboard module '" + m + "' is invalid: expected 1 to 64 lowercase letters, digits or hyphens",
		"http_status": http.StatusBadRequest,
	})
}

func (st *observeStore) dashboardList(q url.Values) Response {
	module := q.Get("module")
	if q.Has("module") && !observeModuleRE.MatchString(module) {
		return observeBadModule(module)
	}

	all, _ := st.page()["data"].([]any)
	data := make([]any, 0, len(all))

	for _, it := range all {
		if m, _ := it.(map[string]any); module == "" || m["module"] == module {
			data = append(data, it)
		}
	}

	return observeJSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{
		"page": 1, "perPage": 20, "pageCount": 1, "pageItemsCount": len(data), "totalCount": len(data),
	}})
}

func (st *observeStore) dashboardCreate(in map[string]any) Response {
	body, bad := observeDashboardBody(in)
	if bad != nil {
		return *bad
	}

	id, _ := body["id"].(string)
	if id == "" {
		return observeJSON(http.StatusBadRequest, map[string]any{"message": "Dashboard id is required", "http_status": http.StatusBadRequest})
	}

	module, sent := body["module"].(string)

	switch {
	case !sent || module == "":
		return observeBadRequest("observability.dashboard.module_required", "Dashboard module is required")
	case !observeModuleRE.MatchString(module):
		return observeBadModule(module)
	}

	if _, taken := st.get(id); taken {
		return observeJSON(http.StatusInternalServerError, map[string]any{"message": "An unexpected error occurred", "http_status": http.StatusInternalServerError})
	}

	return observeJSON(http.StatusCreated, st.create(body, "dash"))
}

// observeDashboardBody keeps the stored keys and applies the server defaults;
// a widget without an id is a 400.
func observeDashboardBody(in map[string]any) (map[string]any, *Response) {
	out := map[string]any{}

	for _, k := range observeDashboardFields {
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
			resp := observeJSON(http.StatusBadRequest, map[string]any{"message": "Every dashboard widget requires a non-blank id", "http_status": http.StatusBadRequest})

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
