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

// MockA2A is the test double for A2AService (owner: wp5-agent). An unset func field
// makes the method fail with errNotMocked.
type MockA2A struct {
	ListA2AProxiesFunc       func(opts ListOpts) (Page, error)
	GetA2AProxyFunc          func(id string) ([]byte, error)
	A2AAgentOptionsFunc      func() (Page, error)
	VerifyA2APathsFunc       func(paths []string) ([]byte, error)
	CreateA2AProxyFunc       func(body any) ([]byte, error)
	PreviewA2AImportFunc     func(body any) ([]byte, error)
	ImportA2AProxyFunc       func(body any) ([]byte, error)
	PreviewA2AReimportFunc   func(id string, body any) ([]byte, error)
	ReimportA2AProxyFunc     func(id string, body any) ([]byte, error)
	ExportA2AProxyFunc       func(id string) ([]byte, error)
	DuplicateA2AProxyFunc    func(id string, body any) ([]byte, error)
	PrepareA2AConnectionFunc func(id string, connection []byte) (*PreparedWrite, error)
	DeleteA2AProxyFunc       func(id string) error
}

// ListA2AProxies implements A2AService.
func (m *MockA2A) ListA2AProxies(opts ListOpts) (Page, error) {
	if m.ListA2AProxiesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListA2AProxiesFunc(opts)
}

// GetA2AProxy implements A2AService.
func (m *MockA2A) GetA2AProxy(id string) ([]byte, error) {
	if m.GetA2AProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.GetA2AProxyFunc(id)
}

// A2AAgentOptions implements A2AService.
func (m *MockA2A) A2AAgentOptions() (Page, error) {
	if m.A2AAgentOptionsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.A2AAgentOptionsFunc()
}

// VerifyA2APaths implements A2AService.
func (m *MockA2A) VerifyA2APaths(paths []string) ([]byte, error) {
	if m.VerifyA2APathsFunc == nil {
		return nil, errNotMocked
	}

	return m.VerifyA2APathsFunc(paths)
}

// CreateA2AProxy implements A2AService.
func (m *MockA2A) CreateA2AProxy(body any) ([]byte, error) {
	if m.CreateA2AProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateA2AProxyFunc(body)
}

// PreviewA2AImport implements A2AService.
func (m *MockA2A) PreviewA2AImport(body any) ([]byte, error) {
	if m.PreviewA2AImportFunc == nil {
		return nil, errNotMocked
	}

	return m.PreviewA2AImportFunc(body)
}

// ImportA2AProxy implements A2AService.
func (m *MockA2A) ImportA2AProxy(body any) ([]byte, error) {
	if m.ImportA2AProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportA2AProxyFunc(body)
}

// PreviewA2AReimport implements A2AService.
func (m *MockA2A) PreviewA2AReimport(id string, body any) ([]byte, error) {
	if m.PreviewA2AReimportFunc == nil {
		return nil, errNotMocked
	}

	return m.PreviewA2AReimportFunc(id, body)
}

// ReimportA2AProxy implements A2AService.
func (m *MockA2A) ReimportA2AProxy(id string, body any) ([]byte, error) {
	if m.ReimportA2AProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ReimportA2AProxyFunc(id, body)
}

// ExportA2AProxy implements A2AService.
func (m *MockA2A) ExportA2AProxy(id string) ([]byte, error) {
	if m.ExportA2AProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ExportA2AProxyFunc(id)
}

// DuplicateA2AProxy implements A2AService.
func (m *MockA2A) DuplicateA2AProxy(id string, body any) ([]byte, error) {
	if m.DuplicateA2AProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.DuplicateA2AProxyFunc(id, body)
}

// PrepareA2AConnection implements A2AService.
func (m *MockA2A) PrepareA2AConnection(id string, connection []byte) (*PreparedWrite, error) {
	if m.PrepareA2AConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.PrepareA2AConnectionFunc(id, connection)
}

// DeleteA2AProxy implements A2AService.
func (m *MockA2A) DeleteA2AProxy(id string) error {
	if m.DeleteA2AProxyFunc == nil {
		return errNotMocked
	}

	return m.DeleteA2AProxyFunc(id)
}
