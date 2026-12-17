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

package apim

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// SharedPolicyGroupService defines shared policy group operations
// (management v2, environment scope).
type SharedPolicyGroupService interface {
	ListSharedPolicyGroups(query string, page, perPage int) (*PaginatedResponse, error)
	GetSharedPolicyGroup(id string) (json.RawMessage, error)
	CreateSharedPolicyGroup(body json.RawMessage) (json.RawMessage, error)
	UpdateSharedPolicyGroup(id string, body json.RawMessage) (json.RawMessage, error)
	DeploySharedPolicyGroup(id string) (json.RawMessage, error)
	UndeploySharedPolicyGroup(id string) (json.RawMessage, error)
	DeleteSharedPolicyGroup(id string) error
}

// PluginSchemaService reads the configuration schema of a plugin.
type PluginSchemaService interface {
	// GetPluginSchema returns the JSON schema of a plugin, or nil when the
	// plugin has no configuration (the server answers 204).
	GetPluginSchema(pluginType, id string) (json.RawMessage, error)
}

// UserTokenService manages the Personal Access Tokens of a user
// (organization scope).
type UserTokenService interface {
	ListUserTokens(userID string) (json.RawMessage, error)
	// CreateUserToken returns the server answer, which carries the token
	// value once (key "token"). Callers must never print it.
	CreateUserToken(userID, name string) (json.RawMessage, error)
	DeleteUserToken(userID, tokenID string) error
	// CurrentUserID returns the id of the user the context's token acts
	// as (GET {V1ORG}/user).
	CurrentUserID() (string, error)
}

// ListAuditsParams holds parameters for listing the audit of an API.
type ListAuditsParams struct {
	Events  []string
	From    int64
	To      int64
	Page    int
	PerPage int
}

// AuditService reads the audit log of an API. Each entry's patch is a JSON
// patch of the definition and can carry endpoint credentials: the service
// returns it redacted.
type AuditService interface {
	ListAPIAudits(apiID string, params ListAuditsParams) (*PaginatedResponse, error)
	ListAPIAuditEvents(apiID string) (json.RawMessage, error)
}

// APIImportService holds the import-based update and the context path check.
type APIImportService interface {
	// UpdateAPIFromImport replaces an API with an export envelope
	// (PUT {V2}/apis/{id}/_import/definition).
	UpdateAPIFromImport(apiID string, body json.RawMessage) (json.RawMessage, error)
	// VerifyAPIPaths asks whether context paths are free (nothing is
	// stored). apiID, when set, is the API that may already own them.
	VerifyAPIPaths(apiID string, paths []string) (ok bool, reason string, err error)
}

func (s *service) ListSharedPolicyGroups(query string, page, perPage int) (*PaginatedResponse, error) {
	q := url.Values{}
	q.Set("page", client.Itoa(page))
	q.Set("perPage", client.Itoa(perPage))

	if query != "" {
		q.Set("q", query)
	}

	data, err := s.client.Get(s.v2("shared-policy-groups?" + q.Encode()))
	if err != nil {
		return nil, fmt.Errorf("shared policy group list failed: %w", err)
	}

	return parsePaginatedResponse(data)
}

func (s *service) GetSharedPolicyGroup(id string) (json.RawMessage, error) {
	data, err := s.client.Get(s.v2("shared-policy-groups/" + url.PathEscape(id)))
	if err != nil {
		return nil, err
	}

	return raw(data), nil
}

func (s *service) CreateSharedPolicyGroup(body json.RawMessage) (json.RawMessage, error) {
	data, err := s.client.Post(s.v2("shared-policy-groups"), body)
	if err != nil {
		return nil, fmt.Errorf("shared policy group creation failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) UpdateSharedPolicyGroup(id string, body json.RawMessage) (json.RawMessage, error) {
	data, err := s.client.Put(s.v2("shared-policy-groups/"+url.PathEscape(id)), body)
	if err != nil {
		return nil, fmt.Errorf("shared policy group update failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) DeploySharedPolicyGroup(id string) (json.RawMessage, error) {
	data, err := s.client.Post(s.v2("shared-policy-groups/"+url.PathEscape(id)+"/_deploy"), nil)
	if err != nil {
		return nil, fmt.Errorf("shared policy group deploy failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) UndeploySharedPolicyGroup(id string) (json.RawMessage, error) {
	data, err := s.client.Post(s.v2("shared-policy-groups/"+url.PathEscape(id)+"/_undeploy"), nil)
	if err != nil {
		return nil, fmt.Errorf("shared policy group undeploy failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) DeleteSharedPolicyGroup(id string) error {
	if err := s.client.Delete(s.v2("shared-policy-groups/" + url.PathEscape(id))); err != nil {
		return fmt.Errorf("shared policy group deletion failed: %w", err)
	}

	return nil
}

// GetPluginSchema calls GET /management/v2/organizations/{org}/plugins/{type}/{id}/schema.
func (s *service) GetPluginSchema(pluginType, id string) (json.RawMessage, error) {
	data, err := s.client.Get(s.orgV2("plugins/" + url.PathEscape(pluginType) + "/" + url.PathEscape(id) + "/schema"))
	if err != nil {
		return nil, err
	}

	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}

	return raw(data), nil
}

func (s *service) userTokens(userID string) string {
	return s.orgV1("users/" + url.PathEscape(userID) + "/tokens")
}

func (s *service) ListUserTokens(userID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.userTokens(userID))
	if err != nil {
		return nil, fmt.Errorf("token list failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) CreateUserToken(userID, name string) (json.RawMessage, error) {
	data, err := s.client.Post(s.userTokens(userID), map[string]string{"name": name})
	if err != nil {
		return nil, fmt.Errorf("token creation failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) CurrentUserID() (string, error) {
	data, err := s.client.Get(s.orgV1("user"))
	if err != nil {
		return "", fmt.Errorf("current user read failed: %w", err)
	}

	var u struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(data, &u); err != nil || u.ID == "" {
		return "", fmt.Errorf("current user read failed: the answer carries no id")
	}

	return u.ID, nil
}

func (s *service) DeleteUserToken(userID, tokenID string) error {
	if err := s.client.Delete(s.userTokens(userID) + "/" + url.PathEscape(tokenID)); err != nil {
		return fmt.Errorf("token deletion failed: %w", err)
	}

	return nil
}

// ListAPIAudits calls GET {V2}/apis/{id}/audits, newest first, and redacts
// every entry's patch.
func (s *service) ListAPIAudits(apiID string, p ListAuditsParams) (*PaginatedResponse, error) {
	q := url.Values{}
	q.Set("page", client.Itoa(p.Page))
	q.Set("perPage", client.Itoa(p.PerPage))

	if len(p.Events) > 0 {
		q.Set("events", strings.Join(p.Events, ","))
	}

	if p.From != 0 {
		q.Set("from", i64toa(p.From))
	}

	if p.To != 0 {
		q.Set("to", i64toa(p.To))
	}

	data, err := s.client.Get(s.v2("apis/" + url.PathEscape(apiID) + "/audits?" + q.Encode()))
	if err != nil {
		return nil, fmt.Errorf("API audit failed: %w", err)
	}

	resp, err := parsePaginatedResponse(data)
	if err != nil {
		return nil, err
	}

	for i, item := range resp.Data {
		resp.Data[i] = redactPatch(item)
	}

	return resp, nil
}

// redactPatch masks secrets inside an audit entry's patch (a JSON patch
// held as a string) and in the rest of the entry.
func redactPatch(item json.RawMessage) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(item, &m) != nil {
		return item
	}

	if patch, isString := m["patch"].(string); isString && patch != "" {
		m["patch"] = redactPatchString(patch)
	}

	out, err := json.Marshal(m)
	if err != nil {
		return item
	}

	if red, err := redact.JSON(out); err == nil {
		return red
	}

	return out
}

// redactPatchString redacts an audit patch (a JSON Patch held as a
// string). A patch that does not parse is masked whole: it may hold
// anything (same rule as the ai deployable audit). Patch operations are
// masked by path first (maskPatchOps), then the document goes through the
// generic redactor.
func redactPatchString(patch string) string {
	var doc any

	dec := json.NewDecoder(strings.NewReader(patch))
	dec.UseNumber()

	if err := dec.Decode(&doc); err != nil || dec.More() {
		return redact.Mask
	}

	maskPatchOps(doc)

	red, err := redact.Marshal(doc)
	if err != nil {
		return redact.Mask
	}

	return string(red)
}

// maskPatchOps masks the value of every JSON Patch operation ({op, path,
// value}) the generic rules cannot link to a secret, because they see only
// the key "value":
//   - a path with a secret-named segment (…/apiKey, …/clientSecret);
//   - a path ending in /<index>/value: an item of a name/value list
//     (addHeaders, headers, properties) whose name is in a sibling the
//     operation does not carry, so it is masked whatever the name.
//
// Secret references (secret://, EL) are kept.
func maskPatchOps(v any) {
	switch n := v.(type) {
	case map[string]any:
		maskPatchOp(n)

		for _, c := range n {
			maskPatchOps(c)
		}
	case []any:
		for _, c := range n {
			maskPatchOps(c)
		}
	}
}

func maskPatchOp(n map[string]any) {
	op, _ := n["op"].(string)
	p, _ := n["path"].(string)

	if _, has := n["value"]; !has || op == "" || p == "" {
		return
	}

	if s, isString := n["value"].(string); isString && redact.IsReference(s) {
		return
	}

	segs := strings.Split(p, "/")
	for i := range segs {
		segs[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(segs[i])
	}

	for _, seg := range segs {
		if seg != "" && (redact.IsSecretKey(seg) || redact.IsSecretName(seg)) {
			n["value"] = redact.Mask

			return
		}
	}

	if l := len(segs); l >= 2 && segs[l-1] == "value" && isIndex(segs[l-2]) {
		if _, isObject := n["value"].(map[string]any); !isObject {
			n["value"] = redact.Mask
		}
	}
}

func isIndex(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		if r < '0' || r > '9' {
			return s == "-"
		}
	}

	return true
}

// ListAPIAuditEvents calls GET {V2}/apis/{id}/audits/events.
func (s *service) ListAPIAuditEvents(apiID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.v2("apis/" + url.PathEscape(apiID) + "/audits/events"))
	if err != nil {
		return nil, fmt.Errorf("API audit events failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) UpdateAPIFromImport(apiID string, body json.RawMessage) (json.RawMessage, error) {
	data, err := s.client.Put(s.v2("apis/"+url.PathEscape(apiID)+"/_import/definition"), body)
	if err != nil {
		return nil, fmt.Errorf("API import update failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) VerifyAPIPaths(apiID string, paths []string) (bool, string, error) {
	items := make([]map[string]string, 0, len(paths))
	for _, p := range paths {
		items = append(items, map[string]string{"path": p})
	}

	body := map[string]any{"paths": items}
	if apiID != "" {
		body["apiId"] = apiID
	}

	data, err := s.client.Post(s.v2("apis/_verify/paths"), body)
	if err != nil {
		return false, "", fmt.Errorf("context path check failed: %w", err)
	}

	var res struct {
		Reason string `json:"reason"`
		OK     bool   `json:"ok"`
	}

	if err := json.Unmarshal(data, &res); err != nil {
		return false, "", fmt.Errorf("failed to parse the context path check: %w", err)
	}

	return res.OK, res.Reason, nil
}

// GatewayServes reports whether a gateway with the sharding tags gwTags
// deploys an API with apiTags: a gateway without tags deploys every API;
// otherwise the API needs one of the gateway's tags and none of its
// excluded (!tag) ones.
func GatewayServes(gwTags, apiTags []string) bool {
	if len(gwTags) == 0 {
		return true
	}

	var include, exclude []string

	for _, t := range gwTags {
		t = strings.TrimSpace(t)
		if strings.HasPrefix(t, "!") {
			exclude = append(exclude, strings.TrimPrefix(t, "!"))
		} else if t != "" {
			include = append(include, t)
		}
	}

	for _, t := range apiTags {
		for _, e := range exclude {
			if t == e {
				return false
			}
		}
	}

	if len(include) == 0 {
		return true
	}

	for _, t := range apiTags {
		for _, i := range include {
			if t == i {
				return true
			}
		}
	}

	return false
}

// RunningInstances lists the running gateway instances (all pages, capped)
// as decoded objects.
func RunningInstances(svc InstanceService) ([]map[string]any, error) {
	all, err := FetchAllPages(func(page int) (*PaginatedResponse, error) {
		return svc.ListInstances(ListInstancesParams{Page: page, PerPage: 100})
	})
	if err != nil {
		return nil, err
	}

	out := make([]map[string]any, 0, len(all))

	for _, item := range all {
		var m map[string]any
		if json.Unmarshal(item, &m) == nil {
			out = append(out, m)
		}
	}

	return out, nil
}
