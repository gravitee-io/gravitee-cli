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

package apply

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
)

const (
	autoBase = "/automation/organizations/DEFAULT/environments/DEFAULT/"
	gammaEnv = "/gamma/organizations/DEFAULT/environments/DEFAULT/"
	v2Base   = "/management/v2/organizations/DEFAULT/environments/DEFAULT/"
)

// memStack is an in-memory stand-in for the Automation API and the module
// collections the reconcile kinds use. It answers like the 4.14.3 server:
// 404 hrid.notFound for an absent hrid, 200 with the stored state on PUT, a
// dryRun PUT stores nothing, and severe findings come back as 200
// errors{severe} when a body has "x-severe".
type memStack struct {
	objects map[string]map[string]any // Automation key ("apis/h") → state
	modules map[string][]map[string]any
	edge    map[string]any
	// validated holds the bodies posted to the edge _validate route.
	validated []map[string]any
	// etags holds the If-Match values of the conditional PUTs.
	etags []string
	// failGet answers a GET of this Automation key ("apis/h") with a 500.
	failGet map[string]bool
	seq     int
	mu      sync.Mutex
}

func newMemStack() *memStack {
	return &memStack{objects: map[string]map[string]any{}, modules: map[string][]map[string]any{},
		edge: map[string]any{"gatewayUrl": "https://gw.example.com", "reactorUrl": "https://reactor.example.com",
			"proxy": map[string]any{"apps": []any{}, "dnsDomains": []any{}, "routes": []any{}}}}
}

func notFound() error {
	return client.MapHTTPError(404, []byte(`{"httpStatus":404,"message":"no","technicalCode":"hrid.notFound","parameters":{},"details":[]}`))
}

func splitQuery(p string) (string, string) {
	path, q, _ := strings.Cut(p, "?")

	return path, q
}

func toMap(body any) map[string]any {
	b, _ := json.Marshal(body)

	var m map[string]any
	_ = json.Unmarshal(b, &m)

	return m
}

func (s *memStack) Get(p string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, _ := splitQuery(p)

	switch {
	case strings.HasPrefix(path, autoBase):
		if s.failGet[strings.TrimPrefix(path, autoBase)] {
			return nil, client.MapHTTPError(500, []byte(`{"httpStatus":500,"message":"boom"}`))
		}

		obj, ok := s.objects[strings.TrimPrefix(path, autoBase)]
		if !ok {
			return nil, notFound()
		}

		return json.Marshal(obj)
	case path == v2Base+"apis":
		var data []any

		for k, o := range s.objects {
			if strings.HasPrefix(k, "apis/") && strings.Count(k, "/") == 1 {
				data = append(data, map[string]any{"id": o["id"], "name": o["name"]})
			}
		}

		return json.Marshal(map[string]any{"data": data, "pagination": map[string]any{"totalCount": len(data), "perPage": 100}})
	case strings.HasSuffix(path, "/modules/edge/configuration"):
		if s.edge == nil {
			// An environment with no edge configuration yet (4.14 answer).
			return nil, client.MapHTTPError(404, []byte(`{"httpStatus":404,"message":"No edge configuration for environment DEFAULT"}`))
		}

		return json.Marshal(s.edge)
	}

	return s.getModule(path)
}

func (s *memStack) getModule(path string) ([]byte, error) {
	rel := strings.TrimPrefix(path, gammaEnv)

	if items, ok := s.modules[rel]; ok || isCollection(rel) {
		if strings.HasSuffix(rel, "guardrails") {
			items = guardrailSummaries(items)
		}

		return json.Marshal(map[string]any{"data": items, "pagination": map[string]any{"totalCount": len(items), "perPage": 100}})
	}

	coll, id := rel[:strings.LastIndex(rel, "/")], rel[strings.LastIndex(rel, "/")+1:]
	for _, it := range s.modules[coll] {
		if it["id"] == id {
			return json.Marshal(it)
		}
	}

	return nil, client.MapHTTPError(404, []byte(`{"message":"not found"}`))
}

func isCollection(rel string) bool {
	for _, c := range []string{"auth-profiles", "providers", "guardrails", "workflow-tools", "ai-workspaces"} {
		if strings.HasSuffix(rel, c) || strings.HasSuffix(rel, "/budgets") {
			return true
		}
	}

	return false
}

func (s *memStack) Put(p string, body any) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, q := splitQuery(p)
	m := toMap(body)

	if strings.HasPrefix(path, autoBase) {
		if _, sev := m["x-severe"]; sev {
			return json.Marshal(map[string]any{"hrid": m["hrid"], "errors": map[string]any{"severe": []any{"$.x: bad value"}, "warning": []any{}}})
		}

		key := strings.TrimPrefix(path, autoBase) + "/" + fmt.Sprint(m["hrid"])

		state := map[string]any{"id": "id-" + fmt.Sprint(m["hrid"]), "crossId": "x", "environmentId": "DEFAULT"}
		for k, v := range m {
			state[k] = v
		}

		if !strings.Contains(q, "dryRun=true") {
			s.objects[key] = state
		}

		return json.Marshal(state)
	}

	if strings.HasSuffix(path, "/modules/edge/configuration") {
		s.edge = m

		return json.Marshal(m)
	}

	return s.putModule(path, m)
}

// guardrailSummaries is the live list shape of {GAMMA}/guardrails: no
// policies, resources or version (only the detail has them).
func guardrailSummaries(items []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(items))

	for _, it := range items {
		c := map[string]any{}

		for k, v := range it {
			if k != "policies" && k != "resources" && k != "version" {
				c[k] = v
			}
		}

		out = append(out, c)
	}

	return out
}

// PutIfMatch is the conditional PUT of a guardrail: the entity tag must
// be the stored version, quoted; the version then grows.
func (s *memStack) PutIfMatch(p string, body any, etag string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.etags = append(s.etags, etag)
	rel := strings.TrimPrefix(p, gammaEnv)
	coll, id := rel[:strings.LastIndex(rel, "/")], rel[strings.LastIndex(rel, "/")+1:]

	for i, it := range s.modules[coll] {
		if it["id"] != id {
			continue
		}

		if want := fmt.Sprintf("%q", fmt.Sprint(it["version"])); etag != want {
			return nil, client.MapHTTPError(412, []byte(`{"message":"version mismatch"}`))
		}

		m := toMap(body)
		m["id"] = id
		v, _ := it["version"].(int)
		m["version"] = v + 1
		s.modules[coll][i] = m

		return json.Marshal(m)
	}

	return nil, client.MapHTTPError(404, nil)
}

func (s *memStack) putModule(path string, m map[string]any) ([]byte, error) {
	rel := strings.TrimPrefix(path, gammaEnv)
	coll, id := rel[:strings.LastIndex(rel, "/")], rel[strings.LastIndex(rel, "/")+1:]

	if strings.HasSuffix(coll, "guardrails") {
		return nil, client.MapHTTPError(428, []byte(`{"message":"If-Match is required"}`))
	}

	if strings.Contains(coll, "/providers/") && strings.HasSuffix(coll, "/models") {
		pcoll := coll[:strings.Index(coll, "/providers/")+len("/providers")]
		for _, prov := range s.modules[pcoll] {
			models, _ := prov["models"].([]any)
			for _, mv := range models {
				if mm, _ := mv.(map[string]any); mm["id"] == id {
					mm["pricingOverride"] = m["pricingOverride"]

					return json.Marshal(mm)
				}
			}
		}

		return nil, client.MapHTTPError(404, nil)
	}

	if strings.HasSuffix(coll, "providers") {
		if err := providerView(m); err != nil {
			return nil, err
		}
	}

	for i, it := range s.modules[coll] {
		if it["id"] == id {
			m["id"] = id
			s.withModelIDs(m)
			s.modules[coll][i] = m

			return json.Marshal(m)
		}
	}

	return nil, client.MapHTTPError(404, nil)
}

// providerView stores a provider write as the server reads it back: an
// anthropic connection needs anthropicVersion (400 when blank) and reads
// it back as apiVersion, without anthropicVersion, as the server does.
func providerView(m map[string]any) error {
	conn, _ := m["connection"].(map[string]any)
	if conn == nil || conn["type"] != "anthropic" {
		return nil
	}

	v, _ := conn["anthropicVersion"].(string)
	if v == "" {
		return client.MapHTTPError(400, []byte(`{"httpStatus":400,"message":"connection.anthropicVersion: must not be blank","technicalCode":"validation"}`))
	}

	delete(conn, "anthropicVersion")
	conn["apiVersion"] = v

	return nil
}

func (s *memStack) withModelIDs(m map[string]any) {
	models, _ := m["models"].([]any)
	for _, mv := range models {
		mm, _ := mv.(map[string]any)
		if mm["id"] == nil {
			s.seq++
			mm["id"] = fmt.Sprintf("model-%d", s.seq)
		}
	}
}

func (s *memStack) Post(p string, body any) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, _ := splitQuery(p)
	m := toMap(body)

	if strings.HasSuffix(path, "/configuration/_validate") {
		// The server validates the proxy section only: a whole document has
		// no apps.
		s.validated = append(s.validated, m)

		if _, ok := m["apps"]; !ok {
			return nil, client.MapHTTPError(400, []byte(`{"httpStatus":400,"message":"apps: must not be null","technicalCode":"validation"}`))
		}

		return []byte(`{"apps":[{"name":"a","routes":[{"path":"/x","outcomes":[{"id":"c1","label":"route","severity":"FAIL","status":"NOT_MET"},{"id":"c2","label":"w","severity":"WARN","status":"NOT_MET"},{"id":"c3","label":"ok","severity":"FAIL","status":"MET"}]}]}]}`), nil
	}

	rel := strings.TrimPrefix(path, gammaEnv)

	if strings.HasSuffix(rel, "providers") {
		if err := providerView(m); err != nil {
			return nil, err
		}
	}

	s.seq++
	m["id"] = fmt.Sprintf("obj-%d", s.seq)
	s.withModelIDs(m)

	if strings.HasSuffix(rel, "guardrails") {
		m["version"] = 0
	}
	s.modules[rel] = append(s.modules[rel], m)

	return json.Marshal(m)
}

func (s *memStack) Patch(string, any) ([]byte, error) { return nil, fmt.Errorf("no patch") }

func (s *memStack) Delete(p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, q := splitQuery(p)

	if strings.HasPrefix(path, autoBase) {
		key := strings.TrimPrefix(path, autoBase)
		if _, ok := s.objects[key]; !ok {
			return notFound()
		}

		if !strings.Contains(q, "dryRun=true") {
			delete(s.objects, key)
		}

		return nil
	}

	rel := strings.TrimPrefix(path, gammaEnv)
	coll, id := rel[:strings.LastIndex(rel, "/")], rel[strings.LastIndex(rel, "/")+1:]

	for i, it := range s.modules[coll] {
		if it["id"] == id {
			s.modules[coll] = append(s.modules[coll][:i], s.modules[coll][i+1:]...)

			return nil
		}
	}

	return client.MapHTTPError(404, nil)
}

// engineOn builds an engine on a recording client over the stack.
func engineOn(stack *memStack) (*Engine, *client.RecordingClient) {
	rec := client.NewRecordingClient(stack)
	auto := automation.NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"})

	return NewEngine(auto), rec
}

// loadYAML writes the manifests into a temp dir and loads it.
func loadYAML(t *testing.T, files map[string]string) *Set {
	t.Helper()

	dir := t.TempDir()

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	set, err := Load([]string{dir}, nil)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	return set
}

func planOf(t *testing.T, e *Engine, set *Set) *Result {
	t.Helper()

	res := NewResult("ai apply", aicmd.Target{Context: "test", Host: "https://apim.example.com", Org: "DEFAULT", Env: "DEFAULT"})
	if err := e.Plan(set, res); err != nil {
		t.Fatalf("plan: %v", err)
	}

	return res
}

func callStrings(rec *client.RecordingClient) []string {
	var out []string
	for _, c := range rec.Calls() {
		out = append(out, c.String())
	}

	return out
}

func mutating(rec *client.RecordingClient) []string {
	var out []string
	for _, c := range rec.MutatingCalls() {
		out = append(out, c.String())
	}

	return out
}

const appYAML = `apiVersion: gravitee.io/v1alpha1
kind: Application
metadata:
  name: app-1
spec:
  hrid: app-1
  name: app-1
  description: consumer
`

const apiYAML = `kind: ApiV4Definition
hrid: llm-1
name: llm-1
version: "1.0"
type: LLM_PROXY
lifecycleState: UNPUBLISHED
listeners: [{type: HTTP, paths: [{path: /llm-1/}], entrypoints: [{type: llm-proxy}]}]
endpointGroups: [{name: default-group, type: llm-proxy, endpoints: [{name: default, type: llm-proxy}]}]
plans: [{hrid: plan-1, name: plan-1, security: {type: API_KEY}}]
`

const subYAML = `kind: Subscription
apiHrid: llm-1
hrid: sub-1
applicationHrid: app-1
planHrid: plan-1
`

func res0() aicmd.Target { return aicmd.Target{Context: "test", Org: "DEFAULT", Env: "DEFAULT"} }
