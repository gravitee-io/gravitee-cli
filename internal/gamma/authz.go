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
	"fmt"
	"net/url"
	"strings"

	"gravitee.io/gctl/internal/redact"
)

// AuthzService covers the authz module ({AUTHZ}): GAPL policies, entities,
// PDPs and their AuthZEN endpoints, schemas, evaluate, AM principal sync and
// SCIM directory sync. Owned by WP2. The area is split over authz.go
// (policies, evaluate, principal sync), authz_entity.go, authz_pdp.go,
// authz_schema.go and authz_scim.go.
//
// Request and response shapes: the authz module spec v3.1.1 plus the WP2
// spikes on 4.14.3 / authz 3.25.3 (SB-AZ-1…5, S5, S9 in spikes.md).
type AuthzService interface {
	AuthzPolicyService
	AuthzEntityService
	AuthzPDPService
	AuthzSchemaService
	AuthzScimService
}

// AuthzPolicyService covers GAPL policies, evaluate and AM principal sync.
type AuthzPolicyService interface {
	// ListAuthzPolicies is GET {AUTHZ}/policies (1-based; page=0 is a 400).
	// status filters on the server; the policy type has no working server
	// filter (05 F3), so callers filter it on the client.
	ListAuthzPolicies(opts ListOpts, status string) (Page, error)
	// GetAuthzPolicy is GET {AUTHZ}/policies/{id}.
	GetAuthzPolicy(id string) ([]byte, error)
	// CreateAuthzPolicy is POST {AUTHZ}/policies. kind is never sent: the
	// server documents it as deprecated with no effect.
	CreateAuthzPolicy(body AuthzPolicyCreate) ([]byte, error)
	// UpdateAuthzPolicy reads the stored policy, applies the patch and PUTs
	// the whole policy (PATCH is a 405). The raw read never leaves the
	// service.
	UpdateAuthzPolicy(id string, patch AuthzPolicyPatch) ([]byte, error)
	// DeployAuthzPolicy is POST {AUTHZ}/policies/{id}/deploy.
	DeployAuthzPolicy(id string) ([]byte, error)
	// DisableAuthzPolicy is POST {AUTHZ}/policies/{id}/disable.
	DisableAuthzPolicy(id string) ([]byte, error)
	// DeleteAuthzPolicy is DELETE {AUTHZ}/policies/{id} (204).
	DeleteAuthzPolicy(id string) error
	// ValidateAuthzPolicy is POST {AUTHZ}/policies/validate (persists nothing).
	ValidateAuthzPolicy(body AuthzPolicyValidate) ([]byte, error)
	// EvaluateAuthz is POST {AUTHZ}/evaluate (persists nothing).
	EvaluateAuthz(body AuthzEvaluateRequest) ([]byte, error)
	// AuthzUserSyncStatus is GET {AUTHZ}/users/sync.
	AuthzUserSyncStatus() ([]byte, error)
	// StartAuthzUserSync is POST {AUTHZ}/users/sync (202, or 409 while one runs).
	StartAuthzUserSync() ([]byte, error)
}

// AuthzPolicyCreate is the create body (AuthzPolicyRequest without kind).
type AuthzPolicyCreate struct {
	Name       string   `json:"name"`
	PolicyText string   `json:"policyText"`
	PolicyType string   `json:"policyType,omitempty"`
	Targets    []string `json:"targets,omitempty"`
}

// AuthzPolicyPatch changes a stored policy; a nil field keeps its value.
type AuthzPolicyPatch struct {
	Name       *string
	PolicyText *string
	Targets    *[]string
}

// AuthzPolicyValidate is the validate body (PolicyValidationRequest).
type AuthzPolicyValidate struct {
	ID         string   `json:"id,omitempty"`
	Name       string   `json:"name,omitempty"`
	PolicyText string   `json:"policyText"`
	Targets    []string `json:"targets,omitempty"`
}

// AuthzEvaluateCell is one evaluate request. Principal, action and resource
// are GAPL entity references such as User::"id".
type AuthzEvaluateCell struct {
	Principal string         `json:"principal"`
	Action    string         `json:"action"`
	Resource  string         `json:"resource"`
	Context   map[string]any `json:"context,omitempty"`
}

// AuthzEvaluateRequest is the evaluate body.
type AuthzEvaluateRequest struct {
	Requests      []AuthzEvaluateCell `json:"requests"`
	IncludeDrafts bool                `json:"includeDrafts"`
}

// authzPut performs a PUT and redacts the response. (Area-local helpers
// carry the area name so no two area files define the same method.)
func (s *service) authzPut(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	return redactOrEmpty(resp)
}

// authzPost performs a POST and redacts the response; an empty body (202
// without content) stays empty.
func (s *service) authzPost(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Post(path, body)
	if err != nil {
		return nil, err
	}

	return redactOrEmpty(resp)
}

// authzDelete performs a DELETE.
func (s *service) authzDelete(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

func redactOrEmpty(resp []byte) ([]byte, error) {
	if len(resp) == 0 {
		return []byte("{}"), nil
	}

	return redact.JSON(resp)
}

// ListAuthzPolicies implements AuthzPolicyService.
func (s *service) ListAuthzPolicies(opts ListOpts, status string) (Page, error) {
	extra := url.Values{}
	if status != "" {
		extra.Set("status", status)
	}

	return s.list(s.authz().Lit("policies"), AuthzPage{}, opts, extra)
}

// GetAuthzPolicy implements AuthzPolicyService.
func (s *service) GetAuthzPolicy(id string) ([]byte, error) {
	return s.get(s.authz().Lit("policies").UUID(id).Build())
}

// CreateAuthzPolicy implements AuthzPolicyService.
func (s *service) CreateAuthzPolicy(body AuthzPolicyCreate) ([]byte, error) {
	path, err := s.authz().Lit("policies").Build()

	return s.authzPost(path, err, body)
}

// authzPolicyPut is UpdateAuthzPolicyRequest: name, policyText, targets.
type authzPolicyPut struct {
	Name       string   `json:"name"`
	PolicyText string   `json:"policyText"`
	Targets    []string `json:"targets"`
}

// UpdateAuthzPolicy implements AuthzPolicyService.
func (s *service) UpdateAuthzPolicy(id string, patch AuthzPolicyPatch) ([]byte, error) {
	b := s.authz().Lit("policies").UUID(id)

	raw, err := s.mergeBaseUnredacted(b.Build())
	if err != nil {
		return nil, err
	}

	var cur authzPolicyPut
	if derr := decode(raw, &cur); derr != nil {
		return nil, derr
	}

	if patch.Name != nil {
		cur.Name = *patch.Name
	}

	if patch.PolicyText != nil {
		cur.PolicyText = *patch.PolicyText
	}

	if patch.Targets != nil {
		cur.Targets = *patch.Targets
	}

	if cur.Targets == nil {
		cur.Targets = []string{}
	}

	path, err := b.Build()

	return s.authzPut(path, err, cur)
}

// DeployAuthzPolicy implements AuthzPolicyService.
func (s *service) DeployAuthzPolicy(id string) ([]byte, error) {
	path, err := s.authz().Lit("policies").UUID(id).Lit("deploy").Build()

	return s.authzPost(path, err, nil)
}

// DisableAuthzPolicy implements AuthzPolicyService.
func (s *service) DisableAuthzPolicy(id string) ([]byte, error) {
	path, err := s.authz().Lit("policies").UUID(id).Lit("disable").Build()

	return s.authzPost(path, err, nil)
}

// DeleteAuthzPolicy implements AuthzPolicyService.
func (s *service) DeleteAuthzPolicy(id string) error {
	return s.authzDelete(s.authz().Lit("policies").UUID(id).Build())
}

// ValidateAuthzPolicy implements AuthzPolicyService.
func (s *service) ValidateAuthzPolicy(body AuthzPolicyValidate) ([]byte, error) {
	path, err := s.authz().Lit("policies", "validate").Build()

	return s.authzPost(path, err, body)
}

// EvaluateAuthz implements AuthzPolicyService.
func (s *service) EvaluateAuthz(body AuthzEvaluateRequest) ([]byte, error) {
	path, err := s.authz().Lit("evaluate").Build()

	return s.authzPost(path, err, body)
}

// AuthzUserSyncStatus implements AuthzPolicyService.
func (s *service) AuthzUserSyncStatus() ([]byte, error) {
	return s.get(s.authz().Lit("users", "sync").Build())
}

// StartAuthzUserSync implements AuthzPolicyService.
func (s *service) StartAuthzUserSync() ([]byte, error) {
	path, err := s.authz().Lit("users", "sync").Build()

	return s.authzPost(path, err, nil)
}

// decodeObject decodes a raw JSON object into a generic map, keeping numbers
// as json.Number so a PUT round trip never reformats them.
func decodeObject(raw []byte) (map[string]any, error) {
	var m map[string]any

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("failed to parse the server response: %w", err)
	}

	if m == nil {
		return nil, fmt.Errorf("failed to parse the server response: not an object")
	}

	return m, nil
}

// mergeBaseUnredacted reads the stored object of a read-merge-PUT raw (a
// redacted read would write the mask back over its secrets) and registers
// every secret it holds with the known-secrets scrubber before the PUT
// sends them, so a server error that echoes the request is scrubbed
// (SEC-03, review SR-WP2-02). The raw body never leaves the service.
func (s *service) mergeBaseUnredacted(path string, err error) ([]byte, error) {
	raw, err := s.getUnredacted(path, err)
	if err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var v any
	if dec.Decode(&v) == nil {
		registerStoredSecrets(v, false)
	}

	return raw, nil
}

// registerStoredSecrets registers every string under a secret key, and every
// span a value pattern would mask (a password in a URL or in text).
func registerStoredSecrets(v any, underSecret bool) {
	switch n := v.(type) {
	case map[string]any:
		for k, c := range n {
			registerStoredSecrets(c, underSecret || redact.IsSecretKey(k))
		}
	case []any:
		for _, c := range n {
			registerStoredSecrets(c, underSecret)
		}
	case string:
		if underSecret {
			redact.RegisterKnown(n)

			return
		}

		for _, span := range maskedSpans(n, redact.String(n)) {
			redact.RegisterKnown(span)

			// A URL userinfo is user:password; the password alone is
			// what an echo is most likely to carry.
			if _, pass, ok := strings.Cut(span, ":"); ok {
				redact.RegisterKnown(pass)
			}
		}
	}
}

// maskedSpans returns the parts of orig that redaction replaced by the mask
// in red. When the two cannot be aligned, the whole of orig is returned.
func maskedSpans(orig, red string) []string {
	pieces := strings.Split(red, redact.Mask)
	if len(pieces) < 2 {
		return nil
	}

	if !strings.HasPrefix(orig, pieces[0]) {
		return []string{orig}
	}

	var out []string

	pos := len(pieces[0])

	for i := 1; i < len(pieces); i++ {
		p, rest := pieces[i], orig[pos:]

		var idx int

		switch {
		case i == len(pieces)-1:
			if !strings.HasSuffix(rest, p) {
				return []string{orig}
			}

			idx = len(rest) - len(p)
		case p == "":
			return []string{orig}
		default:
			idx = strings.Index(rest, p)
			if idx < 0 {
				return []string{orig}
			}
		}

		out = append(out, rest[:idx])
		pos += idx + len(p)
	}

	return out
}
