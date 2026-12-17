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

// MockMCP is the test double for MCPService. An unset func field makes the
// method fail with errNotMocked.
type MockMCP struct {
	ListMCPProxiesFunc               func(opts ListOpts) (Page, error)
	GetMCPProxyFunc                  func(id string) ([]byte, error)
	DeleteMCPProxyFunc               func(id string) error
	VerifyMCPPathFunc                func(path string) (bool, error)
	CreateMCPProxyFunc               func(body any) ([]byte, error)
	PreviewMCPProxyImportFunc        func(definition json.RawMessage) ([]byte, error)
	ImportMCPProxyFunc               func(definition json.RawMessage) ([]byte, error)
	PreviewMCPProxyReimportFunc      func(id string, definition json.RawMessage) ([]byte, error)
	ReimportMCPProxyFunc             func(id string, definition json.RawMessage) ([]byte, error)
	ExportMCPProxyFunc               func(id string) ([]byte, error)
	DuplicateMCPProxyFunc            func(id string, body any) ([]byte, error)
	SetMCPProxySectionFunc           func(id string, section MCPProxySection, body any) ([]byte, error)
	GetMCPProxyHumanApprovalFunc     func(id string) ([]byte, error)
	SetMCPProxyHumanApprovalFunc     func(id string, enabled bool) ([]byte, error)
	ListMCPServersFunc               func(opts ListOpts) (Page, error)
	GetMCPServerFunc                 func(id string) ([]byte, error)
	CreateMCPServerFunc              func(body any) ([]byte, error)
	UpdateMCPServerFunc              func(id string, body any) ([]byte, error)
	DeleteMCPServerFunc              func(id string) error
	ExportMCPServerFunc              func(id string) ([]byte, error)
	ParseMCPServerEntryFunc          func(body any) ([]byte, error)
	ImportMCPServerEntryFunc         func(entry json.RawMessage) ([]byte, error)
	ListMCPServerChildrenFunc        func(id string, kind MCPChildKind, opts ListOpts) (Page, error)
	GetMCPServerChildFunc            func(id string, kind MCPChildKind, childID string) ([]byte, error)
	AddMCPServerChildFunc            func(id string, kind MCPChildKind, body any) ([]byte, error)
	UpdateMCPServerChildFunc         func(id string, kind MCPChildKind, childID string, body any) ([]byte, error)
	DeleteMCPServerChildFunc         func(id string, kind MCPChildKind, childID string) error
	ImportMCPServerToolsFromAPIsFunc func(id string, body any) ([]byte, error)
	DiscoverMCPServerFunc            func(body any) ([]byte, error)
	CreateMCPServerSourceFunc        func(body any) ([]byte, error)
	DeleteMCPServerSourceFunc        func(id string) error
	ImportMCPServerIntoSourceFunc    func(sourceID string, body any) ([]byte, error)
	ResyncMCPServerSourceFunc        func(sourceID string) ([]byte, error)
	TestMCPServerConnectionFunc      func(sourceID string, body any) ([]byte, error)
}

// ListMCPProxies implements MCPService.
func (m *MockMCP) ListMCPProxies(opts ListOpts) (Page, error) {
	if m.ListMCPProxiesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListMCPProxiesFunc(opts)
}

// GetMCPProxy implements MCPService.
func (m *MockMCP) GetMCPProxy(id string) ([]byte, error) {
	if m.GetMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.GetMCPProxyFunc(id)
}

// DeleteMCPProxy implements MCPService.
func (m *MockMCP) DeleteMCPProxy(id string) error {
	if m.DeleteMCPProxyFunc == nil {
		return errNotMocked
	}

	return m.DeleteMCPProxyFunc(id)
}

// VerifyMCPPath implements MCPService.
func (m *MockMCP) VerifyMCPPath(path string) (bool, error) {
	if m.VerifyMCPPathFunc == nil {
		return false, errNotMocked
	}

	return m.VerifyMCPPathFunc(path)
}

// CreateMCPProxy implements MCPService.
func (m *MockMCP) CreateMCPProxy(body any) ([]byte, error) {
	if m.CreateMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateMCPProxyFunc(body)
}

// PreviewMCPProxyImport implements MCPService.
func (m *MockMCP) PreviewMCPProxyImport(definition json.RawMessage) ([]byte, error) {
	if m.PreviewMCPProxyImportFunc == nil {
		return nil, errNotMocked
	}

	return m.PreviewMCPProxyImportFunc(definition)
}

// ImportMCPProxy implements MCPService.
func (m *MockMCP) ImportMCPProxy(definition json.RawMessage) ([]byte, error) {
	if m.ImportMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportMCPProxyFunc(definition)
}

// PreviewMCPProxyReimport implements MCPService.
func (m *MockMCP) PreviewMCPProxyReimport(id string, definition json.RawMessage) ([]byte, error) {
	if m.PreviewMCPProxyReimportFunc == nil {
		return nil, errNotMocked
	}

	return m.PreviewMCPProxyReimportFunc(id, definition)
}

// ReimportMCPProxy implements MCPService.
func (m *MockMCP) ReimportMCPProxy(id string, definition json.RawMessage) ([]byte, error) {
	if m.ReimportMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ReimportMCPProxyFunc(id, definition)
}

// ExportMCPProxy implements MCPService.
func (m *MockMCP) ExportMCPProxy(id string) ([]byte, error) {
	if m.ExportMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ExportMCPProxyFunc(id)
}

// DuplicateMCPProxy implements MCPService.
func (m *MockMCP) DuplicateMCPProxy(id string, body any) ([]byte, error) {
	if m.DuplicateMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.DuplicateMCPProxyFunc(id, body)
}

// SetMCPProxySection implements MCPService.
func (m *MockMCP) SetMCPProxySection(id string, section MCPProxySection, body any) ([]byte, error) {
	if m.SetMCPProxySectionFunc == nil {
		return nil, errNotMocked
	}

	return m.SetMCPProxySectionFunc(id, section, body)
}

// GetMCPProxyHumanApproval implements MCPService.
func (m *MockMCP) GetMCPProxyHumanApproval(id string) ([]byte, error) {
	if m.GetMCPProxyHumanApprovalFunc == nil {
		return nil, errNotMocked
	}

	return m.GetMCPProxyHumanApprovalFunc(id)
}

// SetMCPProxyHumanApproval implements MCPService.
func (m *MockMCP) SetMCPProxyHumanApproval(id string, enabled bool) ([]byte, error) {
	if m.SetMCPProxyHumanApprovalFunc == nil {
		return nil, errNotMocked
	}

	return m.SetMCPProxyHumanApprovalFunc(id, enabled)
}

// ListMCPServers implements MCPService.
func (m *MockMCP) ListMCPServers(opts ListOpts) (Page, error) {
	if m.ListMCPServersFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListMCPServersFunc(opts)
}

// GetMCPServer implements MCPService.
func (m *MockMCP) GetMCPServer(id string) ([]byte, error) {
	if m.GetMCPServerFunc == nil {
		return nil, errNotMocked
	}

	return m.GetMCPServerFunc(id)
}

// CreateMCPServer implements MCPService.
func (m *MockMCP) CreateMCPServer(body any) ([]byte, error) {
	if m.CreateMCPServerFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateMCPServerFunc(body)
}

// UpdateMCPServer implements MCPService.
func (m *MockMCP) UpdateMCPServer(id string, body any) ([]byte, error) {
	if m.UpdateMCPServerFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateMCPServerFunc(id, body)
}

// DeleteMCPServer implements MCPService.
func (m *MockMCP) DeleteMCPServer(id string) error {
	if m.DeleteMCPServerFunc == nil {
		return errNotMocked
	}

	return m.DeleteMCPServerFunc(id)
}

// ExportMCPServer implements MCPService.
func (m *MockMCP) ExportMCPServer(id string) ([]byte, error) {
	if m.ExportMCPServerFunc == nil {
		return nil, errNotMocked
	}

	return m.ExportMCPServerFunc(id)
}

// ParseMCPServerEntry implements MCPService.
func (m *MockMCP) ParseMCPServerEntry(body any) ([]byte, error) {
	if m.ParseMCPServerEntryFunc == nil {
		return nil, errNotMocked
	}

	return m.ParseMCPServerEntryFunc(body)
}

// ImportMCPServerEntry implements MCPService.
func (m *MockMCP) ImportMCPServerEntry(entry json.RawMessage) ([]byte, error) {
	if m.ImportMCPServerEntryFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportMCPServerEntryFunc(entry)
}

// ListMCPServerChildren implements MCPService.
func (m *MockMCP) ListMCPServerChildren(id string, kind MCPChildKind, opts ListOpts) (Page, error) {
	if m.ListMCPServerChildrenFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListMCPServerChildrenFunc(id, kind, opts)
}

// GetMCPServerChild implements MCPService.
func (m *MockMCP) GetMCPServerChild(id string, kind MCPChildKind, childID string) ([]byte, error) {
	if m.GetMCPServerChildFunc == nil {
		return nil, errNotMocked
	}

	return m.GetMCPServerChildFunc(id, kind, childID)
}

// AddMCPServerChild implements MCPService.
func (m *MockMCP) AddMCPServerChild(id string, kind MCPChildKind, body any) ([]byte, error) {
	if m.AddMCPServerChildFunc == nil {
		return nil, errNotMocked
	}

	return m.AddMCPServerChildFunc(id, kind, body)
}

// UpdateMCPServerChild implements MCPService.
func (m *MockMCP) UpdateMCPServerChild(id string, kind MCPChildKind, childID string, body any) ([]byte, error) {
	if m.UpdateMCPServerChildFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateMCPServerChildFunc(id, kind, childID, body)
}

// DeleteMCPServerChild implements MCPService.
func (m *MockMCP) DeleteMCPServerChild(id string, kind MCPChildKind, childID string) error {
	if m.DeleteMCPServerChildFunc == nil {
		return errNotMocked
	}

	return m.DeleteMCPServerChildFunc(id, kind, childID)
}

// ImportMCPServerToolsFromAPIs implements MCPService.
func (m *MockMCP) ImportMCPServerToolsFromAPIs(id string, body any) ([]byte, error) {
	if m.ImportMCPServerToolsFromAPIsFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportMCPServerToolsFromAPIsFunc(id, body)
}

// DiscoverMCPServer implements MCPService.
func (m *MockMCP) DiscoverMCPServer(body any) ([]byte, error) {
	if m.DiscoverMCPServerFunc == nil {
		return nil, errNotMocked
	}

	return m.DiscoverMCPServerFunc(body)
}

// CreateMCPServerSource implements MCPService.
func (m *MockMCP) CreateMCPServerSource(body any) ([]byte, error) {
	if m.CreateMCPServerSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateMCPServerSourceFunc(body)
}

// DeleteMCPServerSource implements MCPService.
func (m *MockMCP) DeleteMCPServerSource(id string) error {
	if m.DeleteMCPServerSourceFunc == nil {
		return errNotMocked
	}

	return m.DeleteMCPServerSourceFunc(id)
}

// ImportMCPServerIntoSource implements MCPService.
func (m *MockMCP) ImportMCPServerIntoSource(sourceID string, body any) ([]byte, error) {
	if m.ImportMCPServerIntoSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportMCPServerIntoSourceFunc(sourceID, body)
}

// ResyncMCPServerSource implements MCPService.
func (m *MockMCP) ResyncMCPServerSource(sourceID string) ([]byte, error) {
	if m.ResyncMCPServerSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.ResyncMCPServerSourceFunc(sourceID)
}

// TestMCPServerConnection implements MCPService.
func (m *MockMCP) TestMCPServerConnection(sourceID string, body any) ([]byte, error) {
	if m.TestMCPServerConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.TestMCPServerConnectionFunc(sourceID, body)
}
