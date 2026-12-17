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
	"regexp"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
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
}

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

	return map[string]any{
		"apiVersion": x.APIVersion, "kind": x.Kind,
		"metadata": map[string]any{"name": x.Key}, "spec": x.Body,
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
// valueFrom.env placeholder, so the export loads and applies once that
// variable is set (review V-06), and names each one in a warning.
func maskedWarnings(body map[string]any) []string {
	var out []string

	replaceStrings(body, "", func(path, v string) any {
		if !redact.ContainsMask(v) && v != bulletMask {
			return nil
		}

		env := placeholderEnv(path)
		out = append(out, path+" is masked: the export reads it from valueFrom.env "+env+
			"; set that variable (or put a secret:// reference there) before applying")

		return map[string]any{"valueFrom": map[string]any{"env": env}}
	})

	return out
}

var envUnsafe = regexp.MustCompile(`[^A-Z0-9]+`)

// maxEnvName caps a placeholder variable name.
const maxEnvName = 120

// placeholderEnv names the variable a masked path is read from:
// SECRET_<PATH>, e.g. SECRET_PROXY_UPSTREAMAUTH_TOKEN. It never starts with
// GCTL_ (a manifest may not read gctl's own settings).
func placeholderEnv(path string) string {
	name := "SECRET_" + strings.Trim(envUnsafe.ReplaceAllString(strings.ToUpper(path), "_"), "_")
	if len(name) > maxEnvName {
		name = strings.TrimRight(name[:maxEnvName], "_")
	}

	return name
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
// old export sets it again, restarting a proxy someone stopped since
// (review SR-WP6-02; the STOPPED→STARTED change plans dangerous).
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
		warnings := append(maskedWarnings(body), stateWarning(body)...)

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
// bodies of the area spikes and specs).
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
	}

	if rk.Name == "AuthProfile" {
		x.Warnings = append(x.Warnings, "/credentials are never returned: add credentials with valueFrom {file|env} before applying")
	}

	x.Warnings = append(x.Warnings, maskedWarnings(body)...)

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
var ConsoleTypes = []string{"llm-proxy", "mcp-proxy", "a2a-proxy", "provider", "workflow-tool", "guardrail"}

// mcpProxyFields are the AimMcpProxySpec fields (aim openapi-automation).
var mcpProxyFields = []string{"entityId", "name", "description", "contextPath", "mode", "proxy", "studio",
	"state", "flowExecution", "flows", "identityProviders", "plans"}

var hridUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// hridFrom derives an hrid from a display name.
func hridFrom(name string) string {
	h := strings.Trim(hridUnsafe.ReplaceAllString(strings.ToLower(name), "-"), "-_.")
	if len(h) > 200 {
		h = h[:200]
	}

	return h
}

const adoptWarning = "Automation never adopts a console-made object: applying this manifest creates a second, " +
	"Automation-managed object (read-only in the console); delete or rename the original first"

// FromConsole reads a console-made object by type and id with redacted
// module GETs and translates it into a best-effort manifest (07 §10.2).
// Every field that cannot round-trip is named in Warnings.
func FromConsole(auto automation.Client, typ, id, hrid string) (*Export, error) {
	if err := client.ValidateID(id); err != nil {
		return nil, clierr.Usage("invalid id")
	}

	switch typ {
	case "llm-proxy", "a2a-proxy":
		return consoleAPI(auto, typ, id, hrid)
	case "mcp-proxy":
		return consoleMcpProxy(auto, id, hrid)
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
	raw, err := auto.GetAPIByUUID(id)
	if err != nil {
		return nil, err
	}

	body := strip(decodeObject(raw), statusFields...)

	want := map[string]string{"llm-proxy": "LLM_PROXY", "a2a-proxy": "A2A_PROXY"}[typ]

	x := &Export{Kind: "ApiV4Definition", APIVersion: "gravitee.io/v1alpha1", Body: body}

	if t, _ := body["type"].(string); t != want {
		x.Warnings = append(x.Warnings, "the API's type is "+redact.Sanitize(t)+", not "+want)
	}

	x.Key = exportHrid(body, hrid)
	body["hrid"] = x.Key
	x.Warnings = append(x.Warnings, adoptWarning)
	x.Warnings = append(x.Warnings, maskedWarnings(body)...)
	x.Warnings = append(x.Warnings, stateWarning(body)...)

	return x, nil
}

func exportHrid(body map[string]any, hrid string) string {
	if hrid != "" {
		return hrid
	}

	if h, _ := body["hrid"].(string); h != "" {
		return h
	}

	name, _ := body["name"].(string)

	return hridFrom(name)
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
	x.Key = exportHrid(body, hrid)
	body["hrid"] = x.Key

	x.Warnings = append(x.Warnings, adoptWarning)
	if len(dropped) > 0 {
		x.Warnings = append(x.Warnings, "not translated (no McpProxy field): "+strings.Join(dropped, ", "))
	}

	x.Warnings = append(x.Warnings, "best effort: the module shape differs from the Automation spec; run gctl ai diff before applying")
	x.Warnings = append(x.Warnings, maskedWarnings(body)...)
	x.Warnings = append(x.Warnings, stateWarning(body)...)

	return x, nil
}
