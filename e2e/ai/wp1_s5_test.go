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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// w1PluginRaw is the raw base of a plugin kind's catalogue.
func w1PluginRaw(kind string) string {
	if kind == "proxy-resource" {
		return gammaBase + "/modules/aim/resources/plugins"
	}

	org, _ := orgEnv()
	seg := map[string]string{"policy": "policies", "resource": "resources", "agent-provider": "agent-providers"}[kind]

	return "/gamma/organizations/" + url.PathEscape(org) + "/plugins/" + seg
}

// w1CanonBytes canonicalises a JSON body ("" when it is not JSON).
func w1CanonBytes(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return ""
	}

	return w1Canon(v)
}

// w1PluginIDs lists the raw ids of a kind, in server order.
func w1PluginIDs(t *testing.T, kind string) []string {
	t.Helper()

	var items []map[string]any

	w1RawJSON(t, w1PluginRaw(kind), &items)

	var ids []string

	for _, it := range items {
		if id, _ := it["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}

	return ids
}

// w1SecretPropertySchema finds a policy whose raw schema has a top-level
// property with a secret-named key (api-key's propagateApiKey on 4.14.3).
func w1SecretPropertySchema(t *testing.T, ids []string) (string, string) {
	t.Helper()

	for _, id := range ids {
		status, body := rawGet(t, w1PluginRaw("policy")+"/"+url.PathEscape(id)+"/schema")
		if status != http.StatusOK {
			continue
		}

		var s struct {
			Properties map[string]map[string]any `json:"properties"`
		}

		if json.Unmarshal(body, &s) != nil {
			continue
		}

		names := make([]string, 0, len(s.Properties))
		for name := range s.Properties {
			names = append(names, name)
		}

		sort.Strings(names)

		for _, name := range names {
			if _, typed := s.Properties[name]["type"].(string); typed && redact.IsSecretKey(name) {
				return id, name
			}
		}
	}

	return "", ""
}

// W1b.1f: the four plugin leaves equal their raw GETs on every kind.
//   - list: the whole data array equals the raw array (gctl-ro, sandwich);
//   - get: the CLI object equals the raw object (gctl-ro, policy/resource/agent-provider);
//   - schema: the CLI document equals gamma.RedactSchema(raw) for the first plugin of
//     every kind, and a secret-named property keeps its raw type and title (gctl);
//   - docs: -o json documentation equals the redacted raw page (policy, resource);
//   - an id the catalogue does not hold: raw 404 (control), CLI exit 5, empty stdout;
//   - a kind without the route: CLI exit 8 and no request, raw 404 (control);
//   - every request is a GET.
func TestW1b1f_PluginReadsEqualRaw(t *testing.T) {
	requireLive(t)

	for _, kind := range gamma.PluginKinds {
		sandwich(t, func() string {
			var raw any

			w1RawJSON(t, w1PluginRaw(kind), &raw)

			return w1Canon(raw)
		}, func() string {
			o, r := w1CLIJSON(t, "W1b.1f", "gctl-ro", []int{0}, "ai", "plugin", "list", "--kind", kind)
			assertNoSecrets(t, r.Stdout, r.Stderr)

			return w1Canon(o["data"])
		})

		ids := w1PluginIDs(t, kind)
		if len(ids) == 0 {
			t.Fatalf("%s: the catalogue is empty", kind)
		}

		if gamma.PluginHasGet(kind) {
			sandwich(t, func() string {
				_, body := rawGet(t, w1PluginRaw(kind)+"/"+url.PathEscape(ids[0]))

				return w1CanonBytes(body)
			}, func() string {
				o, r := w1CLIJSON(t, "W1b.1f", "gctl-ro", []int{0}, "ai", "plugin", "get", "--kind", kind, ids[0])
				assertNoSecrets(t, r.Stdout, r.Stderr)

				return w1Canon(o)
			})
		}

		w1AssertSchemaEqualsRedactedRaw(t, kind, ids)
		w1AssertPluginUnknownID(t, kind)
	}

	policies := w1PluginIDs(t, "policy")

	if id, prop := w1SecretPropertySchema(t, policies); id == "" {
		t.Log("no policy schema with a secret-named typed property (pending S#): vocabulary check not run")
	} else {
		w1AssertSecretPropertyVocabulary(t, id, prop)
	}

	for _, kind := range []string{"policy", "resource"} {
		w1AssertDocsEqualRaw(t, kind, w1PluginIDs(t, kind))
	}

	w1AssertPluginEmptyBodies(t)
	w1AssertUnsupportedKinds(t, w1PluginIDs(t, "agent-provider")[0], w1PluginIDs(t, "proxy-resource")[0])

	for _, rec := range requestsOf(t) {
		if rec.Method != http.MethodGet {
			t.Fatalf("a plugin read sent %s", rec.Method)
		}
	}
}

func w1AssertSchemaEqualsRedactedRaw(t *testing.T, kind string, ids []string) {
	t.Helper()

	for _, id := range ids {
		raw := w1PluginRaw(kind) + "/" + url.PathEscape(id) + "/schema"

		if status, _ := rawGet(t, raw); status != http.StatusOK {
			continue
		}

		sandwich(t, func() string {
			_, body := rawGet(t, raw)

			red, err := gamma.RedactSchema(body)
			if err != nil {
				t.Fatal(err)
			}

			return w1CanonBytes(red)
		}, func() string {
			o, _ := w1CLIJSON(t, "W1b.1f", "gctl", []int{0}, "ai", "plugin", "schema", "--kind", kind, id)

			return w1Canon(o)
		})

		// FB-25: gctl-ro prints the schema with the schema rule, as gctl
		// does (it used to re-mask the vocabulary with its generic layer).
		o, r := w1CLIJSON(t, "W1b.1f", "gctl-ro", []int{0}, "ai", "plugin", "schema", "--kind", kind, id)
		w1AssertSchemaHoldsNoSecretValue(t, r)

		if len(o) == 0 {
			t.Fatalf("%s %s: gctl-ro schema is empty", kind, id)
		}

		if rw, _ := w1CLIJSON(t, "W1b.1f", "gctl", []int{0}, "ai", "plugin", "schema", "--kind", kind, id); w1Canon(rw) != w1Canon(o) {
			t.Fatalf("%s %s: gctl-ro prints a different schema than gctl", kind, id)
		}

		return
	}

	t.Fatalf("%s: no plugin with a 200 schema", kind)
}

func w1AssertSecretPropertyVocabulary(t *testing.T, id, prop string) {
	t.Helper()

	var raw struct {
		Properties map[string]map[string]any `json:"properties"`
	}

	w1RawJSON(t, w1PluginRaw("policy")+"/"+url.PathEscape(id)+"/schema", &raw)

	o, r := w1CLIJSON(t, "W1b.1f", "gctl", []int{0}, "ai", "plugin", "schema", id)
	w1AssertSchemaHoldsNoSecretValue(t, r)

	props, _ := o["properties"].(map[string]any)
	got, _ := props[prop].(map[string]any)

	for _, k := range []string{"type", "title"} {
		if want, ok := raw.Properties[prop][k]; ok && fmt.Sprint(got[k]) != fmt.Sprint(want) {
			t.Fatalf("schema %s: the %s of a secret-named property is not the raw value (masked: %v)", id, k, got[k] == redact.Mask)
		}
	}
}

// w1AssertSchemaHoldsNoSecretValue is assertNoSecrets for a schema printed
// by gctl: the vocabulary of a secret-named property (a type, a title, an
// enum label under a secret-named enum value) is kept on purpose
// (gamma.RedactSchema), so the key rule does not apply; the live token and
// every value pattern still must not appear, and every value keyword below
// a secret-named key is masked.
func w1AssertSchemaHoldsNoSecretValue(t *testing.T, r Result) {
	t.Helper()

	if liveToken != "" && strings.Contains(r.Stdout+r.Stderr, liveToken) {
		t.Fatal("the live token appears in the CLI output (rule: live-token)")
	}

	var doc any
	if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
		t.Fatal("output is not JSON")
	}

	var walk func(path string, v any, secret bool)

	walk = func(path string, v any, secret bool) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				switch k {
				case "default", "examples", "example", "const", "enum":
					if secret && !w1AllMasked(c) {
						t.Errorf("an unmasked %s below a secret-named key at %s", k, path)
					}
				}

				walk(path+"/"+k, c, secret || redact.IsSecretKey(k))
			}
		case []any:
			for i, c := range n {
				walk(fmt.Sprintf("%s/%d", path, i), c, secret)
			}
		case string:
			// Schema text keeps documentation phrases ("?key=value"); only
			// credential shapes count (FB-25, redact.SchemaValue).
			if m, _ := redact.SchemaValue(map[string]any{"text": n}).(map[string]any); m["text"] != n {
				t.Errorf("value at %s matches a secret value pattern (length %d)", path, len(n))
			}
		}
	}

	walk("", doc, false)
}

// w1AllMasked reports whether every string and number inside v is the mask
// (booleans and null carry no secret).
func w1AllMasked(v any) bool {
	switch n := v.(type) {
	case map[string]any:
		for _, c := range n {
			if !w1AllMasked(c) {
				return false
			}
		}
	case []any:
		for _, c := range n {
			if !w1AllMasked(c) {
				return false
			}
		}
	case string:
		return n == "" || n == redact.Mask
	case float64, json.Number:
		return false
	}

	return true
}

func w1AssertDocsEqualRaw(t *testing.T, kind string, ids []string) {
	t.Helper()

	for _, id := range ids {
		raw := w1PluginRaw(kind) + "/" + url.PathEscape(id) + "/documentation"

		if status, body := rawGet(t, raw); status != http.StatusOK || len(strings.TrimSpace(string(body))) == 0 {
			continue
		}

		sandwich(t, func() string {
			_, body := rawGet(t, raw)

			red, err := redact.JSON(body)
			if err != nil {
				t.Fatal(err)
			}

			return string(red)
		}, func() string {
			o, r := w1CLIJSON(t, "W1b.1f", "gctl-ro", []int{0}, "ai", "plugin", "docs", "--kind", kind, id)
			assertNoSecrets(t, r.Stdout, r.Stderr)

			if o["kind"] != kind || o["id"] != id {
				t.Fatalf("docs envelope kind/id = %v/%v", o["kind"], o["id"])
			}

			doc, _ := o["documentation"].(string)

			return doc
		})

		if r := runCLI(t, "W1b.1f", CLIOpts{}, "gctl-ro", "ai", "plugin", "docs", "--kind", kind, id, "-o", "table"); r.Code != 0 || len(r.Stdout) == 0 {
			t.Fatalf("docs %s %s text: exit %d, %d bytes", kind, id, r.Code, len(r.Stdout))
		}

		return
	}

	t.Fatalf("%s: no plugin with a documentation page", kind)
}

// w1AssertPluginUnknownID: raw 404 for an id the catalogue does not hold,
// CLI exit 5 with empty stdout (get, schema, docs where the kind has them).
func w1AssertPluginUnknownID(t *testing.T, kind string) {
	t.Helper()

	id := "dr-e2e-" + runID + "-no-plugin"
	leaves := map[string]string{"schema": "/schema"}

	if gamma.PluginHasGet(kind) {
		leaves["get"] = ""
	}

	if gamma.PluginHasDocs(kind) {
		leaves["docs"] = "/documentation"
	}

	for leaf, suffix := range leaves {
		if status, _ := rawGet(t, w1PluginRaw(kind)+"/"+id+suffix); status != http.StatusNotFound {
			t.Fatalf("control: raw %s of an unknown %s: %d, want 404", leaf, kind, status)
		}

		if r := runCLI(t, "W1b.1f", CLIOpts{}, "gctl-ro", "ai", "plugin", leaf, "--kind", kind, id, "-o", "json"); r.Code != 5 || strings.TrimSpace(r.Stdout) != "" {
			t.Fatalf("plugin %s --kind %s <unknown>: exit %d, want 5 with empty stdout", leaf, kind, r.Code)
		}
	}
}

// w1AssertPluginEmptyBodies: a policy whose raw schema or page is 204 (key-less's
// schema, mtls's page on 4.14.3) prints {} / an empty documentation with exit 0.
func w1AssertPluginEmptyBodies(t *testing.T) {
	t.Helper()

	schemaID, docsID := "", ""

	for _, id := range w1PluginIDs(t, "policy") {
		base := w1PluginRaw("policy") + "/" + url.PathEscape(id)

		if schemaID == "" {
			if status, _ := rawGet(t, base+"/schema"); status == http.StatusNoContent {
				schemaID = id
			}
		}

		if docsID == "" {
			if status, _ := rawGet(t, base+"/documentation"); status == http.StatusNoContent {
				docsID = id
			}
		}

		if schemaID != "" && docsID != "" {
			break
		}
	}

	if schemaID == "" || docsID == "" {
		t.Logf("pending S#: no 204 policy schema (%t) or page (%t) on this stack", schemaID != "", docsID != "")
	}

	if schemaID != "" {
		r := runCLI(t, "W1b.1f", CLIOpts{}, "gctl-ro", "ai", "plugin", "schema", schemaID, "-o", "json")
		if r.Code != 0 || strings.TrimSpace(r.Stdout) != "{}" || !strings.Contains(r.Stderr, "no configuration schema") {
			t.Fatalf("schema of a 204 plugin: exit %d stdout %q", r.Code, r.Stdout)
		}
	}

	if docsID != "" {
		o, r := w1CLIJSON(t, "W1b.1f", "gctl-ro", []int{0}, "ai", "plugin", "docs", docsID)
		if o["documentation"] != "" || !strings.Contains(r.Stderr, "no documentation page") {
			t.Fatalf("docs of a 204 plugin: documentation %v", o["documentation"])
		}
	}
}

// w1AssertUnsupportedKinds: agent-provider docs and proxy-resource get have
// no route (raw 404 with the generic body), and the CLI exits 8 without a
// request.
func w1AssertUnsupportedKinds(t *testing.T, agentProvider, proxyResource string) {
	t.Helper()

	cases := []struct {
		leaf, kind, id, raw string
	}{
		{"docs", "agent-provider", agentProvider, w1PluginRaw("agent-provider") + "/" + url.PathEscape(agentProvider) + "/documentation"},
		{"get", "proxy-resource", proxyResource, w1PluginRaw("proxy-resource") + "/" + url.PathEscape(proxyResource)},
	}

	for _, c := range cases {
		before := len(requestsOf(t))

		if r := runCLI(t, "W1b.1f", CLIOpts{}, "gctl-ro", "ai", "plugin", c.leaf, "--kind", c.kind, c.id, "-o", "json"); r.Code != 8 || strings.TrimSpace(r.Stdout) != "" {
			t.Fatalf("plugin %s --kind %s: exit %d, want 8", c.leaf, c.kind, r.Code)
		}

		if after := len(requestsOf(t)); after != before {
			t.Fatalf("plugin %s --kind %s sent %d request(s)", c.leaf, c.kind, after-before)
		}

		if status, _ := rawGet(t, c.raw); status != http.StatusNotFound {
			t.Fatalf("control: raw %s --kind %s: %d, want 404 (no route)", c.leaf, c.kind, status)
		}
	}
}

// W1b.1g: ai status lists exactly the raw AI APIs with their raw deployment
// states (sandwich), --type keeps exactly the raw APIs of that type, the
// table has its header; ai version's modules map equals the raw modules
// list and verified equals the matrix check of the raw versions.
func TestW1b1g_StatusAndVersionEqualRaw(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var out []string

		for _, a := range w1RawAIAPIs(t) {
			id, _ := a["id"].(string)

			var g struct {
				DeploymentState string `json:"deploymentState"`
			}

			w1RawJSON(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(id)+"/general", &g)
			out = append(out, id+":"+g.DeploymentState)
		}

		sort.Strings(out)

		return strings.Join(out, ",")
	}, func() string {
		o, r := w1CLIJSON(t, "W1b.1g", "gctl-ro", []int{0}, "ai", "status")
		assertNoSecrets(t, r.Stdout, r.Stderr)

		data, _ := o["data"].([]any)

		var out []string

		for _, d := range data {
			m, _ := d.(map[string]any)
			if !w1Transient(m["name"]) {
				out = append(out, fmt.Sprint(m["id"], ":", m["deploymentState"]))
			}
		}

		sort.Strings(out)

		return strings.Join(out, ",")
	})

	for flag, typ := range map[string]string{"llm": "LLM_PROXY", "mcp": "MCP_PROXY", "a2a": "A2A_PROXY"} {
		sandwich(t, func() string {
			var ids []string

			for _, a := range w1RawAIAPIs(t) {
				if a["type"] == typ {
					id, _ := a["id"].(string)
					ids = append(ids, id)
				}
			}

			sort.Strings(ids)

			return strings.Join(ids, ",")
		}, func() string {
			o, _ := w1CLIJSON(t, "W1b.1g", "gctl-ro", []int{0}, "ai", "status", "--type", flag)
			data, _ := o["data"].([]any)

			return strings.Join(w1IDs(data), ",")
		})
	}

	if r := runCLI(t, "W1b.1g", CLIOpts{}, "gctl-ro", "ai", "status", "-o", "table"); r.Code != 0 || !strings.HasPrefix(r.Stdout, "NAME") {
		t.Fatalf("status table: exit %d", r.Code)
	}

	if r := runCLI(t, "W1b.1g", CLIOpts{}, "gctl-ro", "ai", "status", "--type", "proxy"); r.Code != 2 {
		t.Fatalf("status --type proxy: exit %d, want 2", r.Code)
	}

	var verified bool

	sandwich(t, func() string {
		var mods []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		}

		w1RawJSON(t, gammaBase+"/modules", &mods)

		m := map[string]any{}
		for _, x := range mods {
			m[x.ID] = x.Version
		}

		verified = true

		for id, v := range gamma.VerifiedMatrix {
			verified = verified && m[id] == v
		}

		return w1Canon(m)
	}, func() string {
		o, r := w1CLIJSON(t, "W1b.1g", "gctl-ro", []int{0}, "ai", "version")
		assertNoSecrets(t, r.Stdout, r.Stderr)

		server, _ := o["server"].(map[string]any)
		modules, _ := server["modules"].(map[string]any)

		if server["apim"] != modules["apim"] || o["verified"] != verified {
			t.Fatalf("version: apim %v vs modules.apim %v, verified %v vs raw matrix check %v", server["apim"], modules["apim"], o["verified"], verified)
		}

		return w1Canon(modules)
	})

	if r := runCLI(t, "W1b.1g", CLIOpts{}, "gctl-ro", "ai", "version"); r.Code != 0 || !strings.Contains(r.Stdout, "VERIFIED") {
		t.Fatalf("version table: exit %d", r.Code)
	}

	for _, rec := range requestsOf(t) {
		if rec.Method != http.MethodGet {
			t.Fatalf("a status/version read sent %s", rec.Method)
		}
	}
}
