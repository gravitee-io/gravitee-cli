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
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// observe routes. The shapes are synthetic, keyed like the 4.14.3 answers
// recorded live (observe lines); every string is a placeholder.
// Writable collections keep state per fake server, so a test can create,
// read back, update and delete.

const observeGamma = "/gamma/organizations/{org}/environments/{env}"

// observeStore is an in-memory collection of JSON objects keyed by id.
type observeStore struct {
	items map[string]map[string]any
	mu    sync.Mutex
	next  int
	// ifMatch makes a PUT need If-Match: "<current version>" (428 without
	// it, 412 when stale), as the dashboards route does.
	ifMatch bool
}

func newObserveStore() *observeStore {
	return &observeStore{items: map[string]map[string]any{}}
}

func observeJSON(status int, v any) Response {
	b, _ := json.Marshal(v)

	return Response{Status: status, Body: b}
}

func observeNotFound() Response {
	return Response{Status: http.StatusNotFound, Body: []byte(`{"message":"not found","http_status":404}`)}
}

// observeSeg returns path segment i (0-based, after the leading slash).
func observeSeg(r *http.Request, i int) string {
	segs := split(r.URL.EscapedPath())
	if i < 0 {
		i += len(segs)
	}

	if i < 0 || i >= len(segs) {
		return ""
	}

	return segs[i]
}

func observeBody(r *http.Request) map[string]any {
	var m map[string]any

	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(data, &m)

	if m == nil {
		m = map[string]any{}
	}

	return m
}

func (st *observeStore) create(m map[string]any, prefix string) map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()

	id, _ := m["id"].(string)
	if id == "" {
		st.next++
		id = prefix + "-" + strconv.Itoa(st.next)
	}

	m["id"] = id
	m["version"] = 1
	st.items[id] = m

	return m
}

func (st *observeStore) get(id string) (map[string]any, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()

	m, ok := st.items[id]

	return m, ok
}

func (st *observeStore) put(id string, m map[string]any) bool {
	st.mu.Lock()
	defer st.mu.Unlock()

	old, ok := st.items[id]
	if !ok {
		return false
	}

	v, _ := old["version"].(int)
	m["id"], m["version"] = id, v+1

	// The server keeps the fields a PUT cannot change (a dashboard's
	// module).
	for _, k := range []string{"module", "createdAt"} {
		if _, sent := m[k]; !sent && old[k] != nil {
			m[k] = old[k]
		}
	}
	st.items[id] = m

	return true
}

func (st *observeStore) del(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()

	_, ok := st.items[id]
	delete(st.items, id)

	return ok
}

func (st *observeStore) page() map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()

	ids := make([]string, 0, len(st.items))
	for id := range st.items {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	data := make([]any, 0, len(ids))
	for _, id := range ids {
		data = append(data, st.items[id])
	}

	return map[string]any{"data": data, "pagination": map[string]any{"page": 1, "perPage": len(data), "totalCount": len(data)}}
}

// crud registers list, create, get, put and delete on base. withVersion
// makes a PUT without the current version a 409 (approval rules and
// notifications).
func (st *observeStore) crud(s *Server, base, prefix string, withVersion bool) {
	s.Handle(http.MethodGet, base, func(*http.Request) Response { return observeJSON(200, st.page()) })
	s.Handle(http.MethodPost, base, func(r *http.Request) Response { return observeJSON(201, st.create(observeBody(r), prefix)) })
	s.Handle(http.MethodGet, base+"/{id}", func(r *http.Request) Response {
		if m, ok := st.get(observeSeg(r, -1)); ok {
			return observeJSON(200, m)
		}

		return observeNotFound()
	})
	s.Handle(http.MethodPut, base+"/{id}", func(r *http.Request) Response {
		id, body := observeSeg(r, -1), observeBody(r)
		cur, ok := st.get(id)

		if !ok {
			return observeNotFound()
		}

		if withVersion && strconv.Itoa(intOf(cur["version"])) != strconv.Itoa(intOf(body["version"])) {
			return Response{Status: http.StatusConflict, Body: []byte(`{"message":"changed since it was loaded","http_status":409}`)}
		}

		if resp, refused := st.checkIfMatch(r, cur); refused {
			return resp
		}

		st.put(id, body)
		m, _ := st.get(id)

		return observeJSON(200, m)
	})
	s.Handle(http.MethodDelete, base+"/{id}", func(r *http.Request) Response {
		if st.del(observeSeg(r, -1)) {
			return Response{Status: http.StatusNoContent}
		}

		return observeNotFound()
	})
}

// checkIfMatch applies the conditional PUT of an ifMatch store: a missing
// header is 428, an entity tag other than "*" or the current version
// (strong or weak) is 412.
func (st *observeStore) checkIfMatch(r *http.Request, cur map[string]any) (Response, bool) {
	if !st.ifMatch {
		return Response{}, false
	}

	tag := r.Header.Get("If-Match")
	if tag == "" {
		return Response{Status: http.StatusPreconditionRequired, Body: []byte(`{"message":"If-Match is required","http_status":428}`)}, true
	}

	want := `"` + strconv.Itoa(intOf(cur["version"])) + `"`
	if tag != "*" && strings.TrimPrefix(tag, "W/") != want {
		return Response{Status: http.StatusPreconditionFailed, Body: []byte(`{"message":"modified since you loaded it","http_status":412}`)}, true
	}

	return Response{}, false
}

func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}

	return -1
}

const observeLogItem = `{"apiId":"api-1","apiName":"placeholder-api","apiType":"MCP","timestampEpochMs":1765000000000,
"requestId":"req-1","method":"POST","status":200,"uri":"/placeholder","gatewayResponseTime":12,"traceId":"trace-1"}`

const observeDecisionItem = `{"apiId":"api-1","apiName":"placeholder-api","apiType":"MCP","timestampEpochMs":1765000000000,
"requestId":"req-2","gateway":"gw-1","customMetrics":{},"additionalMetrics":{},"authz":{"eventId":"ev-1","decision":"FORBID",
"outcome":"FORBID","enforced":true,"status":"OK","subjectId":"subject-1","subjectType":"User","action":"invoke",
"resourceId":"tool-1","resourceType":"MCPTool","reasons":[],"matchedRules":[],"durationNanos":1000,"targetPdpId":"pdp-1"}}`

func init() {
	register("observe", func(s *Server) {
		obs := observeGamma + "/observability"
		page := func(items ...string) string {
			return `{"data":[` + strings.Join(items, ",") + `],"pagination":{"page":1,"perPage":10,"pageCount":1,"totalCount":` +
				strconv.Itoa(len(items)) + `}}`
		}

		s.Handle(http.MethodGet, obs+"/capabilities", JSON(`{"observability.logs.read":true,"observability.traces.read":true,"observability.dashboards.read":true,"observability.dashboards.write":true}`))
		// A search that names a REQUEST_ID is ai explain's decision search
		// (routes_explain.go); any other gets the fixed page.
		s.Handle(http.MethodPost, obs+"/logs/search", func(r *http.Request) Response {
			if resp, ok := explainDecisionSearch(observeBody(r)); ok {
				return resp
			}

			return JSON(page(observeLogItem, observeDecisionItem))(r)
		})
		// An unknown request id is a 404 on the log and an empty list on its
		// messages.
		s.Handle(http.MethodGet, obs+"/logs/{id}", func(r *http.Request) Response {
			if id := observeSeg(r, -1); id != "req-1" && id != "req-2" {
				return Response{Status: http.StatusNotFound, Body: []byte(`{"message":"Log not found for API","http_status":404}`)}
			}

			return JSON(observeLogItem)(r)
		})
		s.Handle(http.MethodGet, obs+"/logs/{id}/messages", JSON(page()))
		s.Handle(http.MethodGet, obs+"/logs/decisions/{id}", func(r *http.Request) Response {
			if resp, ok := explainDecisionGet(observeSeg(r, -1)); ok {
				return resp
			}

			return JSON(observeDecisionItem)(r)
		})
		observeTraceRoutes(s, obs)
		s.Handle(http.MethodGet, obs+"/filters/definition", JSON(page(`{"name":"API","label":"API","type":"keyword","operators":["EQ","IN"]}`)))
		s.Handle(http.MethodGet, obs+"/filters/{id}/values", JSON(page(`{"value":"PERMIT","label":"Permit"}`)))
		observeAnalyticsRoutes(s, obs)

		observeDashboards(s, obs)
	})
}
