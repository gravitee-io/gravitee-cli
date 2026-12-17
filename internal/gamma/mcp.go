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
	"net/url"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// MCPService covers MCP proxies (PROXY and STUDIO mode share the
// mcp-proxies routes) and catalog MCP servers with their tools, prompts and
// resources. Owned by WP3. Studio-only routes live in studio.go, workflow
// tools and API tools in workflow.go.
//
// Request bodies are passed through as given; every response is redacted
// (SEC-01) because GET, PUT and _export answers carry upstream credentials
// in clear (spikes WP3 SB-MCP set-connection).
type MCPService interface {
	// ListMCPProxies is GET {AIM}/mcp-proxies (0-based Spring page).
	ListMCPProxies(opts ListOpts) (Page, error)
	// GetMCPProxy is GET {AIM}/mcp-proxies/{id}.
	GetMCPProxy(id string) ([]byte, error)
	// DeleteMCPProxy is DELETE {AIM}/mcp-proxies/{id} (deletes the API).
	DeleteMCPProxy(id string) error
	// VerifyMCPPath is POST {AIM}/mcp-proxies/_verify/paths for one path;
	// it reports whether the path is free.
	VerifyMCPPath(path string) (bool, error)
	// CreateMCPProxy is POST {AIM}/mcp-proxies (PROXY mode).
	CreateMCPProxy(body any) ([]byte, error)
	// PreviewMCPProxyImport is POST {AIM}/mcp-proxies/_import/preview
	// (persists nothing, spike SB-MCP-7).
	PreviewMCPProxyImport(definition json.RawMessage) ([]byte, error)
	// ImportMCPProxy is POST {AIM}/mcp-proxies/_import/definition.
	ImportMCPProxy(definition json.RawMessage) ([]byte, error)
	// PreviewMCPProxyReimport is POST {AIM}/mcp-proxies/{id}/_import/preview.
	PreviewMCPProxyReimport(id string, definition json.RawMessage) ([]byte, error)
	// ReimportMCPProxy is PUT {AIM}/mcp-proxies/{id}/_import/definition.
	ReimportMCPProxy(id string, definition json.RawMessage) ([]byte, error)
	// ExportMCPProxy is GET {AIM}/mcp-proxies/{id}/_export, redacted.
	ExportMCPProxy(id string) ([]byte, error)
	// DuplicateMCPProxy is POST {AIM}/mcp-proxies/{id}/_duplicate.
	DuplicateMCPProxy(id string, body any) ([]byte, error)
	// SetMCPProxySection is PUT {AIM}/mcp-proxies/{id}/<section> for the
	// connection, entrypoints and protocol-versions sections.
	SetMCPProxySection(id string, section MCPProxySection, body any) ([]byte, error)
	// GetMCPProxyHumanApproval is GET {AIM}/mcp-proxies/{id}/human-approval.
	GetMCPProxyHumanApproval(id string) ([]byte, error)
	// SetMCPProxyHumanApproval is PUT {AIM}/mcp-proxies/{id}/human-approval
	// {"enabled":…}; the server redeploys the API itself.
	SetMCPProxyHumanApproval(id string, enabled bool) ([]byte, error)

	// ListMCPServers is GET {AIM}/catalog/mcp-servers (1-based AIM page).
	ListMCPServers(opts ListOpts) (Page, error)
	// GetMCPServer is GET {AIM}/catalog/mcp-servers/{id}.
	GetMCPServer(id string) ([]byte, error)
	// CreateMCPServer is POST {AIM}/catalog/mcp-servers.
	CreateMCPServer(body any) ([]byte, error)
	// UpdateMCPServer is PUT {AIM}/catalog/mcp-servers/{id}.
	UpdateMCPServer(id string, body any) ([]byte, error)
	// DeleteMCPServer is DELETE {AIM}/catalog/mcp-servers/{id} (cascades).
	DeleteMCPServer(id string) error
	// ExportMCPServer is GET {AIM}/catalog/mcp-servers/{id}/_export, redacted.
	ExportMCPServer(id string) ([]byte, error)
	// ParseMCPServerEntry is POST {AIM}/catalog/mcp-servers/_parse (stores nothing).
	ParseMCPServerEntry(body any) ([]byte, error)
	// ImportMCPServerEntry is POST {AIM}/catalog/mcp-servers/_import.
	ImportMCPServerEntry(entry json.RawMessage) ([]byte, error)
	// ListMCPServerChildren is GET {AIM}/catalog/mcp-servers/{id}/<kind>.
	ListMCPServerChildren(id string, kind MCPChildKind, opts ListOpts) (Page, error)
	// GetMCPServerChild is GET {AIM}/catalog/mcp-servers/{id}/<kind>/{childId}.
	GetMCPServerChild(id string, kind MCPChildKind, childID string) ([]byte, error)
	// AddMCPServerChild is POST {AIM}/catalog/mcp-servers/{id}/<kind>.
	AddMCPServerChild(id string, kind MCPChildKind, body any) ([]byte, error)
	// UpdateMCPServerChild is PUT {AIM}/catalog/mcp-servers/{id}/<kind>/{childId}.
	UpdateMCPServerChild(id string, kind MCPChildKind, childID string, body any) ([]byte, error)
	// DeleteMCPServerChild is DELETE {AIM}/catalog/mcp-servers/{id}/<kind>/{childId}.
	DeleteMCPServerChild(id string, kind MCPChildKind, childID string) error
	// ImportMCPServerToolsFromAPIs is POST {AIM}/catalog/mcp-servers/{id}/tools/_importFromApis.
	ImportMCPServerToolsFromAPIs(id string, body any) ([]byte, error)

	// DiscoverMCPServer is POST {AIM}/catalog/sources/_discover: the
	// control plane contacts the server and stores nothing.
	DiscoverMCPServer(body any) ([]byte, error)
	// CreateMCPServerSource is POST {AIM}/catalog/sources.
	CreateMCPServerSource(body any) ([]byte, error)
	// DeleteMCPServerSource is DELETE {AIM}/catalog/sources/{id}.
	DeleteMCPServerSource(id string) error
	// ImportMCPServerIntoSource is POST {AIM}/catalog/sources/{id}/imports/mcp-server.
	ImportMCPServerIntoSource(sourceID string, body any) ([]byte, error)
	// ResyncMCPServerSource is POST {AIM}/catalog/sources/{id}/imports/mcp-server/resync.
	ResyncMCPServerSource(sourceID string) ([]byte, error)
	// TestMCPServerConnection is POST {AIM}/catalog/sources/{id}/imports/mcp-server/_test-connection.
	TestMCPServerConnection(sourceID string, body any) ([]byte, error)
}

// MCPProxySection is a PUT-able section of an MCP proxy.
type MCPProxySection string

// The PUT-able sections (route words, never user input).
const (
	MCPSectionConnection       MCPProxySection = "connection"
	MCPSectionEntrypoints      MCPProxySection = "entrypoints"
	MCPSectionProtocolVersions MCPProxySection = "protocol-versions"
)

func (s MCPProxySection) valid() bool {
	return s == MCPSectionConnection || s == MCPSectionEntrypoints || s == MCPSectionProtocolVersions
}

// MCPChildKind is a child collection of a catalog MCP server.
type MCPChildKind string

// The child collections (route words, never user input).
const (
	MCPTools     MCPChildKind = "tools"
	MCPPrompts   MCPChildKind = "prompts"
	MCPResources MCPChildKind = "resources"
)

func (k MCPChildKind) valid() bool {
	return k == MCPTools || k == MCPPrompts || k == MCPResources
}

// errBadRouteWord guards the typed route words against a programming error.
func errBadRouteWord(kind, v string) error {
	return fmt.Errorf("gamma: unknown %s %q", kind, v)
}

// mcpPut performs a PUT and redacts the response (WP3 helper; named for the
// area so other area files never collide with it).
func (s *service) mcpPut(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	if len(resp) == 0 {
		return resp, nil
	}

	return redact.JSON(resp)
}

// mcpPost is post that tolerates an empty answer (202/204).
func (s *service) mcpPost(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Post(path, body)
	if err != nil {
		return nil, err
	}

	if len(resp) == 0 {
		return resp, nil
	}

	return redact.JSON(resp)
}

// mcpDelete performs a DELETE.
func (s *service) mcpDelete(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

func (s *service) mcpProxies() *client.PathBuilder {
	return s.aim().Lit("mcp-proxies")
}

func (s *service) mcpServers() *client.PathBuilder {
	return s.aim().Lit("catalog", "mcp-servers")
}

func (s *service) catalogSources() *client.PathBuilder {
	return s.aim().Lit("catalog", "sources")
}

// ListMCPProxies implements MCPService.
func (s *service) ListMCPProxies(opts ListOpts) (Page, error) {
	return s.list(s.mcpProxies(), SpringPage{}, opts, url.Values{})
}

// GetMCPProxy implements MCPService.
func (s *service) GetMCPProxy(id string) ([]byte, error) {
	return s.get(s.mcpProxies().ID(id).Build())
}

// DeleteMCPProxy implements MCPService.
func (s *service) DeleteMCPProxy(id string) error {
	return s.mcpDelete(s.mcpProxies().ID(id).Build())
}

// VerifyMCPPath implements MCPService.
func (s *service) VerifyMCPPath(path string) (bool, error) {
	p, err := s.mcpProxies().Lit("_verify", "paths").Build()

	data, err := s.post(p, err, map[string]any{"paths": []map[string]any{{"path": path}}})
	if err != nil {
		return false, err
	}

	var out struct {
		OK bool `json:"ok"`
	}

	if err := decode(data, &out); err != nil {
		return false, err
	}

	return out.OK, nil
}

// CreateMCPProxy implements MCPService.
func (s *service) CreateMCPProxy(body any) ([]byte, error) {
	p, err := s.mcpProxies().Build()

	return s.post(p, err, body)
}

// PreviewMCPProxyImport implements MCPService.
func (s *service) PreviewMCPProxyImport(definition json.RawMessage) ([]byte, error) {
	p, err := s.mcpProxies().Lit("_import", "preview").Build()

	return s.post(p, err, definition)
}

// ImportMCPProxy implements MCPService.
func (s *service) ImportMCPProxy(definition json.RawMessage) ([]byte, error) {
	p, err := s.mcpProxies().Lit("_import", "definition").Build()

	return s.post(p, err, definition)
}

// PreviewMCPProxyReimport implements MCPService.
func (s *service) PreviewMCPProxyReimport(id string, definition json.RawMessage) ([]byte, error) {
	p, err := s.mcpProxies().ID(id).Lit("_import", "preview").Build()

	return s.post(p, err, definition)
}

// ReimportMCPProxy implements MCPService.
func (s *service) ReimportMCPProxy(id string, definition json.RawMessage) ([]byte, error) {
	p, err := s.mcpProxies().ID(id).Lit("_import", "definition").Build()

	return s.mcpPut(p, err, definition)
}

// ExportMCPProxy implements MCPService.
func (s *service) ExportMCPProxy(id string) ([]byte, error) {
	return s.get(s.mcpProxies().ID(id).Lit("_export").Build())
}

// DuplicateMCPProxy implements MCPService.
func (s *service) DuplicateMCPProxy(id string, body any) ([]byte, error) {
	p, err := s.mcpProxies().ID(id).Lit("_duplicate").Build()

	return s.post(p, err, body)
}

// SetMCPProxySection implements MCPService.
func (s *service) SetMCPProxySection(id string, section MCPProxySection, body any) ([]byte, error) {
	if !section.valid() {
		return nil, errBadRouteWord("section", string(section))
	}

	p, err := s.mcpProxies().ID(id).Lit(string(section)).Build()

	return s.mcpPut(p, err, body)
}

// GetMCPProxyHumanApproval implements MCPService.
func (s *service) GetMCPProxyHumanApproval(id string) ([]byte, error) {
	return s.get(s.mcpProxies().ID(id).Lit("human-approval").Build())
}

// SetMCPProxyHumanApproval implements MCPService.
func (s *service) SetMCPProxyHumanApproval(id string, enabled bool) ([]byte, error) {
	p, err := s.mcpProxies().ID(id).Lit("human-approval").Build()

	return s.mcpPut(p, err, map[string]bool{"enabled": enabled})
}

// ListMCPServers implements MCPService.
func (s *service) ListMCPServers(opts ListOpts) (Page, error) {
	return s.list(s.mcpServers(), AIMPage{}, opts, url.Values{})
}

// GetMCPServer implements MCPService.
func (s *service) GetMCPServer(id string) ([]byte, error) {
	return s.get(s.mcpServers().ID(id).Build())
}

// CreateMCPServer implements MCPService.
func (s *service) CreateMCPServer(body any) ([]byte, error) {
	p, err := s.mcpServers().Build()

	return s.post(p, err, body)
}

// UpdateMCPServer implements MCPService.
func (s *service) UpdateMCPServer(id string, body any) ([]byte, error) {
	p, err := s.mcpServers().ID(id).Build()

	return s.mcpPut(p, err, body)
}

// DeleteMCPServer implements MCPService.
func (s *service) DeleteMCPServer(id string) error {
	return s.mcpDelete(s.mcpServers().ID(id).Build())
}

// ExportMCPServer implements MCPService.
func (s *service) ExportMCPServer(id string) ([]byte, error) {
	return s.get(s.mcpServers().ID(id).Lit("_export").Build())
}

// ParseMCPServerEntry implements MCPService.
func (s *service) ParseMCPServerEntry(body any) ([]byte, error) {
	p, err := s.mcpServers().Lit("_parse").Build()

	return s.post(p, err, body)
}

// ImportMCPServerEntry implements MCPService.
func (s *service) ImportMCPServerEntry(entry json.RawMessage) ([]byte, error) {
	p, err := s.mcpServers().Lit("_import").Build()

	return s.post(p, err, entry)
}

func (s *service) mcpChild(id string, kind MCPChildKind) (*client.PathBuilder, error) {
	if !kind.valid() {
		return nil, errBadRouteWord("child kind", string(kind))
	}

	return s.mcpServers().ID(id).Lit(string(kind)), nil
}

// ListMCPServerChildren implements MCPService.
func (s *service) ListMCPServerChildren(id string, kind MCPChildKind, opts ListOpts) (Page, error) {
	base, err := s.mcpChild(id, kind)
	if err != nil {
		return Page{}, err
	}

	return s.list(base, AIMPage{}, opts, url.Values{})
}

// GetMCPServerChild implements MCPService.
func (s *service) GetMCPServerChild(id string, kind MCPChildKind, childID string) ([]byte, error) {
	base, err := s.mcpChild(id, kind)
	if err != nil {
		return nil, err
	}

	return s.get(base.ID(childID).Build())
}

// AddMCPServerChild implements MCPService.
func (s *service) AddMCPServerChild(id string, kind MCPChildKind, body any) ([]byte, error) {
	base, err := s.mcpChild(id, kind)
	if err != nil {
		return nil, err
	}

	p, err := base.Build()

	return s.post(p, err, body)
}

// UpdateMCPServerChild implements MCPService.
func (s *service) UpdateMCPServerChild(id string, kind MCPChildKind, childID string, body any) ([]byte, error) {
	base, err := s.mcpChild(id, kind)
	if err != nil {
		return nil, err
	}

	p, err := base.ID(childID).Build()

	return s.mcpPut(p, err, body)
}

// DeleteMCPServerChild implements MCPService.
func (s *service) DeleteMCPServerChild(id string, kind MCPChildKind, childID string) error {
	base, err := s.mcpChild(id, kind)
	if err != nil {
		return err
	}

	return s.mcpDelete(base.ID(childID).Build())
}

// ImportMCPServerToolsFromAPIs implements MCPService.
func (s *service) ImportMCPServerToolsFromAPIs(id string, body any) ([]byte, error) {
	p, err := s.mcpServers().ID(id).Lit("tools", "_importFromApis").Build()

	return s.post(p, err, body)
}

// DiscoverMCPServer implements MCPService.
func (s *service) DiscoverMCPServer(body any) ([]byte, error) {
	p, err := s.catalogSources().Lit("_discover").Build()

	return s.post(p, err, body)
}

// CreateMCPServerSource implements MCPService.
func (s *service) CreateMCPServerSource(body any) ([]byte, error) {
	p, err := s.catalogSources().Build()

	return s.post(p, err, body)
}

// DeleteMCPServerSource implements MCPService.
func (s *service) DeleteMCPServerSource(id string) error {
	return s.mcpDelete(s.catalogSources().ID(id).Build())
}

// ImportMCPServerIntoSource implements MCPService.
func (s *service) ImportMCPServerIntoSource(sourceID string, body any) ([]byte, error) {
	p, err := s.catalogSources().ID(sourceID).Lit("imports", "mcp-server").Build()

	return s.post(p, err, body)
}

// ResyncMCPServerSource implements MCPService.
func (s *service) ResyncMCPServerSource(sourceID string) ([]byte, error) {
	p, err := s.catalogSources().ID(sourceID).Lit("imports", "mcp-server", "resync").Build()

	return s.mcpPost(p, err, nil)
}

// TestMCPServerConnection implements MCPService.
func (s *service) TestMCPServerConnection(sourceID string, body any) ([]byte, error) {
	p, err := s.catalogSources().ID(sourceID).Lit("imports", "mcp-server", "_test-connection").Build()

	return s.post(p, err, body)
}
