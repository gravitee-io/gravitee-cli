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

package provider

import (
	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/clierr"
)

// WriteBody projects a provider as read (GET {AIM}/providers/{id}) onto the
// full UpdateProviderRequest the PUT takes. Header values are never read
// back, so the connection carries no "headers" key: the server then keeps
// the stored values (spec, SB-LLM-3). Models carry their name, source id,
// task type and summary; a stored price override survives the PUT
// (SB-LLM-3). A projection that would write a redacted value back is an
// error (exit 7).
func WriteBody(p map[string]any) (map[string]any, error) {
	conn, _ := p["connection"].(map[string]any)
	if conn == nil {
		return nil, clierr.Invalid("the stored provider has no connection")
	}

	body := map[string]any{
		"name":       p["name"],
		"slug":       p["slug"],
		"visibility": p["visibility"],
		"connection": writeConnection(conn),
	}

	if id, ok := p["authProfileId"].(string); ok && id != "" {
		body["authProfileId"] = id
	}

	models := []any{}

	for _, raw := range asList(p["models"]) {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}

		models = append(models, ModelRequest(m))
	}

	if len(models) > 0 {
		body["models"] = models
	}

	if path := kit.MaskedPath(body); path != "" {
		return nil, clierr.Invalid("the stored provider carries a redacted value at %s, which gctl cannot write back", path).
			WithHint("update this provider with -f and the full body")
	}

	return body, nil
}

// ModelRequest is the ProviderModelRequest form of a stored model.
func ModelRequest(m map[string]any) map[string]any {
	out := map[string]any{"name": m["name"]}

	for _, k := range []string{"sourceModelId", "taskType", "summary"} {
		if v, ok := m[k]; ok && v != nil {
			out[k] = v
		}
	}

	return out
}

// writeConnection maps the read shape (ProviderConnectionView) onto the
// write shape (ProviderConnection) of the same type.
func writeConnection(c map[string]any) map[string]any {
	out := map[string]any{}

	for k, v := range c {
		if k != "headerNames" && v != nil {
			out[k] = v
		}
	}

	switch kit.Str(c, "type") {
	case "anthropic":
		// The view pins the anthropic-version under apiVersion.
		if _, ok := out["anthropicVersion"]; !ok && out["apiVersion"] != nil {
			out["anthropicVersion"] = out["apiVersion"]
		}

		delete(out, "apiVersion")
		delete(out, "deploymentName")
	case "vertex-ai":
		// The target follows from the region; the write shape has none.
		delete(out, "targetUri")
	}

	return out
}

func asList(v any) []any {
	l, _ := v.([]any)

	return l
}

// FindModel returns the stored model with this id, or nil.
func FindModel(p map[string]any, id string) map[string]any {
	for _, raw := range asList(p["models"]) {
		if m, _ := raw.(map[string]any); m != nil && kit.Str(m, "id") == id {
			return m
		}
	}

	return nil
}

// FindModelByName returns the stored model with this name, or nil.
func FindModelByName(p map[string]any, name string) map[string]any {
	for _, raw := range asList(p["models"]) {
		if m, _ := raw.(map[string]any); m != nil && kit.Str(m, "name") == name {
			return m
		}
	}

	return nil
}

// ModelNames lists the model names of a provider, in order.
func ModelNames(p map[string]any) []string {
	names := []string{}

	for _, raw := range asList(p["models"]) {
		if m, _ := raw.(map[string]any); m != nil {
			names = append(names, kit.Str(m, "name"))
		}
	}

	return names
}
