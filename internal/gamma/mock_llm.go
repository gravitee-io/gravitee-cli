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

// MockLLM is the test double for LLMService and ProviderService. Owned by wp4-llm: one <Method>Func field and one method per
// interface method; an unset field fails with errNotMocked.
type MockLLM struct {
	ListLLMProxiesFunc        func(opts ListOpts) (Page, error)
	GetLLMProxyFunc           func(id string) ([]byte, error)
	LLMProxySectionFunc       func(id, section string) ([]byte, error)
	LLMProxySchemaFunc        func(sourceID string) ([]byte, error)
	VerifyLLMProxyFunc        func(check string, body any) ([]byte, error)
	CreateLLMProxyFunc        func(body any) ([]byte, error)
	ImportLLMProxyFunc        func(id string, body any) ([]byte, error)
	ExportLLMProxyFunc        func(id string) ([]byte, error)
	DuplicateLLMProxyFunc     func(id string, body any) ([]byte, error)
	UpdateLLMProxySectionFunc func(id, section, group string, body any) ([]byte, error)
	StopLLMProxyFunc          func(id string) ([]byte, error)
	DeleteLLMProxyFunc        func(id string) error
	EnvironmentSettingsFunc   func() ([]byte, error)
	ListProvidersFunc         func(opts ListOpts) (Page, error)
	GetProviderFunc           func(id string) ([]byte, error)
	ProviderServicesFunc      func() ([]byte, error)
	VerifyProviderSlugFunc    func(body any) ([]byte, error)
	CreateProviderFunc        func(body any) ([]byte, error)
	UpdateProviderFunc        func(id string, body any) ([]byte, error)
	DeleteProviderFunc        func(id string) error
	TestProviderFunc          func(body any) ([]byte, error)
	ListModelsFunc            func(opts ListOpts) (Page, error)
	GetModelFunc              func(providerID, modelID string) ([]byte, error)
	UpdateModelFunc           func(providerID, modelID string, body any) ([]byte, error)
}

// ListLLMProxies implements the area interface.
func (m *MockLLM) ListLLMProxies(opts ListOpts) (Page, error) {
	if m.ListLLMProxiesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListLLMProxiesFunc(opts)
}

// GetLLMProxy implements the area interface.
func (m *MockLLM) GetLLMProxy(id string) ([]byte, error) {
	if m.GetLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.GetLLMProxyFunc(id)
}

// LLMProxySection implements the area interface.
func (m *MockLLM) LLMProxySection(id, section string) ([]byte, error) {
	if m.LLMProxySectionFunc == nil {
		return nil, errNotMocked
	}

	return m.LLMProxySectionFunc(id, section)
}

// LLMProxySchema implements the area interface.
func (m *MockLLM) LLMProxySchema(sourceID string) ([]byte, error) {
	if m.LLMProxySchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.LLMProxySchemaFunc(sourceID)
}

// VerifyLLMProxy implements the area interface.
func (m *MockLLM) VerifyLLMProxy(check string, body any) ([]byte, error) {
	if m.VerifyLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.VerifyLLMProxyFunc(check, body)
}

// CreateLLMProxy implements the area interface.
func (m *MockLLM) CreateLLMProxy(body any) ([]byte, error) {
	if m.CreateLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateLLMProxyFunc(body)
}

// ImportLLMProxy implements the area interface.
func (m *MockLLM) ImportLLMProxy(id string, body any) ([]byte, error) {
	if m.ImportLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportLLMProxyFunc(id, body)
}

// ExportLLMProxy implements the area interface.
func (m *MockLLM) ExportLLMProxy(id string) ([]byte, error) {
	if m.ExportLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.ExportLLMProxyFunc(id)
}

// DuplicateLLMProxy implements the area interface.
func (m *MockLLM) DuplicateLLMProxy(id string, body any) ([]byte, error) {
	if m.DuplicateLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.DuplicateLLMProxyFunc(id, body)
}

// UpdateLLMProxySection implements the area interface.
func (m *MockLLM) UpdateLLMProxySection(id, section, group string, body any) ([]byte, error) {
	if m.UpdateLLMProxySectionFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateLLMProxySectionFunc(id, section, group, body)
}

// StopLLMProxy implements the area interface.
func (m *MockLLM) StopLLMProxy(id string) ([]byte, error) {
	if m.StopLLMProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.StopLLMProxyFunc(id)
}

// DeleteLLMProxy implements the area interface.
func (m *MockLLM) DeleteLLMProxy(id string) error {
	if m.DeleteLLMProxyFunc == nil {
		return errNotMocked
	}

	return m.DeleteLLMProxyFunc(id)
}

// EnvironmentSettings implements the area interface.
func (m *MockLLM) EnvironmentSettings() ([]byte, error) {
	if m.EnvironmentSettingsFunc == nil {
		return nil, errNotMocked
	}

	return m.EnvironmentSettingsFunc()
}

// ListProviders implements the area interface.
func (m *MockLLM) ListProviders(opts ListOpts) (Page, error) {
	if m.ListProvidersFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListProvidersFunc(opts)
}

// GetProvider implements the area interface.
func (m *MockLLM) GetProvider(id string) ([]byte, error) {
	if m.GetProviderFunc == nil {
		return nil, errNotMocked
	}

	return m.GetProviderFunc(id)
}

// ProviderServices implements the area interface.
func (m *MockLLM) ProviderServices() ([]byte, error) {
	if m.ProviderServicesFunc == nil {
		return nil, errNotMocked
	}

	return m.ProviderServicesFunc()
}

// VerifyProviderSlug implements the area interface.
func (m *MockLLM) VerifyProviderSlug(body any) ([]byte, error) {
	if m.VerifyProviderSlugFunc == nil {
		return nil, errNotMocked
	}

	return m.VerifyProviderSlugFunc(body)
}

// CreateProvider implements the area interface.
func (m *MockLLM) CreateProvider(body any) ([]byte, error) {
	if m.CreateProviderFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateProviderFunc(body)
}

// UpdateProvider implements the area interface.
func (m *MockLLM) UpdateProvider(id string, body any) ([]byte, error) {
	if m.UpdateProviderFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateProviderFunc(id, body)
}

// DeleteProvider implements the area interface.
func (m *MockLLM) DeleteProvider(id string) error {
	if m.DeleteProviderFunc == nil {
		return errNotMocked
	}

	return m.DeleteProviderFunc(id)
}

// TestProvider implements the area interface.
func (m *MockLLM) TestProvider(body any) ([]byte, error) {
	if m.TestProviderFunc == nil {
		return nil, errNotMocked
	}

	return m.TestProviderFunc(body)
}

// ListModels implements the area interface.
func (m *MockLLM) ListModels(opts ListOpts) (Page, error) {
	if m.ListModelsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListModelsFunc(opts)
}

// GetModel implements the area interface.
func (m *MockLLM) GetModel(providerID, modelID string) ([]byte, error) {
	if m.GetModelFunc == nil {
		return nil, errNotMocked
	}

	return m.GetModelFunc(providerID, modelID)
}

// UpdateModel implements the area interface.
func (m *MockLLM) UpdateModel(providerID, modelID string, body any) ([]byte, error) {
	if m.UpdateModelFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateModelFunc(providerID, modelID, body)
}
