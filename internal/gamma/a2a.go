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
	"fmt"
	"reflect"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// A2AService covers A2A proxies (owner: wp5-agent, moved from WP4, 07 §3.1).
// The AIM routes have no published spec: the request shapes come from spike
// SB-A2A-1 (design/spikes.md). Every method returns redacted JSON; a proxy
// and its export carry the upstream credentials in plaintext on the wire.
type A2AService interface {
	ListA2AProxies(opts ListOpts) (Page, error)
	GetA2AProxy(id string) ([]byte, error)
	A2AAgentOptions() (Page, error)
	VerifyA2APaths(paths []string) ([]byte, error)
	CreateA2AProxy(body any) ([]byte, error)
	PreviewA2AImport(body any) ([]byte, error)
	ImportA2AProxy(body any) ([]byte, error)
	PreviewA2AReimport(id string, body any) ([]byte, error)
	ReimportA2AProxy(id string, body any) ([]byte, error)
	ExportA2AProxy(id string) ([]byte, error)
	DuplicateA2AProxy(id string, body any) ([]byte, error)
	PrepareA2AConnection(id string, connection []byte) (*PreparedWrite, error)
	DeleteA2AProxy(id string) error
}

func (s *service) a2aProxies() *client.PathBuilder {
	return s.aim().Lit("a2a-proxies")
}

// ListA2AProxies implements A2AService (Spring page, 0-based).
func (s *service) ListA2AProxies(opts ListOpts) (Page, error) {
	return s.list(s.a2aProxies(), SpringPage{}, opts, nil)
}

// GetA2AProxy implements A2AService.
func (s *service) GetA2AProxy(id string) ([]byte, error) {
	return s.get(s.a2aProxies().ID(id).Build())
}

// A2AAgentOptions implements A2AService: the catalog agents an A2A proxy
// can front (a bare array).
func (s *service) A2AAgentOptions() (Page, error) {
	return s.list(s.a2aProxies().Lit("_agent-options"), BareArray{}, ListOpts{All: true}, nil)
}

// VerifyA2APaths implements A2AService: the pre-flight check of context
// paths ({paths:[{path}]} → {ok}); it stores nothing.
func (s *service) VerifyA2APaths(paths []string) ([]byte, error) {
	items := make([]map[string]string, 0, len(paths))
	for _, p := range paths {
		items = append(items, map[string]string{"path": p})
	}

	path, err := s.a2aProxies().Lit("_verify", "paths").Build()

	return s.post(path, err, map[string]any{"paths": items})
}

// CreateA2AProxy implements A2AService.
func (s *service) CreateA2AProxy(body any) ([]byte, error) {
	path, err := s.a2aProxies().Build()

	return s.post(path, err, body)
}

// PreviewA2AImport implements A2AService (stores nothing).
func (s *service) PreviewA2AImport(body any) ([]byte, error) {
	path, err := s.a2aProxies().Lit("_import", "preview").Build()

	return s.post(path, err, body)
}

// ImportA2AProxy implements A2AService: creates a proxy from an export.
func (s *service) ImportA2AProxy(body any) ([]byte, error) {
	path, err := s.a2aProxies().Lit("_import", "definition").Build()

	return s.post(path, err, body)
}

// PreviewA2AReimport implements A2AService (stores nothing).
func (s *service) PreviewA2AReimport(id string, body any) ([]byte, error) {
	path, err := s.a2aProxies().ID(id).Lit("_import", "preview").Build()

	return s.post(path, err, body)
}

// ReimportA2AProxy implements A2AService: replaces the whole definition.
func (s *service) ReimportA2AProxy(id string, body any) ([]byte, error) {
	return s.wp5Put(s.a2aProxies().ID(id).Lit("_import", "definition").Build())(body)
}

// ExportA2AProxy implements A2AService. The export carries the upstream
// credentials; the result is redacted like every other read.
func (s *service) ExportA2AProxy(id string) ([]byte, error) {
	return s.get(s.a2aProxies().ID(id).Lit("_export").Build())
}

// DuplicateA2AProxy implements A2AService.
func (s *service) DuplicateA2AProxy(id string, body any) ([]byte, error) {
	path, err := s.a2aProxies().ID(id).Lit("_duplicate").Build()

	return s.post(path, err, body)
}

// a2aConnectionFields are the keys PUT …/connection takes.
var a2aConnectionFields = []string{"targetUrl", "upstreamAuth"}

// PrepareA2AConnection implements A2AService. The connection document
// replaces the stored one. Changed compares it with the raw stored
// connection only when it sets no secret: a document that carries a secret
// is always sent, so "unchanged" never reveals that a guessed secret equals
// the stored one (SR-WP5-07). Only the boolean leaves the service.
func (s *service) PrepareA2AConnection(id string, connection []byte) (*PreparedWrite, error) {
	var conn map[string]any
	if err := decodeNumber(connection, &conn); err != nil || conn == nil {
		return nil, clierr.Usage("the connection document must be a JSON or YAML object")
	}

	for k := range conn {
		if k != "targetUrl" && k != "upstreamAuth" {
			return nil, clierr.Usage("the connection document sets %q; it takes targetUrl and upstreamAuth only", clierr.Sanitize(k))
		}
	}

	if u, _ := conn["targetUrl"].(string); u == "" {
		return nil, clierr.Usage("the connection document needs a targetUrl")
	}

	getPath, err := s.a2aProxies().ID(id).Build()
	if err != nil {
		return nil, err
	}

	raw, err := s.getUnredacted(getPath, nil)
	if err != nil {
		return nil, err
	}

	var current map[string]any
	if decodeNumber(raw, &current) != nil {
		return nil, fmt.Errorf("failed to parse the server response")
	}

	stored := map[string]any{}

	for _, f := range a2aConnectionFields {
		if v, ok := current[f]; ok && v != nil {
			stored[f] = v
		}
	}

	before, err := redact.JSON(raw)
	if err != nil {
		return nil, err
	}

	body, err := json.Marshal(conn)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the connection")
	}

	putPath, err := s.a2aProxies().ID(id).Lit("connection").Build()
	if err != nil {
		return nil, err
	}

	return &PreparedWrite{path: putPath, body: body, Before: before, Changed: setsSecret(conn) || !reflect.DeepEqual(stored, conn)}, nil
}

// DeleteA2AProxy implements A2AService.
func (s *service) DeleteA2AProxy(id string) error {
	return s.wp5Delete(s.a2aProxies().ID(id).Build())
}
