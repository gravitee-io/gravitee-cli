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
	"bytes"
	"encoding/json"
	"strings"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// ProxyType is the AI proxy type behind an APIM API id: it picks the AIM
// route family {AIM}/{llm|mcp|a2a}-proxies (07 P1b-1).
type ProxyType struct {
	apiType string
}

// Proxy types.
var (
	LLMProxy = ProxyType{apiType: "LLM_PROXY"}
	MCPProxy = ProxyType{apiType: "MCP_PROXY"}
	A2AProxy = ProxyType{apiType: "A2A_PROXY"}
)

// ProxyTypeOf maps a v2 API type to a proxy type; ok is false for any type
// that is not an AI proxy (PROXY, MESSAGE, NATIVE, …).
func ProxyTypeOf(apiType string) (ProxyType, bool) {
	for _, t := range []ProxyType{LLMProxy, MCPProxy, A2AProxy} {
		if t.apiType == apiType {
			return t, true
		}
	}

	return ProxyType{}, false
}

// APIType is the v2 type (LLM_PROXY, MCP_PROXY, A2A_PROXY).
func (t ProxyType) APIType() string { return t.apiType }

// IsZero reports an unset type.
func (t ProxyType) IsZero() bool { return t.apiType == "" }

// Collection is the AIM collection segment (llm-proxies, …).
func (t ProxyType) Collection() string {
	switch t {
	case LLMProxy:
		return "llm-proxies"
	case MCPProxy:
		return "mcp-proxies"
	case A2AProxy:
		return "a2a-proxies"
	}

	return ""
}

// Kind is the deployable kind query value (LLM, MCP, A2A).
func (t ProxyType) Kind() string {
	switch t {
	case LLMProxy:
		return "LLM"
	case MCPProxy:
		return "MCP"
	case A2AProxy:
		return "A2A"
	}

	return ""
}

// Security names a CLI security choice in this proxy type's plan DTO. The
// MCP DTO spells keyless KEYLESS, LLM and A2A spell it KEY_LESS (aim 6.0.0
// bytecode, WP11 spikes).
func (t ProxyType) Security(cli string) (string, bool) {
	switch cli {
	case "keyless":
		if t == MCPProxy {
			return "KEYLESS", true
		}

		return "KEY_LESS", true
	case "api-key":
		return "API_KEY", true
	case "jwt":
		return "JWT", true
	case "oauth2":
		return "OAUTH2", true
	case "mtls":
		return "MTLS", true
	}

	return "", false
}

// IsKeyless reports a keyless security type in any spelling: case, "_",
// "-" and surrounding spaces are ignored, so a spelling the server might
// accept never skips the dangerous tier (V11-02).
func IsKeyless(securityType string) bool {
	return canonicalSecurity(securityType) == "KEYLESS"
}

func canonicalSecurity(s string) string {
	return strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToUpper(strings.TrimSpace(s)))
}

// securityTypes are the security type names of each proxy type's plan DTO
// (aim 6.0.0 DTO annotations, WP11 spikes).
var securityTypes = map[ProxyType][]string{
	MCPProxy: {"KEYLESS", "API_KEY", "JWT", "OAUTH2", "OAUTH2_AM", "OAUTH2_GENERIC", "OAUTH2_AUTH0", "MTLS"},
	LLMProxy: {"KEY_LESS", "API_KEY", "JWT", "OAUTH2", "MTLS"},
	A2AProxy: {"KEY_LESS", "API_KEY", "JWT", "OAUTH2", "MTLS"},
}

// CheckSecurityType accepts only a security type name of this proxy type's
// plan DTO, spelled exactly; anything else is a usage error before any
// call, so an unexpected spelling can never be sent unconfirmed (V11-02).
func (t ProxyType) CheckSecurityType(name string) error {
	names := securityTypes[t]

	for _, n := range names {
		if n == name {
			return nil
		}
	}

	for _, n := range names {
		if canonicalSecurity(n) == canonicalSecurity(name) {
			return clierr.Usage("security.type %q is not a %s security type name", clierr.Sanitize(name), t.apiType).
				WithHint("spell it " + n)
		}
	}

	return clierr.Usage("unknown security.type %q for a %s plan", clierr.Sanitize(name), t.apiType).
		WithHint("one of " + strings.Join(names, ", "))
}

// isSharedKey reports whether a JWT plan configuration holds a shared
// secret in resolverParameter: an HMAC signature, or a GIVEN_KEY resolver
// without a signature whose value is not a PEM key or a URL (WP11-SEC-04).
// An EL or secret:// reference names a secret without holding it.
func isSharedKey(conf map[string]any) (string, bool) {
	v, _ := conf["resolverParameter"].(string)
	if strings.TrimSpace(v) == "" || v == redact.Mask || redact.IsReference(v) {
		return "", false
	}

	sig, _ := conf["signature"].(string)
	resolver, _ := conf["publicKeyResolver"].(string)

	if strings.HasPrefix(strings.ToUpper(sig), "HMAC") {
		return v, true
	}

	t := strings.TrimSpace(v)
	public := strings.HasPrefix(t, "-----BEGIN") || strings.HasPrefix(t, "ssh-") ||
		strings.HasPrefix(t, "https://") || strings.HasPrefix(t, "http://")

	if sig == "" && strings.EqualFold(resolver, "GIVEN_KEY") && !public {
		return v, true
	}

	return "", false
}

// walkSharedKeys calls fn on every object of v that carries a shared key.
func walkSharedKeys(v any, fn func(conf map[string]any, key string)) {
	switch n := v.(type) {
	case map[string]any:
		if key, ok := isSharedKey(n); ok {
			fn(n, key)
		}

		for _, c := range n {
			walkSharedKeys(c, fn)
		}
	case []any:
		for _, c := range n {
			walkSharedKeys(c, fn)
		}
	}
}

// RegisterPlanSharedKeys registers the shared keys of a plan body read from
// -f with the scrubber, so an error that echoes one never prints it.
func RegisterPlanSharedKeys(v any) {
	walkSharedKeys(v, func(_ map[string]any, key string) { redact.RegisterKnown(key) })
}

// maskSharedKeys masks the shared keys of a redacted plan response, which
// the generic rules keep (resolverParameter is usually a public JWKS URL).
func maskSharedKeys(data []byte, err error) ([]byte, error) {
	if err != nil || len(data) == 0 {
		return data, err
	}

	var doc any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if derr := dec.Decode(&doc); derr != nil {
		return data, nil //nolint:nilerr // not a JSON document: nothing to mask
	}

	changed := false

	walkSharedKeys(doc, func(conf map[string]any, _ string) {
		conf["resolverParameter"] = redact.Mask
		changed = true
	})

	if !changed {
		return data, nil
	}

	return json.Marshal(doc)
}

// ProxyPlanService covers the plans of an AI proxy (wp11-platform).
type ProxyPlanService interface {
	// ResolveProxyType reads the v2 API (decoded in memory, only type is
	// kept) and returns its proxy type; any other API type is exit 8.
	ResolveProxyType(apiID string) (ProxyType, error)
	// ListProxyPlans is GET {PX}/plans (a bare array).
	ListProxyPlans(t ProxyType, apiID string) ([]byte, error)
	// CreateProxyPlan is POST {PX}/plans.
	CreateProxyPlan(t ProxyType, apiID string, body any) ([]byte, error)
	// UpdateProxyPlan is PUT {PX}/plans/{planId}.
	UpdateProxyPlan(t ProxyType, apiID, planID string, body any) ([]byte, error)
	// ProxyPlanAction is POST {PX}/plans/{planId}/<action> for _publish,
	// _deprecate, _close and _reorder.
	ProxyPlanAction(t ProxyType, apiID, planID, action string, body any) ([]byte, error)
}

// Plan actions accepted by ProxyPlanAction.
const (
	PlanPublish   = "_publish"
	PlanDeprecate = "_deprecate"
	PlanClose     = "_close"
	PlanReorder   = "_reorder"
)

var planActions = map[string]bool{PlanPublish: true, PlanDeprecate: true, PlanClose: true, PlanReorder: true}

// px is {AIM}/{collection}/{apiId}.
func (s *service) px(t ProxyType, apiID string) *client.PathBuilder {
	return s.aim().Lit(t.Collection()).ID(apiID)
}

// ResolveProxyType implements ProxyPlanService.
func (s *service) ResolveProxyType(apiID string) (ProxyType, error) {
	data, err := s.APIDefinition(apiID)
	if err != nil {
		return ProxyType{}, err
	}

	var api struct {
		Type string `json:"type"`
	}

	if err := decode(data, &api); err != nil {
		return ProxyType{}, err
	}

	t, ok := ProxyTypeOf(api.Type)
	if !ok {
		return ProxyType{}, clierr.Unsupported("API %q is not an AI proxy (type %q)", clierr.Sanitize(apiID), clierr.Sanitize(api.Type)).
			WithHint("use 'gctl apim plan' or 'gctl apim subscription' for other API types")
	}

	return t, nil
}

func checkProxyType(t ProxyType) error {
	if t.Collection() == "" {
		return clierr.Usage("unknown proxy type")
	}

	return nil
}

// ListProxyPlans implements ProxyPlanService.
func (s *service) ListProxyPlans(t ProxyType, apiID string) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	return maskSharedKeys(s.get(s.px(t, apiID).Lit("plans").Build()))
}

// CreateProxyPlan implements ProxyPlanService.
func (s *service) CreateProxyPlan(t ProxyType, apiID string, body any) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	path, err := s.px(t, apiID).Lit("plans").Build()

	return maskSharedKeys(s.post(path, err, body))
}

// UpdateProxyPlan implements ProxyPlanService.
func (s *service) UpdateProxyPlan(t ProxyType, apiID, planID string, body any) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	path, err := s.px(t, apiID).Lit("plans").ID(planID).Build()

	return maskSharedKeys(s.put(path, err, body))
}

// ProxyPlanAction implements ProxyPlanService.
func (s *service) ProxyPlanAction(t ProxyType, apiID, planID, action string, body any) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	if !planActions[action] {
		return nil, clierr.Usage("unknown plan action %q", clierr.Sanitize(action))
	}

	path, err := s.px(t, apiID).Lit("plans").ID(planID).Lit(action).Build()

	return s.post(path, err, body)
}
