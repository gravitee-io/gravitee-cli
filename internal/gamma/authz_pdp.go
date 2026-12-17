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

// AuthzPDPService covers policy decision points and their AuthZEN endpoints.
type AuthzPDPService interface {
	// ListAuthzPDPs is GET {AUTHZ}/pdps (a bare array, no paging).
	ListAuthzPDPs() (Page, error)
	// GetAuthzPDP is GET {AUTHZ}/pdps/{id}.
	GetAuthzPDP(id string) ([]byte, error)
	// AuthzPDPSchemaProblems is GET {AUTHZ}/pdps/{id}/schema-problems.
	AuthzPDPSchemaProblems(id string, opts ListOpts) (Page, error)
	// AuthzPDPDraftPolicyProblems is GET {AUTHZ}/pdps/{id}/draft-policy-problems.
	AuthzPDPDraftPolicyProblems(id string) (Page, error)
	// CreateAuthzPDP is POST {AUTHZ}/pdps (201; PUBLISHED at once, SB-AZ-2).
	CreateAuthzPDP(body AuthzPDPCreate) ([]byte, error)
	// DeleteAuthzPDP is DELETE {AUTHZ}/pdps/{id} (204). It removes the PDP's
	// endpoints; the server refuses (409 PdpSoleTarget) while a policy has
	// the PDP as its only target.
	DeleteAuthzPDP(id string) error
	// SetAuthzPDPStrict is PUT {AUTHZ}/pdps/{id}/strict. The value applies
	// to every PDP with the same targetPdpId.
	SetAuthzPDPStrict(id string, strict bool) ([]byte, error)
	// AuthzShardingTags is GET {AUTHZ}/pdps/sharding-tags (bare array).
	AuthzShardingTags() (Page, error)
	// ListAuthzPDPEndpoints is GET {AUTHZ}/pdps/{pdpId}/endpoints (bare array).
	ListAuthzPDPEndpoints(pdpID string) (Page, error)
	// AddAuthzPDPEndpoint is POST {AUTHZ}/pdps/{pdpId}/endpoints (201; one
	// endpoint per targetPdpId and tag, else 409 EndpointAlreadyExists).
	AddAuthzPDPEndpoint(pdpID string, body AuthzEndpointCreate) ([]byte, error)
	// RemoveAuthzPDPEndpoint is DELETE {AUTHZ}/pdps/{pdpId}/endpoints/{endpointId}.
	RemoveAuthzPDPEndpoint(pdpID, endpointID string) error
}

// AuthzPDPCreate is the create body (AuthzPdpRequest).
type AuthzPDPCreate struct {
	Name        string `json:"name"`
	Strict      *bool  `json:"strict,omitempty"`
	Tag         string `json:"tag,omitempty"`
	TargetPdpID string `json:"targetPdpId,omitempty"`
}

// AuthzEndpointCreate is the endpoint body (AuthzEndpointRequest).
type AuthzEndpointCreate struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

// ListAuthzPDPs implements AuthzPDPService.
func (s *service) ListAuthzPDPs() (Page, error) {
	return s.list(s.authz().Lit("pdps"), BareArray{}, ListOpts{}, nil)
}

// GetAuthzPDP implements AuthzPDPService.
func (s *service) GetAuthzPDP(id string) ([]byte, error) {
	return s.get(s.authz().Lit("pdps").UUID(id).Build())
}

// AuthzPDPSchemaProblems implements AuthzPDPService.
func (s *service) AuthzPDPSchemaProblems(id string, opts ListOpts) (Page, error) {
	return s.list(s.authz().Lit("pdps").UUID(id).Lit("schema-problems"), AuthzPage{}, opts, nil)
}

// AuthzPDPDraftPolicyProblems implements AuthzPDPService.
func (s *service) AuthzPDPDraftPolicyProblems(id string) (Page, error) {
	return s.list(s.authz().Lit("pdps").UUID(id).Lit("draft-policy-problems"), BareArray{}, ListOpts{}, nil)
}

// CreateAuthzPDP implements AuthzPDPService.
func (s *service) CreateAuthzPDP(body AuthzPDPCreate) ([]byte, error) {
	path, err := s.authz().Lit("pdps").Build()

	return s.authzPost(path, err, body)
}

// DeleteAuthzPDP implements AuthzPDPService.
func (s *service) DeleteAuthzPDP(id string) error {
	return s.authzDelete(s.authz().Lit("pdps").UUID(id).Build())
}

// SetAuthzPDPStrict implements AuthzPDPService.
func (s *service) SetAuthzPDPStrict(id string, strict bool) ([]byte, error) {
	path, err := s.authz().Lit("pdps").UUID(id).Lit("strict").Build()

	return s.authzPut(path, err, map[string]bool{"strict": strict})
}

// AuthzShardingTags implements AuthzPDPService.
func (s *service) AuthzShardingTags() (Page, error) {
	return s.list(s.authz().Lit("pdps", "sharding-tags"), BareArray{}, ListOpts{}, nil)
}

// ListAuthzPDPEndpoints implements AuthzPDPService.
func (s *service) ListAuthzPDPEndpoints(pdpID string) (Page, error) {
	return s.list(s.authz().Lit("pdps").UUID(pdpID).Lit("endpoints"), BareArray{}, ListOpts{}, nil)
}

// AddAuthzPDPEndpoint implements AuthzPDPService.
func (s *service) AddAuthzPDPEndpoint(pdpID string, body AuthzEndpointCreate) ([]byte, error) {
	path, err := s.authz().Lit("pdps").UUID(pdpID).Lit("endpoints").Build()

	return s.authzPost(path, err, body)
}

// RemoveAuthzPDPEndpoint implements AuthzPDPService.
func (s *service) RemoveAuthzPDPEndpoint(pdpID, endpointID string) error {
	return s.authzDelete(s.authz().Lit("pdps").UUID(pdpID).Lit("endpoints").UUID(endpointID).Build())
}
