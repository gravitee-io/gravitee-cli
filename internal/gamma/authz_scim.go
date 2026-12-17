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
	"encoding/json"
	"net/url"

	"gravitee.io/gctl/internal/client"
)

// AuthzScimService covers SCIM directory connections, syncs and sync runs.
// The server never returns a connection's token (SB-AZ-5); responses are
// redacted all the same.
type AuthzScimService interface {
	// ListScimConnections is GET {AUTHZ}/scim/connections (bare array).
	ListScimConnections() (Page, error)
	// GetScimConnection is GET {AUTHZ}/scim/connections/{id}.
	GetScimConnection(id string) ([]byte, error)
	// ScimConnectionCapabilities is GET …/connections/{id}/_capabilities.
	ScimConnectionCapabilities(id string) ([]byte, error)
	// ScimConnectionLimits is GET …/connections/_limits.
	ScimConnectionLimits() ([]byte, error)
	// CreateScimConnection is POST {AUTHZ}/scim/connections. The body
	// carries the directory token.
	CreateScimConnection(body json.RawMessage) ([]byte, error)
	// UpdateScimConnection reads the stored connection, applies the patch
	// (top-level keys replace) and PUTs the whole connection; an empty token
	// keeps the stored one (spec). The raw read never leaves the service.
	UpdateScimConnection(id string, patch map[string]any, token string) ([]byte, error)
	// DeleteScimConnection is DELETE {AUTHZ}/scim/connections/{id} (204).
	DeleteScimConnection(id string) error
	// TestScimConnection is POST …/connections/_test: an outbound probe
	// that stores nothing, except the capabilities of a stored connection
	// probed by connectionId.
	TestScimConnection(body json.RawMessage) ([]byte, error)
	// DiscoverScim is POST …/connections/_discover for a draft base URL.
	DiscoverScim(baseURL string) ([]byte, error)
	// RefreshScimCapabilities is POST …/connections/{id}/_discover; it
	// stores what the directory supports on the connection.
	RefreshScimCapabilities(id string) ([]byte, error)
	// ScimSyncStatus is GET {AUTHZ}/scim/syncs/{connectionId} (the latest run).
	ScimSyncStatus(connectionID string) ([]byte, error)
	// StartScimSync is POST {AUTHZ}/scim/syncs/{connectionId} (202).
	StartScimSync(connectionID string, full bool) ([]byte, error)
	// CancelScimSync is DELETE {AUTHZ}/scim/syncs/{connectionId} (202; 409
	// when nothing runs). It deletes nothing.
	CancelScimSync(connectionID string) error
	// PurgeScimSync is POST {AUTHZ}/scim/syncs/{connectionId}/_purge (202).
	PurgeScimSync(connectionID, scope string) ([]byte, error)
	// ListScimRuns is GET {AUTHZ}/scim/syncs/runs (1-based authz paging).
	ListScimRuns(opts ListOpts, connectionIDs, statuses []string) (Page, error)
	// LatestScimRuns is GET {AUTHZ}/scim/syncs/runs/_latest (bare array).
	LatestScimRuns() (Page, error)
	// GetScimRun is GET {AUTHZ}/scim/syncs/runs/{runId}.
	GetScimRun(runID string) ([]byte, error)
}

// scimReadOnlyKeys are response keys that are not part of the update body.
var scimReadOnlyKeys = []string{
	"id", "createdAt", "updatedAt", "environmentId", "source", "effectivePaginationMethod",
	"lastModifiedFrozen", "discovery", "lastFullSyncAt", "nextRunAt", "syncedUpTo",
}

// scimConnections is {AUTHZ}/scim/connections.
func (s *service) scimConnections() *client.PathBuilder {
	return s.authz().Lit("scim", "connections")
}

// scimSyncs is {AUTHZ}/scim/syncs.
func (s *service) scimSyncs() *client.PathBuilder {
	return s.authz().Lit("scim", "syncs")
}

// ListScimConnections implements AuthzScimService.
func (s *service) ListScimConnections() (Page, error) {
	return s.list(s.scimConnections(), BareArray{}, ListOpts{}, nil)
}

// GetScimConnection implements AuthzScimService.
func (s *service) GetScimConnection(id string) ([]byte, error) {
	return s.get(s.scimConnections().UUID(id).Build())
}

// ScimConnectionCapabilities implements AuthzScimService.
func (s *service) ScimConnectionCapabilities(id string) ([]byte, error) {
	return s.get(s.scimConnections().UUID(id).Lit("_capabilities").Build())
}

// ScimConnectionLimits implements AuthzScimService.
func (s *service) ScimConnectionLimits() ([]byte, error) {
	return s.get(s.scimConnections().Lit("_limits").Build())
}

// CreateScimConnection implements AuthzScimService.
func (s *service) CreateScimConnection(body json.RawMessage) ([]byte, error) {
	path, err := s.scimConnections().Build()

	return s.authzPost(path, err, body)
}

// UpdateScimConnection implements AuthzScimService.
func (s *service) UpdateScimConnection(id string, patch map[string]any, token string) ([]byte, error) {
	b := s.scimConnections().UUID(id)

	raw, err := s.mergeBaseUnredacted(b.Build())
	if err != nil {
		return nil, err
	}

	cur, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}

	for _, k := range scimReadOnlyKeys {
		delete(cur, k)
	}

	for k, v := range patch {
		cur[k] = v
	}

	delete(cur, "token")

	if token != "" {
		cur["token"] = token
	}

	path, err := b.Build()

	return s.authzPut(path, err, cur)
}

// DeleteScimConnection implements AuthzScimService.
func (s *service) DeleteScimConnection(id string) error {
	return s.authzDelete(s.scimConnections().UUID(id).Build())
}

// TestScimConnection implements AuthzScimService.
func (s *service) TestScimConnection(body json.RawMessage) ([]byte, error) {
	path, err := s.scimConnections().Lit("_test").Build()

	return s.authzPost(path, err, body)
}

// DiscoverScim implements AuthzScimService.
func (s *service) DiscoverScim(baseURL string) ([]byte, error) {
	path, err := s.scimConnections().Lit("_discover").Build()

	return s.authzPost(path, err, map[string]string{"baseUrl": baseURL})
}

// RefreshScimCapabilities implements AuthzScimService.
func (s *service) RefreshScimCapabilities(id string) ([]byte, error) {
	path, err := s.scimConnections().UUID(id).Lit("_discover").Build()

	return s.authzPost(path, err, nil)
}

// ScimSyncStatus implements AuthzScimService.
func (s *service) ScimSyncStatus(connectionID string) ([]byte, error) {
	return s.get(s.scimSyncs().UUID(connectionID).Build())
}

// StartScimSync implements AuthzScimService.
func (s *service) StartScimSync(connectionID string, full bool) ([]byte, error) {
	path, err := s.scimSyncs().UUID(connectionID).Build()

	return s.authzPost(path, err, map[string]bool{"full": full})
}

// CancelScimSync implements AuthzScimService.
func (s *service) CancelScimSync(connectionID string) error {
	return s.authzDelete(s.scimSyncs().UUID(connectionID).Build())
}

// PurgeScimSync implements AuthzScimService.
func (s *service) PurgeScimSync(connectionID, scope string) ([]byte, error) {
	path, err := s.scimSyncs().UUID(connectionID).Lit("_purge").Build()

	return s.authzPost(path, err, map[string]string{"scope": scope})
}

// ListScimRuns implements AuthzScimService.
func (s *service) ListScimRuns(opts ListOpts, connectionIDs, statuses []string) (Page, error) {
	extra := url.Values{}
	if len(connectionIDs) > 0 {
		extra["connectionId"] = append([]string(nil), connectionIDs...)
	}

	if len(statuses) > 0 {
		extra["status"] = append([]string(nil), statuses...)
	}

	return s.list(s.scimSyncs().Lit("runs"), AuthzPage{}, opts, extra)
}

// LatestScimRuns implements AuthzScimService.
func (s *service) LatestScimRuns() (Page, error) {
	return s.list(s.scimSyncs().Lit("runs", "_latest"), BareArray{}, ListOpts{}, nil)
}

// GetScimRun implements AuthzScimService.
func (s *service) GetScimRun(runID string) ([]byte, error) {
	return s.get(s.scimSyncs().Lit("runs").UUID(runID).Build())
}
