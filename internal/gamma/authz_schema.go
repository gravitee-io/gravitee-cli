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
	"net/http"

	"gravitee.io/gctl/internal/client"
)

// AuthzSchemaService covers the single environment schema (/schema, the
// "base" schema) and the named schema documents (/schemas), one per PDP
// target.
type AuthzSchemaService interface {
	// GetAuthzBaseSchema is GET {AUTHZ}/schema.
	GetAuthzBaseSchema() ([]byte, error)
	// GetAuthzBaseSchemaParsed is GET {AUTHZ}/schema/parsed.
	GetAuthzBaseSchemaParsed() ([]byte, error)
	// SetAuthzBaseSchema is PUT {AUTHZ}/schema (deprecated by the server).
	SetAuthzBaseSchema(schema string) ([]byte, error)
	// DeleteAuthzBaseSchema is DELETE {AUTHZ}/schema (deprecated by the server).
	DeleteAuthzBaseSchema() error
	// ValidateAuthzSchema is POST {AUTHZ}/schema/validate (persists nothing).
	ValidateAuthzSchema(schema string) ([]byte, error)
	// ListAuthzSchemas is GET {AUTHZ}/schemas (a bare array). There is no
	// single-schema GET (405), so callers filter the list.
	ListAuthzSchemas() (Page, error)
	// AuthzSchemaParsed is GET {AUTHZ}/schemas/{id}/parsed.
	AuthzSchemaParsed(id string) ([]byte, error)
	// CreateAuthzSchema is POST {AUTHZ}/schemas (409 SchemaTargetTaken when
	// a target already holds a document).
	CreateAuthzSchema(body AuthzSchemaDocument) ([]byte, error)
	// UpdateAuthzSchema reads the stored document (from the list; there is
	// no single GET), applies the patch and PUTs name, schema and targets
	// (all required). The raw read never leaves the service.
	UpdateAuthzSchema(id string, patch AuthzSchemaPatch) ([]byte, error)
	// ReplaceAuthzSchema is PUT {AUTHZ}/schemas/{id} with a whole document.
	ReplaceAuthzSchema(id string, body AuthzSchemaDocument) ([]byte, error)
	// DeleteAuthzSchema is DELETE {AUTHZ}/schemas/{id}.
	DeleteAuthzSchema(id string) error
	// AuthzSchemaImpact is POST {AUTHZ}/schemas/impact (persists nothing).
	AuthzSchemaImpact(body AuthzSchemaDocument) ([]byte, error)
	// AuthzSchemaDeleteImpact is GET {AUTHZ}/schemas/{id}/delete-impact.
	AuthzSchemaDeleteImpact(id string) ([]byte, error)
}

// AuthzSchemaDocument is the create, update and impact body.
type AuthzSchemaDocument struct {
	Name    string   `json:"name"`
	Schema  string   `json:"schema"`
	Targets []string `json:"targets"`
}

// AuthzSchemaPatch changes a stored schema document; a nil field keeps it.
type AuthzSchemaPatch struct {
	Name    *string
	Schema  *string
	Targets *[]string
}

// GetAuthzBaseSchema implements AuthzSchemaService.
func (s *service) GetAuthzBaseSchema() ([]byte, error) {
	return s.get(s.authz().Lit("schema").Build())
}

// GetAuthzBaseSchemaParsed implements AuthzSchemaService.
func (s *service) GetAuthzBaseSchemaParsed() ([]byte, error) {
	return s.get(s.authz().Lit("schema", "parsed").Build())
}

// SetAuthzBaseSchema implements AuthzSchemaService.
func (s *service) SetAuthzBaseSchema(schema string) ([]byte, error) {
	path, err := s.authz().Lit("schema").Build()

	return s.authzPut(path, err, map[string]string{"schema": schema})
}

// DeleteAuthzBaseSchema implements AuthzSchemaService.
func (s *service) DeleteAuthzBaseSchema() error {
	return s.authzDelete(s.authz().Lit("schema").Build())
}

// ValidateAuthzSchema implements AuthzSchemaService.
func (s *service) ValidateAuthzSchema(schema string) ([]byte, error) {
	path, err := s.authz().Lit("schema", "validate").Build()

	return s.authzPost(path, err, map[string]string{"schema": schema})
}

// ListAuthzSchemas implements AuthzSchemaService.
func (s *service) ListAuthzSchemas() (Page, error) {
	return s.list(s.authz().Lit("schemas"), BareArray{}, ListOpts{}, nil)
}

// AuthzSchemaParsed implements AuthzSchemaService.
func (s *service) AuthzSchemaParsed(id string) ([]byte, error) {
	return s.get(s.authz().Lit("schemas").UUID(id).Lit("parsed").Build())
}

// CreateAuthzSchema implements AuthzSchemaService.
func (s *service) CreateAuthzSchema(body AuthzSchemaDocument) ([]byte, error) {
	path, err := s.authz().Lit("schemas").Build()

	return s.authzPost(path, err, body)
}

// UpdateAuthzSchema implements AuthzSchemaService.
func (s *service) UpdateAuthzSchema(id string, patch AuthzSchemaPatch) ([]byte, error) {
	if _, err := s.authz().Lit("schemas").UUID(id).Build(); err != nil {
		return nil, err
	}

	raw, err := s.mergeBaseUnredacted(s.authz().Lit("schemas").Build())
	if err != nil {
		return nil, err
	}

	var docs []struct {
		AuthzSchemaDocument
		ID string `json:"id"`
	}

	if err := decode(raw, &docs); err != nil {
		return nil, err
	}

	for _, d := range docs {
		if d.ID != id {
			continue
		}

		body := d.AuthzSchemaDocument
		if patch.Name != nil {
			body.Name = *patch.Name
		}

		if patch.Schema != nil {
			body.Schema = *patch.Schema
		}

		if patch.Targets != nil {
			body.Targets = *patch.Targets
		}

		return s.ReplaceAuthzSchema(id, body)
	}

	return nil, client.MapHTTPError(http.StatusNotFound, nil)
}

// ReplaceAuthzSchema implements AuthzSchemaService.
func (s *service) ReplaceAuthzSchema(id string, body AuthzSchemaDocument) ([]byte, error) {
	if body.Targets == nil {
		body.Targets = []string{}
	}

	path, err := s.authz().Lit("schemas").UUID(id).Build()

	return s.authzPut(path, err, body)
}

// DeleteAuthzSchema implements AuthzSchemaService.
func (s *service) DeleteAuthzSchema(id string) error {
	return s.authzDelete(s.authz().Lit("schemas").UUID(id).Build())
}

// AuthzSchemaImpact implements AuthzSchemaService.
func (s *service) AuthzSchemaImpact(body AuthzSchemaDocument) ([]byte, error) {
	path, err := s.authz().Lit("schemas", "impact").Build()

	return s.authzPost(path, err, body)
}

// AuthzSchemaDeleteImpact implements AuthzSchemaService.
func (s *service) AuthzSchemaDeleteImpact(id string) ([]byte, error) {
	return s.get(s.authz().Lit("schemas").UUID(id).Lit("delete-impact").Build())
}
