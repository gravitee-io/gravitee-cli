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

import "encoding/json"

// MockAuthz is the test double for AuthzService (WP2). An unset func field
// makes the method fail with errNotMocked.
type MockAuthz struct {
	ListAuthzPoliciesFunc           func(opts ListOpts, status string) (Page, error)
	GetAuthzPolicyFunc              func(id string) ([]byte, error)
	CreateAuthzPolicyFunc           func(body AuthzPolicyCreate) ([]byte, error)
	UpdateAuthzPolicyFunc           func(id string, patch AuthzPolicyPatch) ([]byte, error)
	DeployAuthzPolicyFunc           func(id string) ([]byte, error)
	DisableAuthzPolicyFunc          func(id string) ([]byte, error)
	DeleteAuthzPolicyFunc           func(id string) error
	ValidateAuthzPolicyFunc         func(body AuthzPolicyValidate) ([]byte, error)
	EvaluateAuthzFunc               func(body AuthzEvaluateRequest) ([]byte, error)
	AuthzUserSyncStatusFunc         func() ([]byte, error)
	StartAuthzUserSyncFunc          func() ([]byte, error)
	ListAuthzEntitiesFunc           func(opts ListOpts, filter AuthzEntityFilter) (Page, error)
	GetAuthzEntityFunc              func(entityID string) ([]byte, error)
	UpsertAuthzEntityFunc           func(body json.RawMessage) ([]byte, error)
	UpdateAuthzEntityFunc           func(entityID string, patch AuthzEntityPatch) ([]byte, error)
	DeleteAuthzEntityFunc           func(entityID string) error
	AuthzEntityFacetsFunc           func() ([]byte, error)
	AuthzEntityChildrenCountsFunc   func(entityIDs []string) ([]byte, error)
	AuthzEntityImportLimitsFunc     func() ([]byte, error)
	ImportAuthzEntitiesFunc         func(body json.RawMessage, dryRun bool) ([]byte, error)
	BulkUpsertAuthzEntitiesFunc     func(entities []json.RawMessage) ([]byte, error)
	BulkDeleteAuthzEntitiesFunc     func(entityIDs []string) ([]byte, error)
	BulkSetAuthzEntitiesActiveFunc  func(entityIDs []string, active bool) ([]byte, error)
	ListAuthzPDPsFunc               func() (Page, error)
	GetAuthzPDPFunc                 func(id string) ([]byte, error)
	AuthzPDPSchemaProblemsFunc      func(id string, opts ListOpts) (Page, error)
	AuthzPDPDraftPolicyProblemsFunc func(id string) (Page, error)
	CreateAuthzPDPFunc              func(body AuthzPDPCreate) ([]byte, error)
	DeleteAuthzPDPFunc              func(id string) error
	SetAuthzPDPStrictFunc           func(id string, strict bool) ([]byte, error)
	AuthzShardingTagsFunc           func() (Page, error)
	ListAuthzPDPEndpointsFunc       func(pdpID string) (Page, error)
	AddAuthzPDPEndpointFunc         func(pdpID string, body AuthzEndpointCreate) ([]byte, error)
	RemoveAuthzPDPEndpointFunc      func(pdpID, endpointID string) error
	GetAuthzBaseSchemaFunc          func() ([]byte, error)
	GetAuthzBaseSchemaParsedFunc    func() ([]byte, error)
	SetAuthzBaseSchemaFunc          func(schema string) ([]byte, error)
	DeleteAuthzBaseSchemaFunc       func() error
	ValidateAuthzSchemaFunc         func(schema string) ([]byte, error)
	ListAuthzSchemasFunc            func() (Page, error)
	AuthzSchemaParsedFunc           func(id string) ([]byte, error)
	CreateAuthzSchemaFunc           func(body AuthzSchemaDocument) ([]byte, error)
	UpdateAuthzSchemaFunc           func(id string, patch AuthzSchemaPatch) ([]byte, error)
	ReplaceAuthzSchemaFunc          func(id string, body AuthzSchemaDocument) ([]byte, error)
	DeleteAuthzSchemaFunc           func(id string) error
	AuthzSchemaImpactFunc           func(body AuthzSchemaDocument) ([]byte, error)
	AuthzSchemaDeleteImpactFunc     func(id string) ([]byte, error)
	ListScimConnectionsFunc         func() (Page, error)
	GetScimConnectionFunc           func(id string) ([]byte, error)
	ScimConnectionCapabilitiesFunc  func(id string) ([]byte, error)
	ScimConnectionLimitsFunc        func() ([]byte, error)
	CreateScimConnectionFunc        func(body json.RawMessage) ([]byte, error)
	UpdateScimConnectionFunc        func(id string, patch map[string]any, token string) ([]byte, error)
	DeleteScimConnectionFunc        func(id string) error
	TestScimConnectionFunc          func(body json.RawMessage) ([]byte, error)
	DiscoverScimFunc                func(baseURL string) ([]byte, error)
	RefreshScimCapabilitiesFunc     func(id string) ([]byte, error)
	ScimSyncStatusFunc              func(connectionID string) ([]byte, error)
	StartScimSyncFunc               func(connectionID string, full bool) ([]byte, error)
	CancelScimSyncFunc              func(connectionID string) error
	PurgeScimSyncFunc               func(connectionID, scope string) ([]byte, error)
	ListScimRunsFunc                func(opts ListOpts, connectionIDs, statuses []string) (Page, error)
	LatestScimRunsFunc              func() (Page, error)
	GetScimRunFunc                  func(runID string) ([]byte, error)
}

// ListAuthzPolicies implements AuthzService.
func (m *MockAuthz) ListAuthzPolicies(opts ListOpts, status string) (Page, error) {
	if m.ListAuthzPoliciesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAuthzPoliciesFunc(opts, status)
}

// GetAuthzPolicy implements AuthzService.
func (m *MockAuthz) GetAuthzPolicy(id string) ([]byte, error) {
	if m.GetAuthzPolicyFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAuthzPolicyFunc(id)
}

// CreateAuthzPolicy implements AuthzService.
func (m *MockAuthz) CreateAuthzPolicy(body AuthzPolicyCreate) ([]byte, error) {
	if m.CreateAuthzPolicyFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateAuthzPolicyFunc(body)
}

// UpdateAuthzPolicy implements AuthzService.
func (m *MockAuthz) UpdateAuthzPolicy(id string, patch AuthzPolicyPatch) ([]byte, error) {
	if m.UpdateAuthzPolicyFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateAuthzPolicyFunc(id, patch)
}

// DeployAuthzPolicy implements AuthzService.
func (m *MockAuthz) DeployAuthzPolicy(id string) ([]byte, error) {
	if m.DeployAuthzPolicyFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployAuthzPolicyFunc(id)
}

// DisableAuthzPolicy implements AuthzService.
func (m *MockAuthz) DisableAuthzPolicy(id string) ([]byte, error) {
	if m.DisableAuthzPolicyFunc == nil {
		return nil, errNotMocked
	}

	return m.DisableAuthzPolicyFunc(id)
}

// DeleteAuthzPolicy implements AuthzService.
func (m *MockAuthz) DeleteAuthzPolicy(id string) error {
	if m.DeleteAuthzPolicyFunc == nil {
		return errNotMocked
	}

	return m.DeleteAuthzPolicyFunc(id)
}

// ValidateAuthzPolicy implements AuthzService.
func (m *MockAuthz) ValidateAuthzPolicy(body AuthzPolicyValidate) ([]byte, error) {
	if m.ValidateAuthzPolicyFunc == nil {
		return nil, errNotMocked
	}

	return m.ValidateAuthzPolicyFunc(body)
}

// EvaluateAuthz implements AuthzService.
func (m *MockAuthz) EvaluateAuthz(body AuthzEvaluateRequest) ([]byte, error) {
	if m.EvaluateAuthzFunc == nil {
		return nil, errNotMocked
	}

	return m.EvaluateAuthzFunc(body)
}

// AuthzUserSyncStatus implements AuthzService.
func (m *MockAuthz) AuthzUserSyncStatus() ([]byte, error) {
	if m.AuthzUserSyncStatusFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzUserSyncStatusFunc()
}

// StartAuthzUserSync implements AuthzService.
func (m *MockAuthz) StartAuthzUserSync() ([]byte, error) {
	if m.StartAuthzUserSyncFunc == nil {
		return nil, errNotMocked
	}

	return m.StartAuthzUserSyncFunc()
}

// ListAuthzEntities implements AuthzService.
func (m *MockAuthz) ListAuthzEntities(opts ListOpts, filter AuthzEntityFilter) (Page, error) {
	if m.ListAuthzEntitiesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAuthzEntitiesFunc(opts, filter)
}

// GetAuthzEntity implements AuthzService.
func (m *MockAuthz) GetAuthzEntity(entityID string) ([]byte, error) {
	if m.GetAuthzEntityFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAuthzEntityFunc(entityID)
}

// UpsertAuthzEntity implements AuthzService.
func (m *MockAuthz) UpsertAuthzEntity(body json.RawMessage) ([]byte, error) {
	if m.UpsertAuthzEntityFunc == nil {
		return nil, errNotMocked
	}

	return m.UpsertAuthzEntityFunc(body)
}

// UpdateAuthzEntity implements AuthzService.
func (m *MockAuthz) UpdateAuthzEntity(entityID string, patch AuthzEntityPatch) ([]byte, error) {
	if m.UpdateAuthzEntityFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateAuthzEntityFunc(entityID, patch)
}

// DeleteAuthzEntity implements AuthzService.
func (m *MockAuthz) DeleteAuthzEntity(entityID string) error {
	if m.DeleteAuthzEntityFunc == nil {
		return errNotMocked
	}

	return m.DeleteAuthzEntityFunc(entityID)
}

// AuthzEntityFacets implements AuthzService.
func (m *MockAuthz) AuthzEntityFacets() ([]byte, error) {
	if m.AuthzEntityFacetsFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzEntityFacetsFunc()
}

// AuthzEntityChildrenCounts implements AuthzService.
func (m *MockAuthz) AuthzEntityChildrenCounts(entityIDs []string) ([]byte, error) {
	if m.AuthzEntityChildrenCountsFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzEntityChildrenCountsFunc(entityIDs)
}

// AuthzEntityImportLimits implements AuthzService.
func (m *MockAuthz) AuthzEntityImportLimits() ([]byte, error) {
	if m.AuthzEntityImportLimitsFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzEntityImportLimitsFunc()
}

// ImportAuthzEntities implements AuthzService.
func (m *MockAuthz) ImportAuthzEntities(body json.RawMessage, dryRun bool) ([]byte, error) {
	if m.ImportAuthzEntitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportAuthzEntitiesFunc(body, dryRun)
}

// BulkUpsertAuthzEntities implements AuthzService.
func (m *MockAuthz) BulkUpsertAuthzEntities(entities []json.RawMessage) ([]byte, error) {
	if m.BulkUpsertAuthzEntitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.BulkUpsertAuthzEntitiesFunc(entities)
}

// BulkDeleteAuthzEntities implements AuthzService.
func (m *MockAuthz) BulkDeleteAuthzEntities(entityIDs []string) ([]byte, error) {
	if m.BulkDeleteAuthzEntitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.BulkDeleteAuthzEntitiesFunc(entityIDs)
}

// BulkSetAuthzEntitiesActive implements AuthzService.
func (m *MockAuthz) BulkSetAuthzEntitiesActive(entityIDs []string, active bool) ([]byte, error) {
	if m.BulkSetAuthzEntitiesActiveFunc == nil {
		return nil, errNotMocked
	}

	return m.BulkSetAuthzEntitiesActiveFunc(entityIDs, active)
}

// ListAuthzPDPs implements AuthzService.
func (m *MockAuthz) ListAuthzPDPs() (Page, error) {
	if m.ListAuthzPDPsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAuthzPDPsFunc()
}

// GetAuthzPDP implements AuthzService.
func (m *MockAuthz) GetAuthzPDP(id string) ([]byte, error) {
	if m.GetAuthzPDPFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAuthzPDPFunc(id)
}

// AuthzPDPSchemaProblems implements AuthzService.
func (m *MockAuthz) AuthzPDPSchemaProblems(id string, opts ListOpts) (Page, error) {
	if m.AuthzPDPSchemaProblemsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AuthzPDPSchemaProblemsFunc(id, opts)
}

// AuthzPDPDraftPolicyProblems implements AuthzService.
func (m *MockAuthz) AuthzPDPDraftPolicyProblems(id string) (Page, error) {
	if m.AuthzPDPDraftPolicyProblemsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AuthzPDPDraftPolicyProblemsFunc(id)
}

// CreateAuthzPDP implements AuthzService.
func (m *MockAuthz) CreateAuthzPDP(body AuthzPDPCreate) ([]byte, error) {
	if m.CreateAuthzPDPFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateAuthzPDPFunc(body)
}

// DeleteAuthzPDP implements AuthzService.
func (m *MockAuthz) DeleteAuthzPDP(id string) error {
	if m.DeleteAuthzPDPFunc == nil {
		return errNotMocked
	}

	return m.DeleteAuthzPDPFunc(id)
}

// SetAuthzPDPStrict implements AuthzService.
func (m *MockAuthz) SetAuthzPDPStrict(id string, strict bool) ([]byte, error) {
	if m.SetAuthzPDPStrictFunc == nil {
		return nil, errNotMocked
	}

	return m.SetAuthzPDPStrictFunc(id, strict)
}

// AuthzShardingTags implements AuthzService.
func (m *MockAuthz) AuthzShardingTags() (Page, error) {
	if m.AuthzShardingTagsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AuthzShardingTagsFunc()
}

// ListAuthzPDPEndpoints implements AuthzService.
func (m *MockAuthz) ListAuthzPDPEndpoints(pdpID string) (Page, error) {
	if m.ListAuthzPDPEndpointsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAuthzPDPEndpointsFunc(pdpID)
}

// AddAuthzPDPEndpoint implements AuthzService.
func (m *MockAuthz) AddAuthzPDPEndpoint(pdpID string, body AuthzEndpointCreate) ([]byte, error) {
	if m.AddAuthzPDPEndpointFunc == nil {
		return nil, errNotMocked
	}

	return m.AddAuthzPDPEndpointFunc(pdpID, body)
}

// RemoveAuthzPDPEndpoint implements AuthzService.
func (m *MockAuthz) RemoveAuthzPDPEndpoint(pdpID, endpointID string) error {
	if m.RemoveAuthzPDPEndpointFunc == nil {
		return errNotMocked
	}

	return m.RemoveAuthzPDPEndpointFunc(pdpID, endpointID)
}

// GetAuthzBaseSchema implements AuthzService.
func (m *MockAuthz) GetAuthzBaseSchema() ([]byte, error) {
	if m.GetAuthzBaseSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAuthzBaseSchemaFunc()
}

// GetAuthzBaseSchemaParsed implements AuthzService.
func (m *MockAuthz) GetAuthzBaseSchemaParsed() ([]byte, error) {
	if m.GetAuthzBaseSchemaParsedFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAuthzBaseSchemaParsedFunc()
}

// SetAuthzBaseSchema implements AuthzService.
func (m *MockAuthz) SetAuthzBaseSchema(schema string) ([]byte, error) {
	if m.SetAuthzBaseSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.SetAuthzBaseSchemaFunc(schema)
}

// DeleteAuthzBaseSchema implements AuthzService.
func (m *MockAuthz) DeleteAuthzBaseSchema() error {
	if m.DeleteAuthzBaseSchemaFunc == nil {
		return errNotMocked
	}

	return m.DeleteAuthzBaseSchemaFunc()
}

// ValidateAuthzSchema implements AuthzService.
func (m *MockAuthz) ValidateAuthzSchema(schema string) ([]byte, error) {
	if m.ValidateAuthzSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.ValidateAuthzSchemaFunc(schema)
}

// ListAuthzSchemas implements AuthzService.
func (m *MockAuthz) ListAuthzSchemas() (Page, error) {
	if m.ListAuthzSchemasFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAuthzSchemasFunc()
}

// AuthzSchemaParsed implements AuthzService.
func (m *MockAuthz) AuthzSchemaParsed(id string) ([]byte, error) {
	if m.AuthzSchemaParsedFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzSchemaParsedFunc(id)
}

// CreateAuthzSchema implements AuthzService.
func (m *MockAuthz) CreateAuthzSchema(body AuthzSchemaDocument) ([]byte, error) {
	if m.CreateAuthzSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateAuthzSchemaFunc(body)
}

// UpdateAuthzSchema implements AuthzService.
func (m *MockAuthz) UpdateAuthzSchema(id string, patch AuthzSchemaPatch) ([]byte, error) {
	if m.UpdateAuthzSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateAuthzSchemaFunc(id, patch)
}

// ReplaceAuthzSchema implements AuthzService.
func (m *MockAuthz) ReplaceAuthzSchema(id string, body AuthzSchemaDocument) ([]byte, error) {
	if m.ReplaceAuthzSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.ReplaceAuthzSchemaFunc(id, body)
}

// DeleteAuthzSchema implements AuthzService.
func (m *MockAuthz) DeleteAuthzSchema(id string) error {
	if m.DeleteAuthzSchemaFunc == nil {
		return errNotMocked
	}

	return m.DeleteAuthzSchemaFunc(id)
}

// AuthzSchemaImpact implements AuthzService.
func (m *MockAuthz) AuthzSchemaImpact(body AuthzSchemaDocument) ([]byte, error) {
	if m.AuthzSchemaImpactFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzSchemaImpactFunc(body)
}

// AuthzSchemaDeleteImpact implements AuthzService.
func (m *MockAuthz) AuthzSchemaDeleteImpact(id string) ([]byte, error) {
	if m.AuthzSchemaDeleteImpactFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthzSchemaDeleteImpactFunc(id)
}

// ListScimConnections implements AuthzService.
func (m *MockAuthz) ListScimConnections() (Page, error) {
	if m.ListScimConnectionsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListScimConnectionsFunc()
}

// GetScimConnection implements AuthzService.
func (m *MockAuthz) GetScimConnection(id string) ([]byte, error) {
	if m.GetScimConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.GetScimConnectionFunc(id)
}

// ScimConnectionCapabilities implements AuthzService.
func (m *MockAuthz) ScimConnectionCapabilities(id string) ([]byte, error) {
	if m.ScimConnectionCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.ScimConnectionCapabilitiesFunc(id)
}

// ScimConnectionLimits implements AuthzService.
func (m *MockAuthz) ScimConnectionLimits() ([]byte, error) {
	if m.ScimConnectionLimitsFunc == nil {
		return nil, errNotMocked
	}

	return m.ScimConnectionLimitsFunc()
}

// CreateScimConnection implements AuthzService.
func (m *MockAuthz) CreateScimConnection(body json.RawMessage) ([]byte, error) {
	if m.CreateScimConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateScimConnectionFunc(body)
}

// UpdateScimConnection implements AuthzService.
func (m *MockAuthz) UpdateScimConnection(id string, patch map[string]any, token string) ([]byte, error) {
	if m.UpdateScimConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateScimConnectionFunc(id, patch, token)
}

// DeleteScimConnection implements AuthzService.
func (m *MockAuthz) DeleteScimConnection(id string) error {
	if m.DeleteScimConnectionFunc == nil {
		return errNotMocked
	}

	return m.DeleteScimConnectionFunc(id)
}

// TestScimConnection implements AuthzService.
func (m *MockAuthz) TestScimConnection(body json.RawMessage) ([]byte, error) {
	if m.TestScimConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.TestScimConnectionFunc(body)
}

// DiscoverScim implements AuthzService.
func (m *MockAuthz) DiscoverScim(baseURL string) ([]byte, error) {
	if m.DiscoverScimFunc == nil {
		return nil, errNotMocked
	}

	return m.DiscoverScimFunc(baseURL)
}

// RefreshScimCapabilities implements AuthzService.
func (m *MockAuthz) RefreshScimCapabilities(id string) ([]byte, error) {
	if m.RefreshScimCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.RefreshScimCapabilitiesFunc(id)
}

// ScimSyncStatus implements AuthzService.
func (m *MockAuthz) ScimSyncStatus(connectionID string) ([]byte, error) {
	if m.ScimSyncStatusFunc == nil {
		return nil, errNotMocked
	}

	return m.ScimSyncStatusFunc(connectionID)
}

// StartScimSync implements AuthzService.
func (m *MockAuthz) StartScimSync(connectionID string, full bool) ([]byte, error) {
	if m.StartScimSyncFunc == nil {
		return nil, errNotMocked
	}

	return m.StartScimSyncFunc(connectionID, full)
}

// CancelScimSync implements AuthzService.
func (m *MockAuthz) CancelScimSync(connectionID string) error {
	if m.CancelScimSyncFunc == nil {
		return errNotMocked
	}

	return m.CancelScimSyncFunc(connectionID)
}

// PurgeScimSync implements AuthzService.
func (m *MockAuthz) PurgeScimSync(connectionID, scope string) ([]byte, error) {
	if m.PurgeScimSyncFunc == nil {
		return nil, errNotMocked
	}

	return m.PurgeScimSyncFunc(connectionID, scope)
}

// ListScimRuns implements AuthzService.
func (m *MockAuthz) ListScimRuns(opts ListOpts, connectionIDs, statuses []string) (Page, error) {
	if m.ListScimRunsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListScimRunsFunc(opts, connectionIDs, statuses)
}

// LatestScimRuns implements AuthzService.
func (m *MockAuthz) LatestScimRuns() (Page, error) {
	if m.LatestScimRunsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.LatestScimRunsFunc()
}

// GetScimRun implements AuthzService.
func (m *MockAuthz) GetScimRun(runID string) ([]byte, error) {
	if m.GetScimRunFunc == nil {
		return nil, errNotMocked
	}

	return m.GetScimRunFunc(runID)
}
