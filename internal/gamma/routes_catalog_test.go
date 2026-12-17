// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package gamma

// Route probe of the catalog area (owner: wp5-agent).
func init() {
	registerRouteProbe("catalog", func(s Service) {
		page := ListOpts{Page: 1, PerPage: 10}
		_, _ = s.ListCatalogItems(page, nil)
		_, _ = s.GetCatalogItem(probeID)
		_ = s.DeleteCatalogItem(probeID)
		_, _ = s.ListCatalogSources(page, nil)
		_, _ = s.GetCatalogSource(probeID)
		_, _ = s.CreateCatalogSource(map[string]any{})
		if p, err := s.PrepareCatalogSourceUpdate(probeID, []byte(`{"definition":{"name":"probe"}}`)); err == nil {
			_, _ = s.CommitWrite(p)
		}
		_ = s.DeleteCatalogSource(probeID)
		_, _ = s.SyncCatalogSource(probeID)
		_, _ = s.TestCatalogSource(map[string]any{})
		_, _ = s.DiscoverCatalogSource(map[string]any{})
		_, _ = s.CatalogSourceTemplates()
		_, _ = s.CatalogSourceSettings()
		_, _ = s.DiscoverSourceAgents(probeID)
		_, _ = s.ListDiscoveredAgents(probeID, page, nil)
		_, _ = s.ImportSourceAgents(probeID, map[string]any{})
		_, _ = s.SourceImportCandidates(probeID, map[string]any{})
		_, _ = s.ImportSourceModels(probeID, map[string]any{})
		_, _ = s.AddSourceModels(probeID, map[string]any{})
		_, _ = s.ResyncCatalogModels()
		_, _ = s.AzureDeployments(map[string]any{})
		_, _ = s.ListSyncRuns("", page, nil)
		_, _ = s.ListSyncRuns(probeID, page, nil)
		_, _ = s.GetSyncRun(probeID, probeID, nil)
		_, _ = s.ListCatalogModels(ModelsCatalog, page, nil)
		_, _ = s.ListCatalogModels(ModelsAll, page, nil)
		_, _ = s.CatalogModelProviders()
		_, _ = s.GetCatalogModel(probeID)
		_, _ = s.CreateCatalogModel(map[string]any{})
		if p, err := s.PrepareCatalogModelUpdate(probeID, []byte(`{"definition":{"name":"probe"}}`)); err == nil {
			_, _ = s.CommitWrite(p)
		}
		_ = s.DeleteCatalogModel(probeID)
		_, _ = s.ListModelPriceLists()
		_, _ = s.ListSkills(page, nil)
		_, _ = s.GetSkill(probeID)
		_ = s.DeleteSkill(probeID)
		_, _ = s.ListKnowledge(page, nil)
		_, _ = s.GetKnowledge(probeID)
		_, _ = s.CreateKnowledge(map[string]any{})
		if p, err := s.PrepareKnowledgeUpdate(probeID, []byte(`{"definition":{"name":"probe"}}`)); err == nil {
			_, _ = s.CommitWrite(p)
		}
		_ = s.DeleteKnowledge(probeID)
		_, _ = s.FetchRemoteKnowledge(map[string]any{})
	})
}
