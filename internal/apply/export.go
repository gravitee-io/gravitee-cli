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
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// statusFields are server-managed (readOnly) fields an export drops, so the
// manifest applies back as a noop.
var statusFields = []string{"id", "crossId", "environmentId", "organizationId", "errors", "primaryOwner", "startingAt"}

// Export is an exported object: its kind, natural key and redacted body,
// plus warnings naming what cannot round-trip.
type Export struct {
	Body       map[string]any
	Kind       string
	APIVersion string
	Key        string
	Warnings   []string
	// Notes travel with a GKO manifest as the NoteAnnotation (apply
	// ignores metadata annotations): what a reader of the file must know.
	Notes []string
}

// NoteAnnotation is the metadata annotation that carries an export's notes.
const NoteAnnotation = "gctl.gravitee.io/export-note"

// Manifest renders the export as a GKO-compatible manifest ("gko") or a
// bare spec ("spec").
func (x *Export) Manifest(format string) map[string]any {
	if format == "spec" {
		out := map[string]any{"kind": x.Kind}
		if x.APIVersion == GctlAPIVersion {
			out["apiVersion"] = x.APIVersion
		}

		for k, v := range x.Body {
			out[k] = v
		}

		return out
	}

	meta := map[string]any{"name": x.Key}
	if len(x.Notes) > 0 {
		meta["annotations"] = map[string]any{NoteAnnotation: strings.Join(x.Notes, " ")}
	}

	return map[string]any{
		"apiVersion": x.APIVersion, "kind": x.Kind,
		"metadata": meta, "spec": x.Body,
	}
}

func strip(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}

	for k, v := range m {
		if !contains(keys, k) {
			out[k] = v
		}
	}

	return out
}

// maskedWarnings replaces every masked value of body (the mask, or a value
// that contains it, or the bullets of an encrypted value) with a
// valueFrom.env placeholder named after the object (placeholderEnv), so the
// export loads and applies once that variable is set, and names each one
// in a warning.
func maskedWarnings(kind, key string, body map[string]any) []string {
	var out []string

	replaceStrings(body, "", func(path, v string) any {
		if !redact.ContainsMask(v) && v != bulletMask {
			return nil
		}

		env := placeholderEnv(kind, key, path)
		out = append(out, path+" is masked: the export reads it from valueFrom.env "+env+
			"; set that variable (or put a secret:// reference there) before applying")

		return map[string]any{"valueFrom": map[string]any{"env": env}}
	})

	return out
}

var (
	envUnsafe = regexp.MustCompile(`[^A-Z0-9]+`)
	camelCase = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

const (
	// PlaceholderPrefix starts every export placeholder variable. A
	// SECRET_ variable belongs to one object: apply refuses one that feeds
	// two (checkPlaceholders).
	PlaceholderPrefix = "SECRET_"
	// maxEnvName caps a placeholder variable name.
	maxEnvName = 120
)

// placeholderEnv names the variable a masked path of one object is read
// from: SECRET_<KIND>_<KEY>_<PATH>, e.g.
// SECRET_MCP_PROXY_ORDERS_PROXY_UPSTREAMAUTH_TOKEN, so two exported objects
// never share one. A name longer than maxEnvName is cut and ends with a
// hash of the full name, which keeps it unique. It never starts with
// GCTL_ (a manifest may not read gctl's own settings).
func placeholderEnv(kind, key, path string) string {
	name := PlaceholderPrefix + envPart(camelCase.ReplaceAllString(kind, "${1}_${2}"))

	for _, part := range []string{key, path} {
		if p := envPart(part); p != "" {
			name += "_" + p
		}
	}

	if len(name) > maxEnvName {
		sum := sha256.Sum256([]byte(name))
		name = strings.TrimRight(name[:maxEnvName-9], "_") + "_" + strings.ToUpper(hex.EncodeToString(sum[:4]))
	}

	return name
}

func envPart(s string) string {
	return strings.Trim(envUnsafe.ReplaceAllString(strings.ToUpper(s), "_"), "_")
}

// checkPlanRefs refuses a Subscription whose planHrid names no plan of
// an API declared in the same set (the server would refuse it on apply,
// after the earlier items were written).
func checkPlanRefs(docs []*Doc) error {
	apis := map[string]*Doc{}

	for _, d := range docs {
		if d.Kind == "ApiV4Definition" {
			apis[d.Hrid] = d
		}
	}

	for _, d := range docs {
		plan, _ := d.Body["planHrid"].(string)
		api := apis[d.Parent]

		if d.Kind != "Subscription" || api == nil || plan == "" || strings.HasPrefix(plan, "${") || planByHrid(api.Body, plan) != nil {
			continue
		}

		var have []string

		plans, _ := api.Body["plans"].([]any)
		for _, p := range plans {
			if pm, _ := p.(map[string]any); pm != nil {
				if h, _ := pm["hrid"].(string); h != "" {
					have = append(have, redact.Sanitize(h))
				}
			}
		}

		known := "it declares no plan with an hrid"
		if len(have) > 0 {
			known = "its plans are " + strings.Join(have, ", ")
		}

		return clierr.Usage("%s (%s) references plan %q, which %s (%s) does not declare: %s",
			d.ID(), d.Source, redact.Sanitize(plan), api.ID(), api.Source, known).
			WithHint("set planHrid to the hrid of one of the API's plans; 'gctl ai export' gives each exported plan an hrid from its name")
	}

	return nil
}

// checkPlaceholders refuses a SECRET_ placeholder that feeds more than one
// object: an export names each after its object, so a shared one comes from
// a copied manifest or from two keys that read the same once sanitised, and
// one value would reach every object that reads it.
func checkPlaceholders(docs []*Doc) error {
	seen := map[string]*Doc{}

	for _, d := range docs {
		var clash error

		walkValueFrom(d.Body, "", func(_ string, vf map[string]any) {
			env, _ := vf["env"].(string)
			if clash != nil || !strings.HasPrefix(env, PlaceholderPrefix) {
				return
			}

			if prev, ok := seen[env]; ok && prev != d {
				clash = clierr.Usage("the placeholder %s feeds both %s (%s) and %s (%s)", env,
					prev.ID(), prev.Source, d.ID(), d.Source).
					WithHint("a " + PlaceholderPrefix + " variable belongs to one object: give each object its own variable " +
						"(re-export, or rename one); to share one value on purpose, use a name that does not start with " +
						PlaceholderPrefix)

				return
			}

			seen[env] = d
		})

		if clash != nil {
			return clash
		}
	}

	return nil
}

// replaceStrings walks v and replaces each string for which fn returns a
// non-nil value.
func replaceStrings(v any, path string, fn func(path, value string) any) {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			if r, ok := replaceOne(t[k], path+"/"+escapePointer(k), fn); ok {
				t[k] = r
			}
		}
	case []any:
		for i, c := range t {
			if r, ok := replaceOne(c, path+"/"+itoa(i), fn); ok {
				t[i] = r
			}
		}
	}
}

// replaceOne returns the replacement of a string child (ok when fn gave
// one), or walks a container child in place.
func replaceOne(c any, p string, fn func(path, value string) any) (any, bool) {
	s, isString := c.(string)
	if !isString {
		replaceStrings(c, p, fn)

		return nil, false
	}

	r := fn(p, s)

	return r, r != nil
}

// stateWarning names the lifecycle state an export carries: re-applying an
// old export sets it again, restarting a proxy someone stopped since (the
// STOPPED→STARTED change plans dangerous).
func stateWarning(body map[string]any) []string {
	st, _ := body["state"].(string)
	if st == "" {
		return nil
	}

	return []string{"/state is exported as " + redact.Sanitize(st) + ": applying this manifest later sets that state again " +
		"(drop the field to keep the API's state; an McpProxy without state is STARTED)"}
}

func walkStrings(v any, path string, fn func(path, value string)) {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			walkStrings(t[k], path+"/"+escapePointer(k), fn)
		}
	case []any:
		for i, c := range t {
			walkStrings(c, path+"/"+itoa(i), fn)
		}
	case string:
		fn(path, t)
	}
}

// ExportObject reads one declared object by kind and key (hrid, or the
// natural key of a reconcile kind) and returns it redacted.
func ExportObject(auto automation.Client, kind, parent, key string) (*Export, error) {
	if k := automation.KindByName(kind); k != nil {
		if k.Nested() && parent == "" {
			return nil, clierr.Usage("%s needs --parent <%s>", kind, k.ParentField)
		}

		raw, err := auto.Get(automation.Ref{Kind: k, Parent: parent, Hrid: key})
		if err != nil {
			return nil, err
		}

		body := strip(decodeObject(raw), statusFields...)
		warnings := append(exportPlans(body), exportPages(body)...)
		warnings = append(warnings, maskedWarnings(kind, key, body)...)
		warnings = append(warnings, stateWarning(body)...)

		return &Export{Kind: kind, APIVersion: "gravitee.io/v1alpha1", Key: key, Body: body, Warnings: warnings}, nil
	}

	rk := reconcileKindByName(kind)
	if rk == nil {
		return nil, unknownKind(kind, "export")
	}

	b := NewBackends(auto.REST())[kind]

	cur, _, err := b.Find(&Doc{Kind: kind, Hrid: key, rec: rk})
	if err != nil {
		return nil, err
	}

	if cur == nil {
		return nil, clierr.NotFound("%s %q not found", kind, key)
	}

	return reconcileExport(rk, redactMap(cur)), nil
}

func redactMap(m map[string]any) map[string]any {
	r, _ := redact.Value(m).(map[string]any)

	return r
}

// reconcileFields are the fields a reconcile export keeps (the create
// bodies of live probes and specs).
var reconcileFields = map[string][]string{
	"AuthProfile":  {"name", "strategy", "serviceId"},
	"Provider":     {"name", "slug", "visibility", "connection", "models", "authProfileId"},
	"Guardrail":    {"name", "description", "phase", "apiTypes", "policies", "resources"},
	"WorkflowTool": {"name", "description", "draftArazzo", "sourceAuth"},
}

func reconcileExport(rk *ReconcileKind, cur map[string]any) *Export {
	body := map[string]any{}

	if rk.Singleton {
		body = cur
	} else {
		for _, f := range reconcileFields[rk.Name] {
			if v, ok := cur[f]; ok {
				body[f] = v
			}
		}
	}

	x := &Export{Kind: rk.Name, APIVersion: GctlAPIVersion, Key: singletonKey, Body: body}

	if !rk.Singleton {
		x.Key, _ = body[rk.KeyField].(string)
	}

	if rk.Name == "Provider" {
		body["models"] = providerModels(body["models"])
		// The connection in its write shape: an anthropic version applies
		// as anthropicVersion (the read shape says apiVersion).
		body = gamma.ProviderWriteShape(body)
		x.Body = body
	}

	if rk.Name == "AuthProfile" {
		// The server never returns credentials: the export reads the whole
		// object from one placeholder, so the manifest applies once it is set.
		env := placeholderEnv(rk.Name, x.Key, "/credentials")
		body["credentials"] = map[string]any{"valueFrom": map[string]any{"env": env}}
		x.Warnings = append(x.Warnings, "/credentials are never returned: the export reads them from valueFrom.env "+env+
			`, which holds the whole credentials object as JSON (a bearer token: {"type":"bearer","token":"<token>"}); `+
			"set that variable, or give each credentials field its own valueFrom {env|file}, before applying")
	}

	x.Warnings = append(x.Warnings, maskedWarnings(x.Kind, x.Key, body)...)

	return x
}

func providerModels(v any) any {
	list := keepFields(v, "name", "taskType", "pricingOverride")

	items, _ := list.([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		if po, ok := m["pricingOverride"].(map[string]any); ok {
			m["pricingOverride"] = strip(po, "updatedAt", "updatedBy", "updatedByName")
		}

		if m["pricingOverride"] == nil {
			delete(m, "pricingOverride")
		}
	}

	return list
}

func keepFields(v any, keys ...string) any {
	items, ok := v.([]any)
	if !ok {
		return v
	}

	out := make([]any, 0, len(items))

	for _, it := range items {
		m, _ := it.(map[string]any)
		c := map[string]any{}

		for _, k := range keys {
			if val, ok := m[k]; ok {
				c[k] = val
			}
		}

		out = append(out, c)
	}

	return out
}

// ConsoleTypes are the --from-console source types.
var ConsoleTypes = []string{"llm-proxy", "mcp-proxy", "a2a-proxy", "api", "provider", "workflow-tool", "guardrail",
	"application", "subscription", "mcp-server", "authz-policy", "authz-entity"}

// mcpProxyFields are the AimMcpProxySpec fields (aim openapi-automation).
var mcpProxyFields = []string{"entityId", "name", "description", "contextPath", "mode", "proxy", "studio",
	"state", "flowExecution", "flows", "identityProviders", "plans"}

var hridUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// hridFrom derives an hrid from a display name.
func hridFrom(name string) string {
	h := strings.Trim(hridUnsafe.ReplaceAllString(strings.ToLower(name), "-"), "-_.")
	if len(h) > 200 {
		h = strings.TrimRight(h[:200], "-_.")
	}

	return h
}

// kindHrid makes a derived hrid fit kind: a module kind (aim, authz) refuses
// a '.' in an hrid, so the export of entity id "policy.read" is keyed
// policy-read.
func kindHrid(kind, h string) string {
	if k := automation.KindByName(kind); k == nil || !k.NoDotHrid() || !strings.Contains(h, ".") {
		return h
	}

	return strings.Trim(strings.ReplaceAll(h, ".", "-"), "-_")
}

// hridWithPrefix derives an hrid from name and puts prefix before one the
// server would refuse as too short (or empty).
func hridWithPrefix(name, prefix string) string {
	h := hridFrom(name)
	if len(h) < minHrid {
		h = strings.Trim(prefix+"-"+h, "-")
	}

	return h
}

// minHrid is the shortest hrid the server accepts.
const minHrid = 3

// exportPlans gives each plan of an exported API that has no hrid one
// derived from its name (unique within the API), so a Subscription can
// reference it by planHrid, and drops the plans' source ids. It returns one
// warning naming the derived hrids.
func exportPlans(body map[string]any) []string {
	w, _ := exportPlanHrids(body)

	return w
}

// exportPlanHrids is exportPlans that also returns the hrid each source
// plan id was exported with, so a Subscription can name its plan.
func exportPlanHrids(body map[string]any) ([]string, map[string]string) {
	ids := map[string]string{}
	plans, _ := body["plans"].([]any)
	used := map[string]bool{}

	for _, p := range plans {
		if pm, _ := p.(map[string]any); pm != nil {
			if h, _ := pm["hrid"].(string); h != "" {
				used[h] = true
			}
		}
	}

	var derived []string

	for i, p := range plans {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}

		id, _ := pm["id"].(string)
		delete(pm, "id")

		if h, _ := pm["hrid"].(string); h != "" {
			ids[id] = h

			continue
		}

		name, _ := pm["name"].(string)

		base := hridWithPrefix(name, "plan")

		h := base
		for n := 2; used[h]; n++ {
			h = base + "-" + itoa(n)
		}

		used[h] = true
		pm["hrid"] = h
		ids[id] = h
		derived = append(derived, redact.Sanitize(h)+" (/plans/"+itoa(i)+")")
	}

	delete(ids, "")

	if len(derived) == 0 {
		return nil, ids
	}

	return []string{"plans without an hrid are exported with one from their name: " + strings.Join(derived, ", ") +
		"; a Subscription references a plan with planHrid"}, ids
}

// exportPages drops the source ids of an exported API's documentation
// pages (the server refuses a page id that is not one of the target API's
// pages), gives a page without an hrid one from its name (unique within
// the API), and turns a parentId into the parent page's parentHrid. It
// returns warnings naming the derived hrids and any parent left out.
func exportPages(body map[string]any) []string {
	pages, _ := body["pages"].([]any)

	derived, ids := pageHrids(pages)
	orphans := pageParents(pages, ids)

	var out []string

	if len(derived) > 0 {
		out = append(out, "pages without an hrid are exported with one from their name: "+strings.Join(derived, ", "))
	}

	if len(orphans) > 0 {
		out = append(out, "the parent folder of "+strings.Join(orphans, ", ")+
			" is not among the API's pages: the page is exported at the top level (set parentHrid to place it)")
	}

	return out
}

// pageHrids drops each page's id and crossId and gives a page without an
// hrid one from its name. It returns the derived hrids and the hrid of each
// source page id.
func pageHrids(pages []any) ([]string, map[string]string) {
	used := map[string]bool{}
	ids := map[string]string{}

	for _, p := range pages {
		if pm, _ := p.(map[string]any); pm != nil && str(pm, "hrid") != "" {
			used[str(pm, "hrid")] = true
		}
	}

	var derived []string

	for i, p := range pages {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}

		id := str(pm, "id")
		delete(pm, "id")
		delete(pm, "crossId")

		h := str(pm, "hrid")
		if h == "" {
			base := hridWithPrefix(str(pm, "name"), "page")

			h = base
			for n := 2; used[h]; n++ {
				h = base + "-" + itoa(n)
			}

			used[h] = true
			pm["hrid"] = h
			derived = append(derived, redact.Sanitize(h)+" (/pages/"+itoa(i)+")")
		}

		if id != "" {
			ids[id] = h
		}
	}

	return derived, ids
}

// pageParents turns each page's parentId into parentHrid (ids: the hrid of
// each source page id) and returns the pages whose parent is not exported.
func pageParents(pages []any, ids map[string]string) []string {
	var orphans []string

	for i, p := range pages {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}

		parent := str(pm, "parentId")
		delete(pm, "parentId")

		switch {
		case parent == "" || str(pm, "parentHrid") != "":
		case ids[parent] != "":
			pm["parentHrid"] = ids[parent]
		default:
			orphans = append(orphans, "/pages/"+itoa(i))
		}
	}

	return orphans
}

const adoptWarning = "Automation never adopts a console-made object: applying this manifest creates a second, " +
	"Automation-managed object (read-only in the console); delete or rename the original first"

// FromConsole reads a console-made object by type and id with redacted
// module GETs and translates it into a best-effort manifest. Every
// field that cannot round-trip is named in Warnings.
// parent is the API id of a subscription and is refused for other types.
func FromConsole(auto automation.Client, typ, parent, id, hrid string) (*Export, error) {
	if err := client.ValidateID(id); err != nil {
		return nil, clierr.Usage("invalid id")
	}

	if (parent != "") != (typ == "subscription") {
		if parent == "" {
			return nil, clierr.Usage("--from-console subscription needs --parent <apiId> (the id of its API)")
		}

		return nil, clierr.Usage("--parent applies to --from-console subscription only")
	}

	if err := client.ValidateID(parent); parent != "" && err != nil {
		return nil, clierr.Usage("invalid --parent id")
	}

	switch typ {
	case "llm-proxy", "a2a-proxy", "api":
		return consoleAPI(auto, typ, id, hrid)
	case "mcp-proxy":
		return consoleMcpProxy(auto, id, hrid)
	case "application", "subscription", "mcp-server", "authz-policy", "authz-entity":
		return fromConsoleObject(auto, typ, parent, id, hrid)
	}

	rest := auto.REST()
	aim := rest.Module("aim")

	paths := map[string]struct {
		kind string
		path func() (string, error)
	}{
		"provider":      {"Provider", func() (string, error) { return aim.Lit("providers").ID(id).Build() }},
		"workflow-tool": {"WorkflowTool", func() (string, error) { return aim.Lit("workflow-tools").ID(id).Build() }},
		"guardrail":     {"Guardrail", func() (string, error) { return rest.Gamma().Lit("guardrails").ID(id).Build() }},
	}

	src, ok := paths[typ]
	if !ok {
		return nil, clierr.Usage("unknown --from-console type %q", clierr.Sanitize(typ)).
			WithHint("use one of " + strings.Join(ConsoleTypes, ", "))
	}

	p, err := src.path()
	if err != nil {
		return nil, err
	}

	raw, err := rest.Get(p)
	if err != nil {
		return nil, err
	}

	cur := decodeObject(raw)

	rk := reconcileKindByName(src.kind)
	x := reconcileExport(rk, cur)

	if hrid != "" {
		x.Warnings = append(x.Warnings, "--hrid does not apply to "+rk.Name+": it is keyed by its "+rk.KeyField+
			" (edit "+rk.KeyField+" to apply a copy)")
	}

	return x, nil
}

func consoleAPI(auto automation.Client, typ, id, hrid string) (*Export, error) {
	x, _, err := consoleAPIPlans(auto, typ, id, hrid)

	return x, err
}

// consoleAPIPlans is consoleAPI that also returns the hrid each source plan
// id was exported with.
func consoleAPIPlans(auto automation.Client, typ, id, hrid string) (*Export, map[string]string, error) {
	raw, err := auto.GetAPIByUUID(id)
	if err != nil {
		return nil, nil, err
	}

	body := strip(decodeObject(raw), statusFields...)

	want := map[string]string{"llm-proxy": "LLM_PROXY", "a2a-proxy": "A2A_PROXY"}[typ]

	x := &Export{Kind: "ApiV4Definition", APIVersion: "gravitee.io/v1alpha1", Body: body}

	if t, _ := body["type"].(string); want != "" && t != want {
		x.Warnings = append(x.Warnings, "the API's type is "+redact.Sanitize(t)+", not "+want)
	}

	if str(body, "hrid") == "" {
		x.Warnings = append(x.Warnings, adoptWarning)
	}

	x.Key = exportHrid(body, hrid, "api")
	body["hrid"] = x.Key

	planWarnings, plans := exportPlanHrids(body)
	x.Warnings = append(x.Warnings, planWarnings...)
	x.Warnings = append(x.Warnings, exportPages(body)...)
	x.Warnings = append(x.Warnings, maskedWarnings(x.Kind, x.Key, body)...)
	x.Warnings = append(x.Warnings, stateWarning(body)...)

	return x, plans, nil
}

// exportHrid is --hrid, else the object's own hrid, else one derived from
// its name (prefix before one too short).
func exportHrid(body map[string]any, hrid, prefix string) string {
	if hrid != "" {
		return hrid
	}

	if h, _ := body["hrid"].(string); h != "" {
		return h
	}

	name, _ := body["name"].(string)

	return hridWithPrefix(name, prefix)
}

func consoleMcpProxy(auto automation.Client, id, hrid string) (*Export, error) {
	rest := auto.REST()

	p, err := rest.Module("aim").Lit("mcp-proxies").ID(id).Build()
	if err != nil {
		return nil, err
	}

	raw, err := rest.Get(p)
	if err != nil {
		return nil, err
	}

	cur := decodeObject(raw)
	body := map[string]any{}

	var dropped []string

	for _, k := range sortedKeys(cur) {
		if contains(mcpProxyFields, k) {
			body[k] = cur[k]
		} else if !contains(statusFields, k) {
			dropped = append(dropped, k)
		}
	}

	x := &Export{Kind: "McpProxy", APIVersion: "gravitee.io/v1alpha1", Body: body}
	x.Key = exportHrid(body, hrid, "mcp-proxy")
	if hrid == "" {
		x.Key = kindHrid(x.Kind, x.Key)
	}
	body["hrid"] = x.Key

	x.Warnings = append(x.Warnings, adoptWarning)
	if len(dropped) > 0 {
		x.Warnings = append(x.Warnings, "not translated (no McpProxy field): "+strings.Join(dropped, ", "))
	}

	x.Warnings = append(x.Warnings, "best effort: the module shape differs from the Automation spec; run gctl ai diff before applying")
	x.Warnings = append(x.Warnings, exportPlans(body)...)
	x.Warnings = append(x.Warnings, maskedWarnings(x.Kind, x.Key, body)...)
	x.Warnings = append(x.Warnings, stateWarning(body)...)

	return x, nil
}
