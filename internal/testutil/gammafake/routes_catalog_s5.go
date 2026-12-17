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
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// Catalog sources, sync runs and skills of one fake (owner: wp5-agent),
// with the live 4.14.3 rules of spikes SB-CAT-1, WP5-R1 and WP5-R5:
//   - sources are keyed by definition.name and the manual source is a
//     singleton: a create naming an existing one answers THAT source (200);
//   - a sync of a source that is not agent.provider.* is a 400
//     source.not-agent-provider; any other sync answers 202 {runId} and the
//     run ends FAILED at once (the fake reaches no provider), read back
//     with "outcome" (there is no "status" key);
//   - a skill is a multipart upload (part "file") of a zip with one
//     SKILL.md whose front matter names it; a taken name is a 500
//     {http_status, message}; skills are catalog items of kind skill;
//   - a deleted or never-created source answers the recorded fixture until
//     deleted, then 404 {http_status, message}; an unknown skill is a 404.
type wp5SourceStore struct {
	base    []map[string]any // the recorded sources (fixture)
	objs    map[string]map[string]any
	gone    map[string]bool
	runs    map[string][]map[string]any // by source id, newest last
	catalog *wp5CatalogStore
	next    int
	mu      sync.Mutex
}

func newWP5SourceStore(catalog *wp5CatalogStore) *wp5SourceStore {
	st := &wp5SourceStore{objs: map[string]map[string]any{}, gone: map[string]bool{}, runs: map[string][]map[string]any{}, catalog: catalog}

	if resp, err := LoadFixture("aim.catalog.sources"); err == nil {
		var pg struct {
			Data []map[string]any `json:"data"`
		}

		if json.Unmarshal(resp.Body, &pg) == nil {
			st.base = pg.Data
		}
	}

	return st
}

// all returns the recorded and created sources that are not deleted; the
// caller holds st.mu.
func (st *wp5SourceStore) all() []map[string]any {
	out := []map[string]any{}

	for _, s := range st.base {
		if id, _ := s["id"].(string); !st.gone[id] {
			out = append(out, s)
		}
	}

	ids := make([]string, 0, len(st.objs))
	for id := range st.objs {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	for _, id := range ids {
		out = append(out, st.objs[id])
	}

	return out
}

func (st *wp5SourceStore) list(r *http.Request) Response {
	q := r.URL.Query()

	st.mu.Lock()
	defer st.mu.Unlock()

	data := []any{}

	for _, s := range st.all() {
		kind, _ := s["sourceKind"].(string)
		if k := q.Get("sourceKind"); k != "" && !strings.HasPrefix(kind, k) {
			continue
		}

		if text := q.Get("q"); text != "" && !strings.Contains(strings.ToLower(wp5Def(s, "name")), strings.ToLower(text)) {
			continue
		}

		data = append(data, s)
	}

	return wp5JSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{"page": 1, "perPage": max(len(data), 10), "totalCount": len(data)}})
}

func (st *wp5SourceStore) create(r *http.Request) Response {
	body := wp5Body(r)
	kind, _ := body["sourceKind"].(string)
	name := wp5Def(body, "name")

	// No kind or a definition without its type: 400 with the server's
	// misleading message (WP5-R8).
	if kind == "" || wp5Def(body, "type") == "" {
		return wp5JSON(http.StatusBadRequest, map[string]any{"code": "source.input.invalid", "message": "sourceKind and definition are required"})
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	for _, s := range st.all() {
		if (kind == "manual" && s["sourceKind"] == "manual") || (kind != "manual" && name != "" && wp5Def(s, "name") == name) {
			return wp5JSON(http.StatusOK, s)
		}
	}

	// An LLM provider source gets a slug (WP5-R1); its models' slugs start
	// with it (WP5-R13).
	if def, ok := body["definition"].(map[string]any); ok && strings.HasPrefix(kind, "llm.provider.") && wp5Def(body, "slug") == "" {
		def["slug"] = strings.ToLower(name)
	}

	st.next++
	id := fmt.Sprintf("9a1c7e52-0000-4000-8000-0000000d%04d", st.next)
	now := time.Now().UTC().Format(time.RFC3339Nano) // gctl reads an old creationDate as "exists"
	o := map[string]any{
		"id": id, "sourceKind": kind, "environmentId": "DEFAULT", "organizationId": "DEFAULT",
		"creationDate": now, "updateDate": now, "definition": body["definition"],
	}
	st.objs[id] = o

	return wp5JSON(http.StatusCreated, o)
}

// find returns a live source by id; the caller holds st.mu.
func (st *wp5SourceStore) find(id string) (map[string]any, bool) {
	if st.gone[id] {
		return nil, false
	}

	if o, ok := st.objs[id]; ok {
		return o, true
	}

	for _, s := range st.base {
		if s["id"] == id {
			return s, true
		}
	}

	return nil, false
}

// get answers a source; an id the fake never saw keeps the recorded answer.
func (st *wp5SourceStore) get(r *http.Request) Response {
	id := wp5LastSeg(r)

	st.mu.Lock()
	defer st.mu.Unlock()

	if o, ok := st.find(id); ok {
		return wp5JSON(http.StatusOK, o)
	}

	if st.gone[id] {
		return wp5Plain(http.StatusNotFound, "not found")
	}

	return Fixture("aim.catalog.source")(r)
}

func (st *wp5SourceStore) remove(r *http.Request) Response {
	id := wp5LastSeg(r)

	st.mu.Lock()

	if st.gone[id] {
		st.mu.Unlock()

		return wp5Plain(http.StatusNotFound, "not found")
	}

	delete(st.objs, id)
	delete(st.runs, id)
	st.gone[id] = true
	st.mu.Unlock()

	// A source delete removes its models (WP5-R1); lock order: catalog,
	// then sources, so the source lock is released first.
	c := st.catalog
	c.mu.Lock()
	defer c.mu.Unlock()

	for mid, o := range c.objs {
		if o["kind"] == "model" && o["sourceId"] == id {
			delete(c.objs, mid)
			c.gone[mid] = true
		}
	}

	return Response{Status: http.StatusNoContent}
}

func (st *wp5SourceStore) sync(r *http.Request) Response {
	segs := split(r.URL.EscapedPath())
	id := segs[len(segs)-2]

	st.mu.Lock()
	defer st.mu.Unlock()

	s, ok := st.find(id)
	if !ok {
		if st.gone[id] {
			return wp5Plain(http.StatusNotFound, "not found")
		}

		return Response{Status: http.StatusAccepted, Body: []byte(`{"runId":"9a1c7e52-0000-4000-8000-0000000000bb"}`)}
	}

	if kind, _ := s["sourceKind"].(string); !strings.HasPrefix(kind, "agent.provider.") {
		return wp5Error(http.StatusBadRequest, "source.not-agent-provider", "the source is not an agent-provider source")
	}

	st.next++
	runID := fmt.Sprintf("9a1c7e52-0000-4000-8000-0000000e%04d", st.next)
	st.runs[id] = append(st.runs[id], map[string]any{
		"id": runID, "outcome": "FAILED", "trigger": "Manual", "startedAt": "2026-01-01T00:00:00Z",
		"finishedAt": "2026-01-01T00:00:01Z", "durationMillis": 1000, "progress": map[string]any{}, "counters": map[string]any{"failed": 0},
		"failureMessage": "synthetic: the fake reaches no agent provider",
	})

	return wp5JSON(http.StatusAccepted, map[string]any{"runId": runID})
}

// uploadSkill creates a skill from a multipart package upload.
func (st *wp5SourceStore) uploadSkill(r *http.Request) Response {
	name, desc, content, ok := wp5SkillManifest(r)
	if !ok {
		return wp5Error(http.StatusBadRequest, "skill.package.invalid", "the package needs one SKILL.md with a name")
	}

	c := st.catalog

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.taken("skill", "", name) {
		return wp5Plain(http.StatusInternalServerError, "duplicate key")
	}

	c.next++
	id := fmt.Sprintf("9a1c7e52-0000-4000-8000-0000000c%04d", c.next)
	o := map[string]any{
		"id": id, "kind": "skill", "entityId": "skill." + name, "slug": name, "sourceId": "9a1c7e52-0000-4000-8000-0000000000ac",
		"sourceKind": "manual", "environmentId": "DEFAULT", "organizationId": "DEFAULT",
		"creationDate": "2026-01-01T00:00:00Z", "updateDate": "2026-01-01T00:00:00Z",
		"definition": map[string]any{"name": name, "description": desc, "content": content, "packageRef": "skills/" + id + ".zip"},
	}
	c.objs[id] = o

	return wp5JSON(http.StatusCreated, o)
}

// wp5SkillManifest reads the name, description and body of the one
// SKILL.md of a multipart skill upload.
func wp5SkillManifest(r *http.Request) (name, desc, content string, ok bool) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return "", "", "", false
	}

	part, err := multipart.NewReader(r.Body, params["boundary"]).NextPart()
	if err != nil || part.FormName() != "file" {
		return "", "", "", false
	}

	pkg, err := io.ReadAll(io.LimitReader(part, 10<<20))
	if err != nil {
		return "", "", "", false
	}

	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		return "", "", "", false
	}

	for _, f := range zr.File {
		if path.Base(f.Name) != "SKILL.md" {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return "", "", "", false
		}

		text, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		_ = rc.Close()

		head, body, found := strings.Cut(strings.TrimPrefix(string(text), "---\n"), "\n---\n")
		if !found {
			return "", "", "", false
		}

		for _, l := range strings.Split(head, "\n") {
			k, v, _ := strings.Cut(l, ":")

			switch strings.TrimSpace(k) {
			case "name":
				name = strings.TrimSpace(v)
			case "description":
				desc = strings.TrimSpace(v)
			}
		}

		return name, desc, strings.TrimSpace(body), name != ""
	}

	return "", "", "", false
}

// SkillUpload builds the multipart body of a skill upload (part "file", a
// zip with one SKILL.md naming the skill) and its Content-Type, for tests
// that seed a skill into the fake (gctl ships no skill upload, 07 §14).
func SkillUpload(name, description, body string) (contentType string, payload []byte) {
	var pkg bytes.Buffer

	zw := zip.NewWriter(&pkg)
	w, _ := zw.Create(name + "/SKILL.md")
	_, _ = fmt.Fprintf(w, "---\nname: %s\ndescription: %s\n---\n%s\n", name, description, body)
	_ = zw.Close()

	var buf bytes.Buffer

	mw := multipart.NewWriter(&buf)
	part, _ := mw.CreateFormFile("file", "skill.zip")
	_, _ = part.Write(pkg.Bytes())
	_ = mw.Close()

	return mw.FormDataContentType(), buf.Bytes()
}
