// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package gammafake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// catalog routes (owner: wp5-agent). Reads serve the recorded 4.14.3
// fixtures where one exists; the other answers are synthetic bodies with the
// keys spikes SB-AG-1 and SB-CAT-1 recorded live (design/spikes.md).

const wp5Catalog = "/gamma/organizations/{org}/environments/{env}/modules/aim/catalog"

// wp5Envelope is a catalog item envelope (SB-CAT-1 keys).
const wp5Envelope = `{"id":"9a1c7e52-0000-4000-8000-000000000002","kind":"model","entityId":"model.fake","slug":"fake",
"sourceId":"9a1c7e52-0000-4000-8000-0000000000aa","sourceKind":"mcp.server","environmentId":"DEFAULT","organizationId":"DEFAULT",
"creationDate":"2026-01-01T00:00:00Z","updateDate":"2026-01-01T00:00:00Z",
"definition":{"name":"fake","queryName":"fake","provider":"example","origin":"MANUAL"}}`

const wp5Source = `{"id":"9a1c7e52-0000-4000-8000-0000000000aa","sourceKind":"mcp.server","environmentId":"DEFAULT",
"organizationId":"DEFAULT","creationDate":"2026-01-01T00:00:00Z","updateDate":"2026-01-01T00:00:00Z",
"definition":{"type":"mcp-gateway","name":"fake"}}`

const wp5EmptyPage = `{"data":[],"pagination":{"page":1,"perPage":10,"totalCount":0}}`

func init() {
	register("catalog", func(s *Server) {
		// Models and knowledge entries created through the fake are kept per
		// fake with the live rules (spikes WP5-R4); the generic item routes
		// see them. An id the fake never created answers the synthetic
		// envelope, as before, until it is deleted.
		st := &wp5CatalogStore{objs: map[string]map[string]any{}, gone: map[string]bool{}}
		items := ByQuery("kind", map[string]string{
			"mcp-tool": "aim.catalog.items.kind-mcp-tool", "RESOURCE": "aim.catalog.items.kind-invalid",
		}, "aim.catalog.items.cap")
		s.Handle(http.MethodGet, wp5Catalog+"/items", st.list("", items))
		s.Handle(http.MethodGet, wp5Catalog+"/items/{id}", func(r *http.Request) Response {
			if resp, ok := wp5LifecycleOf(s).item(wp5LastSeg(r)); ok {
				return resp
			}

			return st.get("")(r)
		})
		s.Handle(http.MethodDelete, wp5Catalog+"/items/{id}", st.remove(""))

		// Sources, sync runs and skills: wp5SourceStore (routes_catalog_s5.go);
		// connection tests, agent jobs, Azure deployments: routes_catalog_s6.go.
		src := newWP5SourceStore(st)
		st.sources = src              // model slugs follow their source (routes_catalog_r2s6.go)
		wp5SourceStores.Store(s, src) // agents/_filterValues names the sources of the agents
		s.Handle(http.MethodGet, wp5Catalog+"/sources", src.list)
		s.Handle(http.MethodPost, wp5Catalog+"/sources", src.create)
		s.Handle(http.MethodGet, wp5Catalog+"/sources/{id}", src.get)
		s.Handle(http.MethodPut, wp5Catalog+"/sources/{id}", JSON(wp5Source))
		s.Handle(http.MethodDelete, wp5Catalog+"/sources/{id}", src.remove)
		s.Handle(http.MethodGet, wp5Catalog+"/sources/templates", JSON(`[{"id":"openai","name":"OpenAI","sourceKind":"llm.provider.openai","authType":"API_KEY","models":[]}]`))
		s.Handle(http.MethodGet, wp5Catalog+"/sources/_settings", JSON(`{"remoteEnabled":false}`))
		s.Handle(http.MethodPost, wp5Catalog+"/sources/_test", src.testConnection)
		s.Handle(http.MethodPost, wp5Catalog+"/sources/_discover", JSON(`{"tools":[],"prompts":[],"resources":[]}`))
		s.Handle(http.MethodPost, wp5Catalog+"/sources/_resync-models", JSON(`{"updated":0,"unchanged":0,"notInRegistry":0,"newAvailable":0,"providersRemoved":0,"failed":0}`))
		s.Handle(http.MethodPost, wp5Catalog+"/sources/azure-deployments", src.azureDeployments)
		s.Handle(http.MethodPost, wp5Catalog+"/sources/{id}/_sync", src.sync)
		s.Handle(http.MethodPost, wp5Catalog+"/sources/{id}/_discover-agents", src.agentJob(false))
		s.Handle(http.MethodGet, wp5Catalog+"/sources/{id}/discovered-agents", src.discovered)
		s.Handle(http.MethodPost, wp5Catalog+"/sources/{id}/_import-agents", src.agentJob(true))
		s.Handle(http.MethodPost, wp5Catalog+"/sources/{id}/import-candidates", src.candidates)
		s.Handle(http.MethodPost, wp5Catalog+"/sources/{id}/imports/models", src.importModels)
		s.Handle(http.MethodPost, wp5Catalog+"/sources/{id}/models", src.addModels)
		s.Handle(http.MethodGet, wp5Catalog+"/sources/{id}/sync-runs", src.runList)
		s.Handle(http.MethodGet, wp5Catalog+"/sources/{id}/sync-runs/{runId}", src.run)
		s.Handle(http.MethodGet, wp5Catalog+"/sync-runs", src.envRuns)

		s.Handle(http.MethodGet, wp5Catalog+"/models", st.list("model", JSON(`{"data":[`+wp5Envelope+`],"pagination":{"page":1,"perPage":10,"totalCount":1}}`)))
		s.Handle(http.MethodPost, wp5Catalog+"/models", st.create("model"))
		s.Handle(http.MethodGet, wp5Catalog+"/models/_all", JSON(`{"data":[{"id":"m-1","name":"fake","entityId":"model.fake","contextWindow":1000,"capabilities":[]}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`))
		s.Handle(http.MethodGet, wp5Catalog+"/models/_providers", JSON(`["Example"]`))
		s.Handle(http.MethodGet, wp5Catalog+"/models/{id}", st.get("model"))
		s.Handle(http.MethodPut, wp5Catalog+"/models/{id}", st.put("model"))
		s.Handle(http.MethodDelete, wp5Catalog+"/models/{id}", st.remove("model"))
		s.Handle(http.MethodGet, wp5Catalog+"/model-price-lists", JSON(`[{"id":"price-list","name":"Price list","models":[]}]`))

		s.Handle(http.MethodGet, wp5Catalog+"/skills", st.list("skill", JSON(wp5EmptyPage)))
		s.Handle(http.MethodPost, wp5Catalog+"/skills", src.uploadSkill)
		s.Handle(http.MethodGet, wp5Catalog+"/skills/{id}", st.get("skill"))
		s.Handle(http.MethodDelete, wp5Catalog+"/skills/{id}", st.remove("skill"))

		s.Handle(http.MethodGet, wp5Catalog+"/knowledge", st.list("knowledge", JSON(wp5EmptyPage)))
		s.Handle(http.MethodPost, wp5Catalog+"/knowledge", st.create("knowledge"))
		s.Handle(http.MethodGet, wp5Catalog+"/knowledge/{id}", st.get("knowledge"))
		s.Handle(http.MethodPut, wp5Catalog+"/knowledge/{id}", st.put("knowledge"))
		s.Handle(http.MethodDelete, wp5Catalog+"/knowledge/{id}", st.remove("knowledge"))
		s.Handle(http.MethodPost, wp5Catalog+"/knowledge/_fetchRemote", wp5FetchRemote)
	})
}

// wp5CatalogStore keeps the models and knowledge entries of one fake, with
// the live 4.14.3 rules (spikes WP5-R4): a model's queryName and a knowledge
// entry's name are unique in the environment, in any case (a taken queryName
// is a 500 {http_status, message}, a taken name a 409
// knowledge.already-exists); a knowledge definition needs a type (400
// knowledge.definition.shape); PUT replaces sourceId and definition; a
// deleted id answers 404 {http_status, message} on every route. A knowledge
// PUT checks neither the name nor the type (WP5-R12, PG-WP5-8: it answers
// 200 with a taken name or no type). WP5InUseModel cannot be deleted (409
// model.in_use).
type wp5CatalogStore struct {
	objs    map[string]map[string]any
	gone    map[string]bool
	sources *wp5SourceStore // lock order: catalog, then sources
	next    int
	mu      sync.Mutex
}

// wp5Key is the definition field the server keeps unique per kind.
var wp5Key = map[string]string{"model": "queryName", "knowledge": "name", "skill": "name"}

func wp5Plain(status int, msg string) Response {
	b, _ := json.Marshal(map[string]any{"http_status": status, "message": msg})

	return Response{Status: status, Body: b}
}

func wp5LastSeg(r *http.Request) string {
	segs := split(r.URL.EscapedPath())

	return segs[len(segs)-1]
}

func wp5Def(m map[string]any, k string) string {
	d, _ := m["definition"].(map[string]any)
	v, _ := d[k].(string)

	return v
}

func wp5JSON(status int, v any) Response {
	b, _ := json.Marshal(v)

	return Response{Status: status, Body: b}
}

// taken reports another object of the kind holding the key; the caller
// holds st.mu.
func (st *wp5CatalogStore) taken(kind, self, value string) bool {
	for id, o := range st.objs {
		if id != self && o["kind"] == kind && strings.EqualFold(wp5Def(o, wp5Key[kind]), value) {
			return true
		}
	}

	return false
}

func (st *wp5CatalogStore) create(kind string) Handler {
	return func(r *http.Request) Response {
		body := wp5Body(r)

		st.mu.Lock()
		defer st.mu.Unlock()

		def, _ := body["definition"].(map[string]any)
		if kind == "knowledge" && wp5Def(body, "type") == "" {
			return wp5Error(http.StatusBadRequest, "knowledge.definition.shape", "the definition needs a type")
		}

		if kind == "model" {
			if resp, clash := st.modelClash(fmt.Sprint(body["sourceId"]), wp5Def(body, "queryName")); clash {
				return resp
			}

			return wp5JSON(http.StatusCreated, st.newModel(fmt.Sprint(body["sourceId"]), def))
		}

		if key := wp5Def(body, wp5Key[kind]); key != "" && st.taken(kind, "", key) {
			if kind == "knowledge" {
				return wp5Error(http.StatusConflict, "knowledge.already-exists", "a knowledge item with this name already exists")
			}

			return wp5Plain(http.StatusInternalServerError, "duplicate key")
		}

		st.next++
		id := fmt.Sprintf("9a1c7e52-0000-4000-8000-0000000c%04d", st.next)
		name := wp5Def(body, "name")
		o := map[string]any{
			"id": id, "kind": kind, "entityId": kind + "." + name, "slug": name, "sourceId": body["sourceId"],
			"sourceKind": "mcp.server", "environmentId": "DEFAULT", "organizationId": "DEFAULT",
			"creationDate": "2026-01-01T00:00:00Z", "updateDate": "2026-01-01T00:00:00Z", "definition": def,
		}
		st.objs[id] = o

		return wp5JSON(http.StatusCreated, o)
	}
}

// get answers a stored object (kind "" is the generic item route), 404 for
// a deleted id, else the synthetic envelope.
func (st *wp5CatalogStore) get(kind string) Handler {
	return func(r *http.Request) Response {
		id := wp5LastSeg(r)

		st.mu.Lock()
		defer st.mu.Unlock()

		if o, ok := st.objs[id]; ok && (kind == "" || o["kind"] == kind) {
			return wp5JSON(http.StatusOK, o)
		}

		if st.gone[id] || kind == "skill" {
			return wp5Plain(http.StatusNotFound, "not found")
		}

		if kind == "knowledge" {
			return Response{Status: http.StatusOK, Body: []byte(wp5KnowledgeEnvelope)}
		}

		return Response{Status: http.StatusOK, Body: []byte(wp5Envelope)}
	}
}

func (st *wp5CatalogStore) put(kind string) Handler {
	return func(r *http.Request) Response {
		id := wp5LastSeg(r)
		body := wp5Body(r)

		st.mu.Lock()
		defer st.mu.Unlock()

		o, ok := st.objs[id]
		if !ok {
			if st.gone[id] {
				return wp5Plain(http.StatusNotFound, "not found")
			}

			return Response{Status: http.StatusOK, Body: []byte(wp5Envelope)}
		}

		if kind == "model" {
			return st.putModel(id, o, body)
		}

		o["sourceId"], o["definition"] = body["sourceId"], body["definition"]

		return wp5JSON(http.StatusOK, o)
	}
}

func (st *wp5CatalogStore) remove(kind string) Handler {
	return func(r *http.Request) Response {
		id := wp5LastSeg(r)

		st.mu.Lock()
		defer st.mu.Unlock()

		if st.gone[id] {
			return wp5Plain(http.StatusNotFound, "not found")
		}

		if id == WP5InUseModel && (kind == "" || kind == "model") {
			return wp5InUse()
		}

		if o, ok := st.objs[id]; (ok && kind != "" && o["kind"] != kind) || (!ok && kind == "skill") {
			return wp5Plain(http.StatusNotFound, "not found")
		}

		delete(st.objs, id)
		st.gone[id] = true

		return Response{Status: http.StatusNoContent}
	}
}

// list serves the stored objects of the kind (kind "" every stored object)
// filtered by q (name, and a model's queryName, ignoring case), type and
// sourceId when anything is stored or a filter is given; otherwise the
// recorded page (def).
func (st *wp5CatalogStore) list(kind string, def Handler) Handler {
	return func(r *http.Request) Response {
		q := r.URL.Query()

		st.mu.Lock()
		defer st.mu.Unlock()

		if len(st.objs) == 0 && q.Get("q") == "" && q.Get("sourceId") == "" {
			return def(r)
		}

		data := []any{}

		ids := make([]string, 0, len(st.objs))
		for id := range st.objs {
			ids = append(ids, id)
		}

		sort.Strings(ids)

		for _, id := range ids {
			o := st.objs[id]
			if (kind != "" && o["kind"] != kind) || !wp5Matches(o, q.Get("q"), q.Get("type"), q.Get("sourceId"), q.Get("kind")) {
				continue
			}

			data = append(data, o)
		}

		perPage, err := strconv.Atoi(q.Get("perPage"))
		if err != nil || perPage < len(data) {
			perPage = max(len(data), 10) // one page holds every stored object
		}

		return wp5JSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{"page": 1, "perPage": perPage, "totalCount": len(data)}})
	}
}

func wp5Matches(o map[string]any, q, typ, source, kind string) bool {
	text := strings.ToLower(wp5Def(o, "name") + "\x00" + wp5Def(o, "queryName"))

	switch {
	case q != "" && !strings.Contains(text, strings.ToLower(q)):
		return false
	case typ != "" && wp5Def(o, "type") != typ:
		return false
	case source != "" && o["sourceId"] != source:
		return false
	case kind != "" && o["kind"] != kind:
		return false
	}

	return true
}
