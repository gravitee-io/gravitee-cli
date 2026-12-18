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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
)

// Call is one planned request of a reconcile item (for the plan).
type Call struct {
	Method string
	Path   string
}

// Backend reads and writes one client-reconcile kind on its module API.
// At I3 the area services take this role; until then the backends below
// call the routes of the bundled 4.14.3 specs and live probes.
type Backend interface {
	// Find returns the server object with the doc's natural key and its id,
	// or nil when absent. The object is raw (compare only, never printed).
	Find(doc *Doc) (map[string]any, string, error)
	// Compare returns the view of a server object compared with the body.
	Compare(current map[string]any) map[string]any
	// Calls lists the requests an action makes.
	Calls(doc *Doc, action, id string) ([]Call, error)
	Create(doc *Doc, body map[string]any) (map[string]any, error)
	Update(doc *Doc, id string, body map[string]any) (map[string]any, error)
	Delete(doc *Doc, id string) error
	// Validate runs the server's non-persisting validation, if it has one.
	Validate(doc *Doc, body map[string]any) (automation.Findings, bool, error)
}

// NewBackends returns the reconcile backends on rest.
func NewBackends(rest automation.REST) map[string]Backend {
	aim := func() *client.PathBuilder { return rest.Module("aim") }

	return map[string]Backend{
		"AuthProfile":       &restBackend{rest: rest, kind: reconcileKindByName("AuthProfile"), coll: func() *client.PathBuilder { return aim().Lit("auth-profiles") }},
		"Provider":          &providerBackend{restBackend{rest: rest, kind: reconcileKindByName("Provider"), coll: func() *client.PathBuilder { return aim().Lit("providers") }}},
		"Guardrail":         &guardrailBackend{restBackend{rest: rest, kind: reconcileKindByName("Guardrail"), coll: func() *client.PathBuilder { return rest.Gamma().Lit("guardrails") }}},
		"WorkflowTool":      &restBackend{rest: rest, kind: reconcileKindByName("WorkflowTool"), coll: func() *client.PathBuilder { return aim().Lit("workflow-tools") }},
		"EdgeConfiguration": &edgeBackend{rest: rest},
	}
}

// restBackend is a name-keyed collection with POST create, PUT /{id} update
// and DELETE /{id}, listed as {data,pagination}.
type restBackend struct {
	rest automation.REST
	kind *ReconcileKind
	coll func() *client.PathBuilder
}

func (b *restBackend) list() ([]map[string]any, error) {
	base, err := b.coll().Build()
	if err != nil {
		return nil, err
	}

	fetch := func(q url.Values) ([]byte, error) {
		return b.rest.GetUnredacted(base + "?" + q.Encode())
	}

	page, err := gamma.FetchAll(fetch, gamma.AIMPage{}, 100, gamma.FetchAllCap)
	if err != nil {
		return nil, err
	}

	if page.Truncated {
		return nil, fmt.Errorf("%s list truncated at %d items: cannot tell whether the object exists", b.kind.Name, len(page.Items))
	}

	out := make([]map[string]any, 0, len(page.Items))

	for _, raw := range page.Items {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			out = append(out, m)
		}
	}

	return out, nil
}

func (b *restBackend) Find(doc *Doc) (map[string]any, string, error) {
	items, err := b.list()
	if err != nil {
		return nil, "", err
	}

	var found map[string]any

	for _, it := range items {
		if v, _ := it[b.kind.KeyField].(string); v == doc.Hrid {
			if found != nil {
				return nil, "", fmt.Errorf("%d or more %s objects share %s %q: apply cannot pick one", 2, b.kind.Name, b.kind.KeyField, doc.Hrid)
			}

			found = it
		}
	}

	if found == nil {
		return nil, "", nil
	}

	id, _ := found["id"].(string)

	return found, id, nil
}

func (b *restBackend) Compare(current map[string]any) map[string]any { return current }

func (b *restBackend) itemPath(id string) (string, error) {
	return b.coll().ID(id).Build()
}

func (b *restBackend) Calls(_ *Doc, action, id string) ([]Call, error) {
	switch action {
	case ActionCreate:
		p, err := b.coll().Build()

		return []Call{{Method: "POST", Path: p}}, err
	case ActionUpdate:
		p, err := b.itemPath(id)

		return []Call{{Method: "PUT", Path: p}}, err
	case ActionDelete:
		p, err := b.itemPath(id)

		return []Call{{Method: "DELETE", Path: p}}, err
	}

	return nil, nil
}

func decodeObject(body []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return map[string]any{}
	}

	return m
}

func (b *restBackend) Create(_ *Doc, body map[string]any) (map[string]any, error) {
	p, err := b.coll().Build()
	if err != nil {
		return nil, err
	}

	resp, err := b.rest.PostUnredacted(p, body)
	if err != nil {
		return nil, err
	}

	return decodeObject(resp), nil
}

func (b *restBackend) Update(_ *Doc, id string, body map[string]any) (map[string]any, error) {
	p, err := b.itemPath(id)
	if err != nil {
		return nil, err
	}

	send := map[string]any{}

	for k, v := range body {
		if !contains(b.kind.WriteOnly, k) {
			send[k] = v
		}
	}

	resp, err := b.rest.PutUnredacted(p, send)
	if err != nil {
		return nil, err
	}

	return decodeObject(resp), nil
}

func (b *restBackend) Delete(_ *Doc, id string) error {
	p, err := b.itemPath(id)
	if err != nil {
		return err
	}

	return b.rest.Delete(p)
}

func (b *restBackend) Validate(*Doc, map[string]any) (automation.Findings, bool, error) {
	return automation.Empty(), false, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}

	return false
}

// writeShaper is a backend whose read shape differs from its write shape:
// WriteShape maps a manifest body or a read object onto the write shape, so
// apply writes that shape and compares both sides in it (a read-back of
// what apply wrote is then a noop).
type writeShaper interface {
	WriteShape(m map[string]any) map[string]any
}

// providerBackend adds the models[].pricingOverride writes (PUT
// {AIM}/providers/{pid}/models/{id} {pricingOverride}), compares models
// by name, and writes and compares the connection in its write shape
// (gamma.ProviderWriteConnection: an anthropic connection reads back its
// version as apiVersion but is written with anthropicVersion).
type providerBackend struct{ restBackend }

func (b *providerBackend) Compare(current map[string]any) map[string]any {
	return withModelsByName(b.WriteShape(current))
}

func (b *providerBackend) WriteShape(m map[string]any) map[string]any {
	return gamma.ProviderWriteShape(m)
}

func withModelsByName(m map[string]any) map[string]any {
	return sortByName(m, "models")
}

// sortByName returns a copy of m whose listed keys hold their list sorted
// by each element's name.
func sortByName(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}

	for _, key := range keys {
		if list, ok := m[key].([]any); ok {
			sorted := append([]any(nil), list...)
			sort.SliceStable(sorted, func(i, j int) bool { return nameOf(sorted[i]) < nameOf(sorted[j]) })
			out[key] = sorted
		}
	}

	return out
}

func nameOf(v any) string {
	m, _ := v.(map[string]any)
	s, _ := m["name"].(string)

	return s
}

// stripPricing returns the provider body without pricingOverride (the
// provider PUT keeps a stored override when it is omitted) and the
// overrides by model name.
func stripPricing(body map[string]any) (map[string]any, map[string]any) {
	out := map[string]any{}
	for k, v := range body {
		out[k] = v
	}

	prices := map[string]any{}

	models, _ := body["models"].([]any)
	stripped := make([]any, 0, len(models))

	for _, mv := range models {
		m, _ := mv.(map[string]any)
		c := map[string]any{}

		for k, v := range m {
			if k == "pricingOverride" {
				prices[nameOf(m)] = v

				continue
			}

			c[k] = v
		}

		stripped = append(stripped, c)
	}

	if models != nil {
		out["models"] = stripped
	}

	return out, prices
}

func (b *providerBackend) Create(doc *Doc, body map[string]any) (map[string]any, error) {
	plain, prices := stripPricing(b.WriteShape(body))

	state, err := b.restBackend.Create(doc, plain)
	if err != nil {
		return nil, err
	}

	return state, b.writePrices(state, prices)
}

func (b *providerBackend) Update(doc *Doc, id string, body map[string]any) (map[string]any, error) {
	plain, prices := stripPricing(b.WriteShape(body))

	state, err := b.restBackend.Update(doc, id, plain)
	if err != nil {
		return nil, err
	}

	if sid, _ := state["id"].(string); sid == "" {
		state["id"] = id
	}

	return state, b.writePrices(state, prices)
}

func (b *providerBackend) writePrices(state map[string]any, prices map[string]any) error {
	pid, _ := state["id"].(string)
	if len(prices) == 0 {
		return nil
	}

	if pid == "" {
		return errors.New("the provider answer has no id: cannot set model prices")
	}

	models, _ := state["models"].([]any)

	for _, name := range sortedKeys(prices) {
		mid := ""

		for _, mv := range models {
			if nameOf(mv) == name {
				m, _ := mv.(map[string]any)
				mid, _ = m["id"].(string)
			}
		}

		if mid == "" {
			return fmt.Errorf("model %q is not in the provider answer: cannot set its price", name)
		}

		p, err := b.coll().ID(pid).Lit("models").ID(mid).Build()
		if err != nil {
			return err
		}

		if _, err := b.rest.PutUnredacted(p, map[string]any{"pricingOverride": prices[name]}); err != nil {
			return err
		}
	}

	return nil
}

func (b *providerBackend) Calls(doc *Doc, action, id string) ([]Call, error) {
	calls, err := b.restBackend.Calls(doc, action, id)
	if err != nil || action == ActionDelete {
		return calls, err
	}

	_, prices := stripPricing(doc.Body)
	for _, name := range sortedKeys(prices) {
		calls = append(calls, Call{Method: "PUT", Path: "…/models/{" + name + "}"})
	}

	return calls, nil
}

// guardrailBackend is {GAMMA}/guardrails. Two things differ from
// restBackend: a list item has no policies, resources or version, so Find
// reads the detail of the matching item; and a PUT without If-Match
// answers 428, so Update sends the version of a fresh read as the entity
// tag (the GET ETag is that version, quoted). A guardrail changed by
// someone else between the read and the PUT is refused by the server (the
// entity tag no longer matches): apply reports a failed item, never a
// blind overwrite.
type guardrailBackend struct{ restBackend }

func (b *guardrailBackend) detail(id string) (map[string]any, error) {
	p, err := b.itemPath(id)
	if err != nil {
		return nil, err
	}

	body, err := b.rest.GetUnredacted(p)
	if err != nil {
		return nil, err
	}

	return decodeObject(body), nil
}

func (b *guardrailBackend) Find(doc *Doc) (map[string]any, string, error) {
	_, id, err := b.restBackend.Find(doc)
	if err != nil || id == "" {
		return nil, "", err
	}

	current, err := b.detail(id)
	if err != nil {
		return nil, "", err
	}

	return current, id, nil
}

// guardrailETag is the If-Match value of a guardrail detail: its version,
// quoted (the GET ETag has the same form).
func guardrailETag(current map[string]any) (string, error) {
	v, ok := current["version"].(float64)
	if !ok || v < 0 || v != float64(int64(v)) {
		return "", errors.New("the guardrail has no version: cannot send the conditional update (If-Match) the server requires")
	}

	return fmt.Sprintf("%q", fmt.Sprint(int64(v))), nil
}

func (b *guardrailBackend) Update(doc *Doc, id string, body map[string]any) (map[string]any, error) {
	current, err := b.detail(id)
	if err != nil {
		return nil, err
	}

	etag, err := guardrailETag(current)
	if err != nil {
		return nil, err
	}

	p, err := b.itemPath(id)
	if err != nil {
		return nil, err
	}

	resp, err := b.rest.PutIfMatchUnredacted(p, body, etag)
	if err != nil {
		return nil, err
	}

	return decodeObject(resp), nil
}

// edgeBackend is the singleton edge configuration: GET/PUT
// {EDGE}/configuration, with POST …/_validate as its dry run. An
// environment with none yet answers the GET with 404 "No edge
// configuration for environment …": the plan is then a create, whose PUT
// is the first save (as `edge config apply` does it), after which
// gatewayUrl and reactorUrl lock. It is never deleted, and never written
// live in e2e.
type edgeBackend struct {
	rest automation.REST
}

func (b *edgeBackend) path() (string, error) {
	return b.rest.Module("edge").Lit("configuration").Build()
}

func (b *edgeBackend) Find(*Doc) (map[string]any, string, error) {
	p, err := b.path()
	if err != nil {
		return nil, "", err
	}

	body, err := b.rest.GetUnredacted(p)
	if err != nil {
		if noEdgeConfiguration(err) {
			return nil, "", nil
		}

		return nil, "", err
	}

	return decodeObject(body), singletonKey, nil
}

// noEdgeConfiguration holds for the 404 of an environment that has no edge
// configuration yet; any other 404 (no edge module, a wrong path) stays an
// error.
func noEdgeConfiguration(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound &&
		strings.Contains(strings.ToLower(string(apiErr.Body)), "no edge configuration")
}

// edgeFirstSave is the tier reason of an EdgeConfiguration create.
const edgeFirstSave = "no edge configuration exists yet: this is its first save, and gatewayUrl and reactorUrl lock after it"

func (b *edgeBackend) Compare(current map[string]any) map[string]any { return current }

func (b *edgeBackend) Calls(_ *Doc, action, _ string) ([]Call, error) {
	if action != ActionUpdate && action != ActionCreate {
		return nil, nil
	}

	p, err := b.path()

	return []Call{{Method: "PUT", Path: p}}, err
}

// Create is the first save of an environment with no edge configuration:
// the PUT of the whole document, as `edge config apply` sends it.
func (b *edgeBackend) Create(_ *Doc, body map[string]any) (map[string]any, error) {
	p, err := b.path()
	if err != nil {
		return nil, err
	}

	resp, err := b.rest.PutUnredacted(p, body)
	if err != nil {
		return nil, err
	}

	return decodeObject(resp), nil
}

// lockedEdgeKeys lock after the first save: `edge config apply` refuses
// to change them (exit 2), and so does apply.
var lockedEdgeKeys = []string{"gatewayUrl", "reactorUrl"}

// checkEdgeURLLock refuses an EdgeConfiguration that changes a locked URL
// already set, before any write (exit 2), as `edge config apply` does.
func checkEdgeURLLock(d *Doc, current, body map[string]any) error {
	if d.Kind != "EdgeConfiguration" || current == nil {
		return nil
	}

	for _, k := range lockedEdgeKeys {
		was, _ := current[k].(string)
		if was == "" {
			continue
		}

		if v, set := body[k]; set && v != was {
			return clierr.Usage("%s: the manifest changes %s, which is locked after the first save", d.Source, k).
				WithHint("keep " + k + " as 'gctl ai edge config get' shows it, or drop it from the manifest")
		}
	}

	return nil
}

// edgeDocument is the PUT body: the manifest with the locked URLs of the
// current configuration filled in when it omits them (as `edge config
// apply` does).
func edgeDocument(current, body map[string]any) map[string]any {
	doc := make(map[string]any, len(body)+len(lockedEdgeKeys))
	for k, v := range body {
		doc[k] = v
	}

	for _, k := range lockedEdgeKeys {
		if _, set := doc[k]; !set && current[k] != nil {
			doc[k] = current[k]
		}
	}

	return doc
}

func (b *edgeBackend) Update(doc *Doc, _ string, body map[string]any) (map[string]any, error) {
	p, err := b.path()
	if err != nil {
		return nil, err
	}

	current, _, err := b.Find(doc)
	if err != nil {
		return nil, err
	}

	if lerr := checkEdgeURLLock(doc, current, body); lerr != nil {
		return nil, lerr
	}

	resp, err := b.rest.PutUnredacted(p, edgeDocument(current, body))
	if err != nil {
		return nil, err
	}

	return decodeObject(resp), nil
}

func (b *edgeBackend) Delete(*Doc, string) error {
	return errors.New("the edge configuration is a singleton and cannot be deleted")
}

// Validate posts the draft's proxy section ({apps,dnsDomains,routes}) to
// {EDGE}/configuration/_validate (non-persisting, G0-nonpersist): the
// server validates the proxy section, not the whole document, and answers
// 400 "apps must not be null" to a whole document. A manifest without a
// proxy section has nothing to validate. The answer has the shape of the
// recorded GET …/configuration/validation:
// apps[].routes[].outcomes[{id,label,severity,status}]. An outcome with
// severity FAIL and status NOT_MET is severe; any other NOT_MET
// outcome is a warning.
func (b *edgeBackend) Validate(_ *Doc, body map[string]any) (automation.Findings, bool, error) {
	proxy, ok := body["proxy"]
	if !ok || proxy == nil {
		return automation.Empty(), false, nil
	}

	p, err := b.rest.Module("edge").Lit("configuration", "_validate").Build()
	if err != nil {
		return automation.Findings{}, true, err
	}

	resp, err := b.rest.PostUnredacted(p, proxy)
	if err != nil {
		if f, ok := automation.ParseError(err); ok {
			return f, true, nil
		}

		return automation.Findings{}, true, err
	}

	return edgeFindings(resp), true, nil
}

type edgeOutcome struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
}

func edgeFindings(resp []byte) automation.Findings {
	out := automation.Empty()

	var doc struct {
		Apps []struct {
			Name   string `json:"name"`
			Routes []struct {
				Path     string        `json:"path"`
				Outcomes []edgeOutcome `json:"outcomes"`
			} `json:"routes"`
		} `json:"apps"`
	}

	if json.Unmarshal(resp, &doc) != nil {
		return out
	}

	for _, app := range doc.Apps {
		for _, r := range app.Routes {
			for _, o := range r.Outcomes {
				if o.Status != "NOT_MET" {
					continue
				}

				msg := automation.CleanFinding(app.Name + " " + r.Path + ": " + o.ID + " " + o.Label)
				if o.Severity == "FAIL" {
					out.Severe = append(out.Severe, msg)
				} else {
					out.Warning = append(out.Warning, msg)
				}
			}
		}
	}

	return out
}
