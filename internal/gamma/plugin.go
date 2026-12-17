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

package gamma

import (
	"fmt"
	"net/url"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// Plugin kinds of `gctl ai plugin --kind`.
const (
	PluginKindPolicy        = "policy"
	PluginKindResource      = "resource"
	PluginKindAgentProvider = "agent-provider"
	// PluginKindProxyResource is the AIM resource catalogue used by AI
	// proxies ({AIM}/resources/plugins).
	PluginKindProxyResource = "proxy-resource"
)

// PluginKinds lists every kind, in help order.
var PluginKinds = []string{PluginKindPolicy, PluginKindResource, PluginKindAgentProvider, PluginKindProxyResource}

// pluginSegments maps a kind to its org-level route segment.
var pluginSegments = map[string]string{
	PluginKindPolicy:        "policies",
	PluginKindResource:      "resources",
	PluginKindAgentProvider: "agent-providers",
}

// PluginHasDocs reports whether a kind serves a documentation page.
func PluginHasDocs(kind string) bool {
	return kind == PluginKindPolicy || kind == PluginKindResource
}

// PluginHasGet reports whether a kind serves a single-plugin GET.
func PluginHasGet(kind string) bool {
	return kind != PluginKindProxyResource
}

// PluginService reads the plugin catalogue: /gamma/organizations/{org}/plugins
// and {AIM}/resources/plugins. Owned by wp1-discovery.
type PluginService interface {
	// PluginList lists every plugin of a kind (bare arrays).
	PluginList(kind string) (Page, error)
	// PluginGet is GET {ORGG}/plugins/<kind>/{id}.
	PluginGet(kind, id string) ([]byte, error)
	// PluginSchema is GET …/{id}/schema (proxy-resource: {AIM}/resources/plugins/{id}/schema),
	// redacted by RedactSchema.
	PluginSchema(kind, id string) ([]byte, error)
	// PluginDocs is GET …/{id}/documentation (text/plain, free-text redacted).
	PluginDocs(kind, id string) ([]byte, error)
}

func (s *service) pluginBase(kind string) (*client.PathBuilder, error) {
	if kind == PluginKindProxyResource {
		return s.aim().Lit("resources", "plugins"), nil
	}

	seg, ok := pluginSegments[kind]
	if !ok {
		return nil, fmt.Errorf("unknown plugin kind %q", kind)
	}

	return s.orgGamma().Lit("plugins", seg), nil
}

// PluginList implements PluginService.
func (s *service) PluginList(kind string) (Page, error) {
	b, err := s.pluginBase(kind)
	if err != nil {
		return Page{}, err
	}

	return s.list(b, BareArray{}, ListOpts{All: true}, url.Values{})
}

// PluginGet implements PluginService.
func (s *service) PluginGet(kind, id string) ([]byte, error) {
	if !PluginHasGet(kind) {
		return nil, fmt.Errorf("plugin kind %q has no get route", kind)
	}

	b, err := s.pluginBase(kind)
	if err != nil {
		return nil, err
	}

	return s.get(b.ID(id).Build())
}

// PluginSchema implements PluginService. The schema goes through
// RedactSchema, not the generic key rule: see there.
func (s *service) PluginSchema(kind, id string) ([]byte, error) {
	raw, err := s.pluginSchemaUnredacted(kind, id)
	if err != nil {
		return nil, err
	}

	return RedactSchema(raw)
}

// pluginSchemaUnredacted is the raw GET …/{id}/schema. Only PluginSchema
// calls it, and it redacts the body before returning it.
func (s *service) pluginSchemaUnredacted(kind, id string) ([]byte, error) {
	b, err := s.pluginBase(kind)
	if err != nil {
		return nil, err
	}

	return s.getUnredacted(b.ID(id).Lit("schema").Build())
}

// RedactSchema redacts a plugin configuration schema with the schema rule
// (redact.Schema): see there.
func RedactSchema(data []byte) ([]byte, error) {
	return redact.Schema(data)
}

// PluginDocs implements PluginService.
func (s *service) PluginDocs(kind, id string) ([]byte, error) {
	if !PluginHasDocs(kind) {
		return nil, fmt.Errorf("plugin kind %q has no documentation route", kind)
	}

	b, err := s.pluginBase(kind)
	if err != nil {
		return nil, err
	}

	return s.get(b.ID(id).Lit("documentation").Build())
}
