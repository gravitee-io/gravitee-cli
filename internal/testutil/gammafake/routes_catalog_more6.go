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
	"io"
	"net/http"
	"strings"
)

// Provider models of one fake, with the live 4.14.3 rules of a live
// probe:
//   - a model's slug is unique in the environment: the source's slug, a dot
//     and the queryName in lower case (dots and slashes as dashes), or the
//     bare queryName when the source has no slug. An LLM provider source
//     created through the fake gets a slug (its name in lower case); the
//     recorded sources and ids the fake does not hold have none.
//   - POST models on a source with a slug: the queryName of another model of
//     the source → 409 model.query_name_taken, the same in another case →
//     409 model.slug_taken; on a source without a slug a taken slug is a 500
//     {http_status, message};
//   - PUT models: only an exact queryName of another model of the target
//     source is refused (409 model.query_name_taken); a move to another
//     source recomputes entityId and slug, a queryName change keeps them;
//   - sources/{id}/models (add-models): not an LLM provider source → 400
//     source.not_custom; no or empty models → 400 model.input.invalid; more
//     than 100 → 400 model.input.too_many; an element that is not an object →
//     400 {http_status, message}; else 200 {created, errors}, one error per
//     model without a queryName (model.query_name.required) or with a
//     queryName the source holds (model.query_name_taken, also earlier in
//     the same document);
//   - import-candidates / imports/models of a template source: the fake's
//     candidates are AgentTemplateCandidates; an import creates a model whose
//     queryName is the candidateId and counts a held or unknown candidate
//     as skipped (200).

// AgentTemplateCandidates are the import candidates of every template LLM
// provider source of the fake.
var AgentTemplateCandidates = []string{"gpt-4o", "gpt-4o-mini"}

// agentModelSlug is the slug a model with queryName q gets on a source with
// slug srcSlug ("" = none).
func agentModelSlug(srcSlug, q string) string {
	s := strings.NewReplacer(".", "-", "/", "-").Replace(strings.ToLower(q))
	if srcSlug == "" {
		return s
	}

	return srcSlug + "." + s
}

// sourceSlug returns the slug of a live source the fake holds ("" for none
// or an unknown id) and its kind.
func (st *agentSourceStore) sourceSlug(id string) (slug, kind string, ok bool) {
	st.mu.Lock()
	defer st.mu.Unlock()

	s, found := st.find(id)
	if !found {
		return "", "", false
	}

	k, _ := s["sourceKind"].(string)

	return agentDef(s, "slug"), k, true
}

// modelClash applies the create rules of a model to a request; the caller
// holds st.mu. sources is nil-safe.
func (st *agentCatalogStore) modelClash(sourceID, q string) (Response, bool) {
	if q == "" {
		return Response{}, false
	}

	srcSlug := ""
	if st.sources != nil {
		srcSlug, _, _ = st.sources.sourceSlug(sourceID)
	}

	slug := agentModelSlug(srcSlug, q)

	for _, o := range st.objs {
		if o["kind"] != "model" {
			continue
		}

		switch {
		case srcSlug != "" && o["sourceId"] == sourceID && agentDef(o, "queryName") == q:
			return agentError(http.StatusConflict, "model.query_name_taken", "A model of this provider already uses the upstream model id '"+q+"'"), true
		case o["slug"] == slug && srcSlug != "":
			return agentError(http.StatusConflict, "model.slug_taken", "Another model of this provider is already named '"+slug+"'"), true
		case o["slug"] == slug:
			return agentPlain(http.StatusInternalServerError, "Write operation error: duplicate key"), true
		}
	}

	return Response{}, false
}

// newModel stores a model of the source; the caller holds st.mu.
func (st *agentCatalogStore) newModel(sourceID string, def map[string]any) map[string]any {
	srcSlug, kind := "", "mcp.server"
	if st.sources != nil {
		if s, k, ok := st.sources.sourceSlug(sourceID); ok {
			srcSlug, kind = s, k
		}
	}

	st.next++
	id := fmt.Sprintf("9a1c7e52-0000-4000-8000-0000000c%04d", st.next)
	o := map[string]any{
		"id": id, "kind": "model", "sourceId": sourceID, "sourceKind": kind,
		"environmentId": "DEFAULT", "organizationId": "DEFAULT",
		"creationDate": "2026-01-01T00:00:00Z", "updateDate": "2026-01-01T00:00:00Z", "definition": def,
	}

	if q, _ := def["queryName"].(string); q != "" {
		slug := agentModelSlug(srcSlug, q)
		o["slug"], o["entityId"] = slug, "model."+slug
	}

	st.objs[id] = o

	return o
}

// putModel applies the PUT rules of a model; the caller holds st.mu.
func (st *agentCatalogStore) putModel(id string, o, body map[string]any) Response {
	sourceID, _ := body["sourceId"].(string)
	q := agentDef(body, "queryName")

	for other, m := range st.objs {
		if other != id && m["kind"] == "model" && m["sourceId"] == sourceID && q != "" && agentDef(m, "queryName") == q {
			return agentError(http.StatusConflict, "model.query_name_taken", "A model of this provider already uses the upstream model id '"+q+"'")
		}
	}

	if moved := o["sourceId"] != body["sourceId"]; moved && q != "" {
		srcSlug := ""
		if st.sources != nil {
			srcSlug, _, _ = st.sources.sourceSlug(sourceID)
		}

		slug := agentModelSlug(srcSlug, q)
		o["slug"], o["entityId"] = slug, "model."+slug
	}

	o["sourceId"], o["definition"] = body["sourceId"], body["definition"]

	return agentJSON(http.StatusOK, o)
}

// llmSource reads a live LLM provider source for a models route: 404 when
// the fake does not hold it, 400 code when it is not an LLM provider.
func (st *agentSourceStore) llmSource(r *http.Request, code, msg string) (string, string, *Response) {
	segs := split(r.URL.EscapedPath())
	id := segs[len(segs)-2]

	if segs[len(segs)-2] == "imports" {
		id = segs[len(segs)-3]
	}

	_, kind, ok := st.sourceSlug(id)
	if !ok {
		resp := agentPlain(http.StatusNotFound, "Source ["+id+"] not found")

		return "", "", &resp
	}

	if !strings.HasPrefix(kind, "llm.provider.") {
		resp := agentError(http.StatusBadRequest, code, msg)

		return "", "", &resp
	}

	return id, kind, nil
}

// addModels serves POST sources/{id}/models.
func (st *agentSourceStore) addModels(r *http.Request) Response {
	id, _, refused := st.llmSource(r, "source.not_custom", "Models can only be added by hand to an LLM provider")
	if refused != nil {
		return *refused
	}

	var doc struct {
		Models []json.RawMessage `json:"models"`
	}

	data, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	_ = json.Unmarshal(data, &doc)

	switch {
	case len(doc.Models) == 0:
		return agentError(http.StatusBadRequest, "model.input.invalid", "models is required and must not be empty")
	case len(doc.Models) > 100:
		return agentError(http.StatusBadRequest, "model.input.too_many", "At most 100 models can be added in one call")
	}

	defs := make([]map[string]any, 0, len(doc.Models))

	for _, raw := range doc.Models {
		var def map[string]any
		if json.Unmarshal(raw, &def) != nil {
			return agentPlain(http.StatusBadRequest, "Cannot construct instance of ModelDefinition")
		}

		defs = append(defs, def)
	}

	cat := st.catalog
	cat.mu.Lock()
	defer cat.mu.Unlock()

	created, errs := []any{}, []any{}

	for i, def := range defs {
		q, _ := def["queryName"].(string)
		if q == "" {
			errs = append(errs, map[string]any{"code": "model.query_name.required", "index": i, "message": "queryName is required"})

			continue
		}

		if resp, clash := cat.modelClash(id, q); clash {
			var e map[string]any
			_ = json.Unmarshal(resp.Body, &e)
			errs = append(errs, map[string]any{"code": "model.query_name_taken", "index": i, "message": e["message"]})

			continue
		}

		created = append(created, cat.newModel(id, def))
	}

	return agentJSON(http.StatusOK, map[string]any{"created": created, "errors": errs})
}

// templateSource reads a template LLM provider source (500 for a custom
// provider or another kind, as live: "No template for sourceKind").
func (st *agentSourceStore) templateSource(r *http.Request) (string, *Response) {
	id, kind, refused := st.llmSource(r, "", "")
	if refused != nil && refused.Status == http.StatusNotFound {
		return "", refused
	}

	if refused != nil || kind == "llm.provider.custom" {
		resp := agentPlain(http.StatusInternalServerError, "No template for sourceKind: "+kind)

		return "", &resp
	}

	return id, nil
}

// candidates serves POST sources/{id}/import-candidates.
func (st *agentSourceStore) candidates(r *http.Request) Response {
	id, refused := st.templateSource(r)
	if refused != nil {
		return *refused
	}

	cat := st.catalog
	cat.mu.Lock()
	defer cat.mu.Unlock()

	data := []any{}

	for _, c := range AgentTemplateCandidates {
		data = append(data, map[string]any{
			"candidateId": c, "name": strings.ToUpper(c), "provider": "OpenAI", "alreadyImported": cat.holds(id, c),
			"capabilities": []any{"text"}, "contextWindow": 128000, "family": "gpt", "pricing": map[string]any{"currency": "USD"},
		})
	}

	return agentJSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{"page": 1, "perPage": 10, "totalCount": len(data)}})
}

// holds reports a model of the source with that queryName; the caller
// holds st.mu.
func (st *agentCatalogStore) holds(sourceID, q string) bool {
	for _, o := range st.objs {
		if o["kind"] == "model" && o["sourceId"] == sourceID && agentDef(o, "queryName") == q {
			return true
		}
	}

	return false
}

// importModels serves POST sources/{id}/imports/models.
func (st *agentSourceStore) importModels(r *http.Request) Response {
	id, refused := st.templateSource(r)
	if refused != nil {
		return *refused
	}

	body := agentBody(r)

	ids, _ := body["candidateIds"].([]any)
	if len(ids) == 0 {
		return agentError(http.StatusBadRequest, "import.input.invalid", "candidateIds is required")
	}

	cat := st.catalog
	cat.mu.Lock()
	defer cat.mu.Unlock()

	items, skipped := []any{}, 0

	for _, v := range ids {
		c, _ := v.(string)
		if !agentIsCandidate(c) || cat.holds(id, c) {
			skipped++

			continue
		}

		items = append(items, cat.newModel(id, map[string]any{"name": strings.ToUpper(c), "queryName": c, "provider": "OpenAI"}))
	}

	return agentJSON(http.StatusOK, map[string]any{"imported": len(items), "skipped": skipped, "items": items})
}

func agentIsCandidate(c string) bool {
	for _, k := range AgentTemplateCandidates {
		if k == c {
			return true
		}
	}

	return false
}
