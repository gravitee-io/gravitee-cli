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

import "net/url"

// MockCatalog is the test double for CatalogService (owner: wp5-agent). An unset func field
// makes the method fail with errNotMocked.
type MockCatalog struct {
	ListCatalogItemsFunc           func(opts ListOpts, filter url.Values) (Page, error)
	GetCatalogItemFunc             func(id string) ([]byte, error)
	DeleteCatalogItemFunc          func(id string) error
	ListCatalogSourcesFunc         func(opts ListOpts, filter url.Values) (Page, error)
	GetCatalogSourceFunc           func(id string) ([]byte, error)
	CreateCatalogSourceFunc        func(body any) ([]byte, error)
	PrepareCatalogSourceUpdateFunc func(id string, patch []byte) (*PreparedWrite, error)
	DeleteCatalogSourceFunc        func(id string) error
	SyncCatalogSourceFunc          func(id string) ([]byte, error)
	TestCatalogSourceFunc          func(body any) ([]byte, error)
	DiscoverCatalogSourceFunc      func(body any) ([]byte, error)
	CatalogSourceTemplatesFunc     func() (Page, error)
	CatalogSourceSettingsFunc      func() ([]byte, error)
	DiscoverSourceAgentsFunc       func(id string) ([]byte, error)
	ListDiscoveredAgentsFunc       func(id string, opts ListOpts, filter url.Values) (Page, error)
	ImportSourceAgentsFunc         func(id string, body any) ([]byte, error)
	SourceImportCandidatesFunc     func(id string, body any) ([]byte, error)
	ImportSourceModelsFunc         func(id string, body any) ([]byte, error)
	AddSourceModelsFunc            func(id string, body any) ([]byte, error)
	ResyncCatalogModelsFunc        func() ([]byte, error)
	AzureDeploymentsFunc           func(body any) ([]byte, error)
	ListSyncRunsFunc               func(sourceID string, opts ListOpts, filter url.Values) (Page, error)
	GetSyncRunFunc                 func(sourceID, runID string, query url.Values) ([]byte, error)
	ListCatalogModelsFunc          func(variant ModelListVariant, opts ListOpts, filter url.Values) (Page, error)
	CatalogModelProvidersFunc      func() (Page, error)
	GetCatalogModelFunc            func(id string) ([]byte, error)
	CreateCatalogModelFunc         func(body any) ([]byte, error)
	PrepareCatalogModelUpdateFunc  func(id string, patch []byte) (*PreparedWrite, error)
	DeleteCatalogModelFunc         func(id string) error
	ListModelPriceListsFunc        func() (Page, error)
	ListSkillsFunc                 func(opts ListOpts, filter url.Values) (Page, error)
	GetSkillFunc                   func(id string) ([]byte, error)
	DeleteSkillFunc                func(id string) error
	ListKnowledgeFunc              func(opts ListOpts, filter url.Values) (Page, error)
	GetKnowledgeFunc               func(id string) ([]byte, error)
	CreateKnowledgeFunc            func(body any) ([]byte, error)
	PrepareKnowledgeUpdateFunc     func(id string, patch []byte) (*PreparedWrite, error)
	DeleteKnowledgeFunc            func(id string) error
	FetchRemoteKnowledgeFunc       func(body any) ([]byte, error)
}

// ListCatalogItems implements CatalogService.
func (m *MockCatalog) ListCatalogItems(opts ListOpts, filter url.Values) (Page, error) {
	if m.ListCatalogItemsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListCatalogItemsFunc(opts, filter)
}

// GetCatalogItem implements CatalogService.
func (m *MockCatalog) GetCatalogItem(id string) ([]byte, error) {
	if m.GetCatalogItemFunc == nil {
		return nil, errNotMocked
	}

	return m.GetCatalogItemFunc(id)
}

// DeleteCatalogItem implements CatalogService.
func (m *MockCatalog) DeleteCatalogItem(id string) error {
	if m.DeleteCatalogItemFunc == nil {
		return errNotMocked
	}

	return m.DeleteCatalogItemFunc(id)
}

// ListCatalogSources implements CatalogService.
func (m *MockCatalog) ListCatalogSources(opts ListOpts, filter url.Values) (Page, error) {
	if m.ListCatalogSourcesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListCatalogSourcesFunc(opts, filter)
}

// GetCatalogSource implements CatalogService.
func (m *MockCatalog) GetCatalogSource(id string) ([]byte, error) {
	if m.GetCatalogSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.GetCatalogSourceFunc(id)
}

// CreateCatalogSource implements CatalogService.
func (m *MockCatalog) CreateCatalogSource(body any) ([]byte, error) {
	if m.CreateCatalogSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateCatalogSourceFunc(body)
}

// PrepareCatalogSourceUpdate implements CatalogService.
func (m *MockCatalog) PrepareCatalogSourceUpdate(id string, patch []byte) (*PreparedWrite, error) {
	if m.PrepareCatalogSourceUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.PrepareCatalogSourceUpdateFunc(id, patch)
}

// DeleteCatalogSource implements CatalogService.
func (m *MockCatalog) DeleteCatalogSource(id string) error {
	if m.DeleteCatalogSourceFunc == nil {
		return errNotMocked
	}

	return m.DeleteCatalogSourceFunc(id)
}

// SyncCatalogSource implements CatalogService.
func (m *MockCatalog) SyncCatalogSource(id string) ([]byte, error) {
	if m.SyncCatalogSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.SyncCatalogSourceFunc(id)
}

// TestCatalogSource implements CatalogService.
func (m *MockCatalog) TestCatalogSource(body any) ([]byte, error) {
	if m.TestCatalogSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.TestCatalogSourceFunc(body)
}

// DiscoverCatalogSource implements CatalogService.
func (m *MockCatalog) DiscoverCatalogSource(body any) ([]byte, error) {
	if m.DiscoverCatalogSourceFunc == nil {
		return nil, errNotMocked
	}

	return m.DiscoverCatalogSourceFunc(body)
}

// CatalogSourceTemplates implements CatalogService.
func (m *MockCatalog) CatalogSourceTemplates() (Page, error) {
	if m.CatalogSourceTemplatesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.CatalogSourceTemplatesFunc()
}

// CatalogSourceSettings implements CatalogService.
func (m *MockCatalog) CatalogSourceSettings() ([]byte, error) {
	if m.CatalogSourceSettingsFunc == nil {
		return nil, errNotMocked
	}

	return m.CatalogSourceSettingsFunc()
}

// DiscoverSourceAgents implements CatalogService.
func (m *MockCatalog) DiscoverSourceAgents(id string) ([]byte, error) {
	if m.DiscoverSourceAgentsFunc == nil {
		return nil, errNotMocked
	}

	return m.DiscoverSourceAgentsFunc(id)
}

// ListDiscoveredAgents implements CatalogService.
func (m *MockCatalog) ListDiscoveredAgents(id string, opts ListOpts, filter url.Values) (Page, error) {
	if m.ListDiscoveredAgentsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListDiscoveredAgentsFunc(id, opts, filter)
}

// ImportSourceAgents implements CatalogService.
func (m *MockCatalog) ImportSourceAgents(id string, body any) ([]byte, error) {
	if m.ImportSourceAgentsFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportSourceAgentsFunc(id, body)
}

// SourceImportCandidates implements CatalogService.
func (m *MockCatalog) SourceImportCandidates(id string, body any) ([]byte, error) {
	if m.SourceImportCandidatesFunc == nil {
		return nil, errNotMocked
	}

	return m.SourceImportCandidatesFunc(id, body)
}

// ImportSourceModels implements CatalogService.
func (m *MockCatalog) ImportSourceModels(id string, body any) ([]byte, error) {
	if m.ImportSourceModelsFunc == nil {
		return nil, errNotMocked
	}

	return m.ImportSourceModelsFunc(id, body)
}

// AddSourceModels implements CatalogService.
func (m *MockCatalog) AddSourceModels(id string, body any) ([]byte, error) {
	if m.AddSourceModelsFunc == nil {
		return nil, errNotMocked
	}

	return m.AddSourceModelsFunc(id, body)
}

// ResyncCatalogModels implements CatalogService.
func (m *MockCatalog) ResyncCatalogModels() ([]byte, error) {
	if m.ResyncCatalogModelsFunc == nil {
		return nil, errNotMocked
	}

	return m.ResyncCatalogModelsFunc()
}

// AzureDeployments implements CatalogService.
func (m *MockCatalog) AzureDeployments(body any) ([]byte, error) {
	if m.AzureDeploymentsFunc == nil {
		return nil, errNotMocked
	}

	return m.AzureDeploymentsFunc(body)
}

// ListSyncRuns implements CatalogService.
func (m *MockCatalog) ListSyncRuns(sourceID string, opts ListOpts, filter url.Values) (Page, error) {
	if m.ListSyncRunsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListSyncRunsFunc(sourceID, opts, filter)
}

// GetSyncRun implements CatalogService.
func (m *MockCatalog) GetSyncRun(sourceID, runID string, query url.Values) ([]byte, error) {
	if m.GetSyncRunFunc == nil {
		return nil, errNotMocked
	}

	return m.GetSyncRunFunc(sourceID, runID, query)
}

// ListCatalogModels implements CatalogService.
func (m *MockCatalog) ListCatalogModels(variant ModelListVariant, opts ListOpts, filter url.Values) (Page, error) {
	if m.ListCatalogModelsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListCatalogModelsFunc(variant, opts, filter)
}

// CatalogModelProviders implements CatalogService.
func (m *MockCatalog) CatalogModelProviders() (Page, error) {
	if m.CatalogModelProvidersFunc == nil {
		return Page{}, errNotMocked
	}

	return m.CatalogModelProvidersFunc()
}

// GetCatalogModel implements CatalogService.
func (m *MockCatalog) GetCatalogModel(id string) ([]byte, error) {
	if m.GetCatalogModelFunc == nil {
		return nil, errNotMocked
	}

	return m.GetCatalogModelFunc(id)
}

// CreateCatalogModel implements CatalogService.
func (m *MockCatalog) CreateCatalogModel(body any) ([]byte, error) {
	if m.CreateCatalogModelFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateCatalogModelFunc(body)
}

// PrepareCatalogModelUpdate implements CatalogService.
func (m *MockCatalog) PrepareCatalogModelUpdate(id string, patch []byte) (*PreparedWrite, error) {
	if m.PrepareCatalogModelUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.PrepareCatalogModelUpdateFunc(id, patch)
}

// DeleteCatalogModel implements CatalogService.
func (m *MockCatalog) DeleteCatalogModel(id string) error {
	if m.DeleteCatalogModelFunc == nil {
		return errNotMocked
	}

	return m.DeleteCatalogModelFunc(id)
}

// ListModelPriceLists implements CatalogService.
func (m *MockCatalog) ListModelPriceLists() (Page, error) {
	if m.ListModelPriceListsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListModelPriceListsFunc()
}

// ListSkills implements CatalogService.
func (m *MockCatalog) ListSkills(opts ListOpts, filter url.Values) (Page, error) {
	if m.ListSkillsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListSkillsFunc(opts, filter)
}

// GetSkill implements CatalogService.
func (m *MockCatalog) GetSkill(id string) ([]byte, error) {
	if m.GetSkillFunc == nil {
		return nil, errNotMocked
	}

	return m.GetSkillFunc(id)
}

// DeleteSkill implements CatalogService.
func (m *MockCatalog) DeleteSkill(id string) error {
	if m.DeleteSkillFunc == nil {
		return errNotMocked
	}

	return m.DeleteSkillFunc(id)
}

// ListKnowledge implements CatalogService.
func (m *MockCatalog) ListKnowledge(opts ListOpts, filter url.Values) (Page, error) {
	if m.ListKnowledgeFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListKnowledgeFunc(opts, filter)
}

// GetKnowledge implements CatalogService.
func (m *MockCatalog) GetKnowledge(id string) ([]byte, error) {
	if m.GetKnowledgeFunc == nil {
		return nil, errNotMocked
	}

	return m.GetKnowledgeFunc(id)
}

// CreateKnowledge implements CatalogService.
func (m *MockCatalog) CreateKnowledge(body any) ([]byte, error) {
	if m.CreateKnowledgeFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateKnowledgeFunc(body)
}

// PrepareKnowledgeUpdate implements CatalogService.
func (m *MockCatalog) PrepareKnowledgeUpdate(id string, patch []byte) (*PreparedWrite, error) {
	if m.PrepareKnowledgeUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.PrepareKnowledgeUpdateFunc(id, patch)
}

// DeleteKnowledge implements CatalogService.
func (m *MockCatalog) DeleteKnowledge(id string) error {
	if m.DeleteKnowledgeFunc == nil {
		return errNotMocked
	}

	return m.DeleteKnowledgeFunc(id)
}

// FetchRemoteKnowledge implements CatalogService.
func (m *MockCatalog) FetchRemoteKnowledge(body any) ([]byte, error) {
	if m.FetchRemoteKnowledgeFunc == nil {
		return nil, errNotMocked
	}

	return m.FetchRemoteKnowledgeFunc(body)
}
