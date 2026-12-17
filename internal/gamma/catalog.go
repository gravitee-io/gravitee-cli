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
	"net/url"

	"gravitee.io/gctl/internal/client"
)

// CatalogKinds are the values {AIM}/catalog/items?kind= accepts (aim 6.0.0
// spec enum, every one recorded live). An unknown kind is not an error on the
// server: it answers 200 with no item (fixture
// aim.catalog.items.kind-invalid), so the client must validate.
var CatalogKinds = []string{"model", "mcp-server", "mcp-tool", "mcp-prompt", "mcp-resource", "skill", "knowledge", "agent"}

// ModelListVariant selects the catalog model listing.
type ModelListVariant int

// Model listings: the catalog models, every model of every provider
// (`_all`), or the provider names (`_providers`).
const (
	ModelsCatalog ModelListVariant = iota
	ModelsAll
)

// Request fields of the catalog writes (aim 6.0.0 spec): an update sends
// back these keys of the current object, merged with the patch.
var (
	SourceRequestFields    = []string{"sourceKind", "definition"}
	ModelRequestFields     = []string{"sourceId", "entityId", "definition", "metadata"}
	KnowledgeRequestFields = []string{"sourceId", "entityId", "definition", "metadata"}
)

// CatalogService covers the AIM catalog: items, sources and their sync runs,
// models, price lists, skills and knowledge (owner: wp5-agent). Every method
// returns redacted JSON.
type CatalogService interface {
	ListCatalogItems(opts ListOpts, filter url.Values) (Page, error)
	GetCatalogItem(id string) ([]byte, error)
	DeleteCatalogItem(id string) error

	ListCatalogSources(opts ListOpts, filter url.Values) (Page, error)
	GetCatalogSource(id string) ([]byte, error)
	CreateCatalogSource(body any) ([]byte, error)
	PrepareCatalogSourceUpdate(id string, patch []byte) (*PreparedWrite, error)
	DeleteCatalogSource(id string) error
	SyncCatalogSource(id string) ([]byte, error)
	TestCatalogSource(body any) ([]byte, error)
	DiscoverCatalogSource(body any) ([]byte, error)
	CatalogSourceTemplates() (Page, error)
	CatalogSourceSettings() ([]byte, error)
	DiscoverSourceAgents(id string) ([]byte, error)
	ListDiscoveredAgents(id string, opts ListOpts, filter url.Values) (Page, error)
	ImportSourceAgents(id string, body any) ([]byte, error)
	SourceImportCandidates(id string, body any) ([]byte, error)
	ImportSourceModels(id string, body any) ([]byte, error)
	AddSourceModels(id string, body any) ([]byte, error)
	ResyncCatalogModels() ([]byte, error)
	AzureDeployments(body any) ([]byte, error)

	ListSyncRuns(sourceID string, opts ListOpts, filter url.Values) (Page, error)
	GetSyncRun(sourceID, runID string, query url.Values) ([]byte, error)

	ListCatalogModels(variant ModelListVariant, opts ListOpts, filter url.Values) (Page, error)
	CatalogModelProviders() (Page, error)
	GetCatalogModel(id string) ([]byte, error)
	CreateCatalogModel(body any) ([]byte, error)
	PrepareCatalogModelUpdate(id string, patch []byte) (*PreparedWrite, error)
	DeleteCatalogModel(id string) error
	ListModelPriceLists() (Page, error)

	ListSkills(opts ListOpts, filter url.Values) (Page, error)
	GetSkill(id string) ([]byte, error)
	DeleteSkill(id string) error

	ListKnowledge(opts ListOpts, filter url.Values) (Page, error)
	GetKnowledge(id string) ([]byte, error)
	CreateKnowledge(body any) ([]byte, error)
	PrepareKnowledgeUpdate(id string, patch []byte) (*PreparedWrite, error)
	DeleteKnowledge(id string) error
	FetchRemoteKnowledge(body any) ([]byte, error)
}

func (s *service) catalog() *client.PathBuilder {
	return s.aim().Lit("catalog")
}

// --- items ---

// ListCatalogItems implements CatalogService.
func (s *service) ListCatalogItems(opts ListOpts, filter url.Values) (Page, error) {
	return s.list(s.catalog().Lit("items"), AIMPage{}, opts, filter)
}

// GetCatalogItem implements CatalogService.
func (s *service) GetCatalogItem(id string) ([]byte, error) {
	return s.get(s.catalog().Lit("items").ID(id).Build())
}

// DeleteCatalogItem implements CatalogService.
func (s *service) DeleteCatalogItem(id string) error {
	return s.wp5Delete(s.catalog().Lit("items").ID(id).Build())
}

// --- sources ---

func (s *service) sources() *client.PathBuilder {
	return s.catalog().Lit("sources")
}

// ListCatalogSources implements CatalogService.
func (s *service) ListCatalogSources(opts ListOpts, filter url.Values) (Page, error) {
	return s.list(s.sources(), AIMPage{}, opts, filter)
}

// GetCatalogSource implements CatalogService.
func (s *service) GetCatalogSource(id string) ([]byte, error) {
	return s.get(s.sources().ID(id).Build())
}

// CreateCatalogSource implements CatalogService.
func (s *service) CreateCatalogSource(body any) ([]byte, error) {
	path, err := s.sources().Build()

	return s.post(path, err, body)
}

// PrepareCatalogSourceUpdate implements CatalogService.
func (s *service) PrepareCatalogSourceUpdate(id string, patch []byte) (*PreparedWrite, error) {
	path, err := s.sources().ID(id).Build()
	if err != nil {
		return nil, err
	}

	return s.prepareMergeUpdate(path, patch, SourceRequestFields)
}

// DeleteCatalogSource implements CatalogService.
func (s *service) DeleteCatalogSource(id string) error {
	return s.wp5Delete(s.sources().ID(id).Build())
}

// SyncCatalogSource implements CatalogService.
func (s *service) SyncCatalogSource(id string) ([]byte, error) {
	path, err := s.sources().ID(id).Lit("_sync").Build()

	return s.post(path, err, nil)
}

// TestCatalogSource implements CatalogService.
func (s *service) TestCatalogSource(body any) ([]byte, error) {
	path, err := s.sources().Lit("_test").Build()

	return s.post(path, err, body)
}

// DiscoverCatalogSource implements CatalogService.
func (s *service) DiscoverCatalogSource(body any) ([]byte, error) {
	path, err := s.sources().Lit("_discover").Build()

	return s.post(path, err, body)
}

// CatalogSourceTemplates implements CatalogService (a bare array).
func (s *service) CatalogSourceTemplates() (Page, error) {
	return s.list(s.sources().Lit("templates"), BareArray{}, ListOpts{All: true}, nil)
}

// CatalogSourceSettings implements CatalogService.
func (s *service) CatalogSourceSettings() ([]byte, error) {
	return s.get(s.sources().Lit("_settings").Build())
}

// DiscoverSourceAgents implements CatalogService.
func (s *service) DiscoverSourceAgents(id string) ([]byte, error) {
	path, err := s.sources().ID(id).Lit("_discover-agents").Build()

	return s.post(path, err, nil)
}

// ListDiscoveredAgents implements CatalogService.
func (s *service) ListDiscoveredAgents(id string, opts ListOpts, filter url.Values) (Page, error) {
	return s.list(s.sources().ID(id).Lit("discovered-agents"), AIMPage{}, opts, filter)
}

// ImportSourceAgents implements CatalogService.
func (s *service) ImportSourceAgents(id string, body any) ([]byte, error) {
	path, err := s.sources().ID(id).Lit("_import-agents").Build()

	return s.post(path, err, body)
}

// SourceImportCandidates implements CatalogService. A read exposed as POST
// so that a provider token travels in the body (aim 6.0.0 spec).
func (s *service) SourceImportCandidates(id string, body any) ([]byte, error) {
	path, err := s.sources().ID(id).Lit("import-candidates").Build()

	return s.post(path, err, body)
}

// ImportSourceModels implements CatalogService.
func (s *service) ImportSourceModels(id string, body any) ([]byte, error) {
	path, err := s.sources().ID(id).Lit("imports", "models").Build()

	return s.post(path, err, body)
}

// AddSourceModels implements CatalogService.
func (s *service) AddSourceModels(id string, body any) ([]byte, error) {
	path, err := s.sources().ID(id).Lit("models").Build()

	return s.post(path, err, body)
}

// ResyncCatalogModels implements CatalogService (environment-wide).
func (s *service) ResyncCatalogModels() ([]byte, error) {
	path, err := s.sources().Lit("_resync-models").Build()

	return s.post(path, err, nil)
}

// AzureDeployments implements CatalogService (stores nothing).
func (s *service) AzureDeployments(body any) ([]byte, error) {
	path, err := s.sources().Lit("azure-deployments").Build()

	return s.post(path, err, body)
}

// --- sync runs ---

// ListSyncRuns implements CatalogService: one source's runs, or every run
// of the environment when sourceID is empty. filter carries the spec
// filters (q, status; trigger on a source's runs only).
func (s *service) ListSyncRuns(sourceID string, opts ListOpts, filter url.Values) (Page, error) {
	if sourceID == "" {
		return s.list(s.catalog().Lit("sync-runs"), AIMPage{}, opts, filter)
	}

	return s.list(s.sources().ID(sourceID).Lit("sync-runs"), AIMPage{}, opts, filter)
}

// GetSyncRun implements CatalogService. query narrows and pages the run's
// agent records (q, status, page, perPage); nil reads the first page.
func (s *service) GetSyncRun(sourceID, runID string, query url.Values) ([]byte, error) {
	path, err := s.sources().ID(sourceID).Lit("sync-runs").ID(runID).Build()
	if err == nil && len(query) > 0 {
		path += "?" + query.Encode()
	}

	return s.get(path, err)
}

// --- models ---

func (s *service) catalogModels() *client.PathBuilder {
	return s.catalog().Lit("models")
}

// ListCatalogModels implements CatalogService.
func (s *service) ListCatalogModels(variant ModelListVariant, opts ListOpts, filter url.Values) (Page, error) {
	if variant == ModelsAll {
		return s.list(s.catalogModels().Lit("_all"), AIMPage{}, opts, filter)
	}

	return s.list(s.catalogModels(), AIMPage{}, opts, filter)
}

// CatalogModelProviders implements CatalogService (a bare array of names).
func (s *service) CatalogModelProviders() (Page, error) {
	return s.list(s.catalogModels().Lit("_providers"), BareArray{}, ListOpts{All: true}, nil)
}

// GetCatalogModel implements CatalogService.
func (s *service) GetCatalogModel(id string) ([]byte, error) {
	return s.get(s.catalogModels().ID(id).Build())
}

// CreateCatalogModel implements CatalogService.
func (s *service) CreateCatalogModel(body any) ([]byte, error) {
	path, err := s.catalogModels().Build()

	return s.post(path, err, body)
}

// PrepareCatalogModelUpdate implements CatalogService.
func (s *service) PrepareCatalogModelUpdate(id string, patch []byte) (*PreparedWrite, error) {
	path, err := s.catalogModels().ID(id).Build()
	if err != nil {
		return nil, err
	}

	return s.prepareMergeUpdate(path, patch, ModelRequestFields)
}

// DeleteCatalogModel implements CatalogService.
func (s *service) DeleteCatalogModel(id string) error {
	return s.wp5Delete(s.catalogModels().ID(id).Build())
}

// ListModelPriceLists implements CatalogService (a bare array).
func (s *service) ListModelPriceLists() (Page, error) {
	return s.list(s.catalog().Lit("model-price-lists"), BareArray{}, ListOpts{All: true}, nil)
}

// --- skills ---

// ListSkills implements CatalogService.
func (s *service) ListSkills(opts ListOpts, filter url.Values) (Page, error) {
	return s.list(s.catalog().Lit("skills"), AIMPage{}, opts, filter)
}

// GetSkill implements CatalogService.
func (s *service) GetSkill(id string) ([]byte, error) {
	return s.get(s.catalog().Lit("skills").ID(id).Build())
}

// DeleteSkill implements CatalogService.
func (s *service) DeleteSkill(id string) error {
	return s.wp5Delete(s.catalog().Lit("skills").ID(id).Build())
}

// --- knowledge ---

func (s *service) knowledge() *client.PathBuilder {
	return s.catalog().Lit("knowledge")
}

// ListKnowledge implements CatalogService.
func (s *service) ListKnowledge(opts ListOpts, filter url.Values) (Page, error) {
	return s.list(s.knowledge(), AIMPage{}, opts, filter)
}

// GetKnowledge implements CatalogService.
func (s *service) GetKnowledge(id string) ([]byte, error) {
	return s.get(s.knowledge().ID(id).Build())
}

// CreateKnowledge implements CatalogService.
func (s *service) CreateKnowledge(body any) ([]byte, error) {
	path, err := s.knowledge().Build()

	return s.post(path, err, body)
}

// PrepareKnowledgeUpdate implements CatalogService.
func (s *service) PrepareKnowledgeUpdate(id string, patch []byte) (*PreparedWrite, error) {
	path, err := s.knowledge().ID(id).Build()
	if err != nil {
		return nil, err
	}

	return s.prepareMergeUpdate(path, patch, KnowledgeRequestFields)
}

// DeleteKnowledge implements CatalogService.
func (s *service) DeleteKnowledge(id string) error {
	return s.wp5Delete(s.knowledge().ID(id).Build())
}

// FetchRemoteKnowledge implements CatalogService (the control plane fetches
// the URI; nothing is stored).
func (s *service) FetchRemoteKnowledge(body any) ([]byte, error) {
	path, err := s.knowledge().Lit("_fetchRemote").Build()

	return s.post(path, err, body)
}
