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
	"strconv"
)

// AuthzEntityService covers authorization entities. The path key of a single
// entity is its entityId, never the internal id.
type AuthzEntityService interface {
	// ListAuthzEntities is GET {AUTHZ}/entities with server-side filters.
	ListAuthzEntities(opts ListOpts, filter AuthzEntityFilter) (Page, error)
	// GetAuthzEntity is GET {AUTHZ}/entities/{entityId}.
	GetAuthzEntity(entityID string) ([]byte, error)
	// UpsertAuthzEntity is POST {AUTHZ}/entities. The server REPLACES an
	// existing entity in full (SB-AZ-1): callers that must not overwrite
	// check for the entity first.
	UpsertAuthzEntity(body json.RawMessage) ([]byte, error)
	// UpdateAuthzEntity reads the stored entity, applies the patch and PUTs
	// attributes, parents, targets and active. The raw read never leaves the
	// service, so a masked attribute is never written back.
	UpdateAuthzEntity(entityID string, patch AuthzEntityPatch) ([]byte, error)
	// DeleteAuthzEntity is DELETE {AUTHZ}/entities/{entityId}. It cascades
	// to children that have no other parent (SB-AZ-1).
	DeleteAuthzEntity(entityID string) error
	// AuthzEntityFacets is GET {AUTHZ}/entities/_facets.
	AuthzEntityFacets() ([]byte, error)
	// AuthzEntityChildrenCounts is GET {AUTHZ}/entities/_children-counts.
	AuthzEntityChildrenCounts(entityIDs []string) ([]byte, error)
	// AuthzEntityImportLimits is GET {AUTHZ}/entities/_import/_limits.
	AuthzEntityImportLimits() ([]byte, error)
	// ImportAuthzEntities is POST {AUTHZ}/entities/_import?dryRun=…: a
	// preview (dryRun true, persists nothing) or a run bound to the
	// preview's planHash (SB-AZ-4).
	ImportAuthzEntities(body json.RawMessage, dryRun bool) ([]byte, error)
	// BulkUpsertAuthzEntities is POST {AUTHZ}/entities/_bulk.
	BulkUpsertAuthzEntities(entities []json.RawMessage) ([]byte, error)
	// BulkDeleteAuthzEntities is POST {AUTHZ}/entities/_bulk-delete.
	BulkDeleteAuthzEntities(entityIDs []string) ([]byte, error)
	// BulkSetAuthzEntitiesActive is POST {AUTHZ}/entities/_bulk-active.
	BulkSetAuthzEntitiesActive(entityIDs []string, active bool) ([]byte, error)
}

// AuthzEntityFilter holds the server-side list filters; empty values are
// not sent.
type AuthzEntityFilter struct {
	EntityType       string
	Kind             string
	EntityIDPrefix   string
	ParentEntityID   string
	ParentEntityType string
	// Source is the entity source (local, gravitee-catalog, gravitee_am,
	// scim.<slug>); the server filters on it exactly.
	Source    string
	Active    *bool
	EntityIDs []string
}

func (f AuthzEntityFilter) values() url.Values {
	v := url.Values{}

	for k, val := range map[string]string{
		"entityType": f.EntityType, "kind": f.Kind, "entityIdPrefix": f.EntityIDPrefix,
		"parentEntityId": f.ParentEntityID, "parentEntityType": f.ParentEntityType, "source": f.Source,
	} {
		if val != "" {
			v.Set(k, val)
		}
	}

	if f.Active != nil {
		v.Set("active", strconv.FormatBool(*f.Active))
	}

	if len(f.EntityIDs) > 0 {
		v["entityId"] = append([]string(nil), f.EntityIDs...)
	}

	return v
}

// AuthzEntityRef is a parent reference.
type AuthzEntityRef struct {
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
}

// AuthzEntityPatch changes a stored entity. Attributes, when not nil,
// replaces the whole attribute map; SetAttributes and RemoveAttributes are
// then applied on top. A nil Parents, Targets or Active keeps the value.
type AuthzEntityPatch struct {
	Attributes       map[string]any
	SetAttributes    map[string]any
	RemoveAttributes []string
	Parents          *[]AuthzEntityRef
	Targets          *[]string
	Active           *bool
}

// ListAuthzEntities implements AuthzEntityService.
func (s *service) ListAuthzEntities(opts ListOpts, filter AuthzEntityFilter) (Page, error) {
	return s.list(s.authz().Lit("entities"), AuthzPage{}, opts, filter.values())
}

// GetAuthzEntity implements AuthzEntityService.
func (s *service) GetAuthzEntity(entityID string) ([]byte, error) {
	return s.get(s.authz().Lit("entities").ID(entityID).Build())
}

// UpsertAuthzEntity implements AuthzEntityService.
func (s *service) UpsertAuthzEntity(body json.RawMessage) ([]byte, error) {
	path, err := s.authz().Lit("entities").Build()

	return s.authzPost(path, err, body)
}

// UpdateAuthzEntity implements AuthzEntityService.
func (s *service) UpdateAuthzEntity(entityID string, patch AuthzEntityPatch) ([]byte, error) {
	b := s.authz().Lit("entities").ID(entityID)

	raw, err := s.mergeBaseUnredacted(b.Build())
	if err != nil {
		return nil, err
	}

	cur, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}

	attrs, _ := cur["attributes"].(map[string]any)
	if patch.Attributes != nil {
		attrs = patch.Attributes
	}

	if attrs == nil {
		attrs = map[string]any{}
	}

	for k, v := range patch.SetAttributes {
		attrs[k] = v
	}

	for _, k := range patch.RemoveAttributes {
		delete(attrs, k)
	}

	body := map[string]any{
		"attributes": attrs,
		"parents":    valueOr(cur["parents"], []any{}),
		"targets":    valueOr(cur["targets"], []any{}),
		"active":     valueOr(cur["active"], true),
	}

	if patch.Parents != nil {
		body["parents"] = *patch.Parents
	}

	if patch.Targets != nil {
		body["targets"] = *patch.Targets
	}

	if patch.Active != nil {
		body["active"] = *patch.Active
	}

	path, err := b.Build()

	return s.authzPut(path, err, body)
}

func valueOr(v, def any) any {
	if v == nil {
		return def
	}

	return v
}

// DeleteAuthzEntity implements AuthzEntityService.
func (s *service) DeleteAuthzEntity(entityID string) error {
	return s.authzDelete(s.authz().Lit("entities").ID(entityID).Build())
}

// AuthzEntityFacets implements AuthzEntityService.
func (s *service) AuthzEntityFacets() ([]byte, error) {
	return s.get(s.authz().Lit("entities", "_facets").Build())
}

// AuthzEntityChildrenCounts implements AuthzEntityService.
func (s *service) AuthzEntityChildrenCounts(entityIDs []string) ([]byte, error) {
	path, err := s.authz().Lit("entities", "_children-counts").Build()
	if err != nil {
		return nil, err
	}

	if len(entityIDs) > 0 {
		path += "?" + url.Values{"entityId": entityIDs}.Encode()
	}

	return s.get(path, nil)
}

// AuthzEntityImportLimits implements AuthzEntityService.
func (s *service) AuthzEntityImportLimits() ([]byte, error) {
	return s.get(s.authz().Lit("entities", "_import", "_limits").Build())
}

// ImportAuthzEntities implements AuthzEntityService.
func (s *service) ImportAuthzEntities(body json.RawMessage, dryRun bool) ([]byte, error) {
	path, err := s.authz().Lit("entities", "_import").Query("dryRun", strconv.FormatBool(dryRun)).Build()

	return s.authzPost(path, err, body)
}

// BulkUpsertAuthzEntities implements AuthzEntityService.
func (s *service) BulkUpsertAuthzEntities(entities []json.RawMessage) ([]byte, error) {
	path, err := s.authz().Lit("entities", "_bulk").Build()

	return s.authzPost(path, err, map[string]any{"entities": entities})
}

// BulkDeleteAuthzEntities implements AuthzEntityService.
func (s *service) BulkDeleteAuthzEntities(entityIDs []string) ([]byte, error) {
	path, err := s.authz().Lit("entities", "_bulk-delete").Build()

	return s.authzPost(path, err, map[string]any{"entityIds": entityIDs})
}

// BulkSetAuthzEntitiesActive implements AuthzEntityService.
func (s *service) BulkSetAuthzEntitiesActive(entityIDs []string, active bool) ([]byte, error) {
	path, err := s.authz().Lit("entities", "_bulk-active").Build()

	return s.authzPost(path, err, map[string]any{"active": active, "entityIds": entityIDs})
}
