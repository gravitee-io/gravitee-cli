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

// Route probes of the WP3 areas (mcp, studio, workflow): every service method
// is called once with the placeholder id, and the recorded METHOD template set
// must equal testdata/routes-used/<area>.txt.
func init() {
	def := json.RawMessage(`{}`)

	registerRouteProbe("mcp", func(s Service) {
		_, _ = s.ListMCPProxies(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetMCPProxy(probeID)
		_ = s.DeleteMCPProxy(probeID)
		_, _ = s.VerifyMCPPath("/p")
		_, _ = s.CreateMCPProxy(map[string]any{})
		_, _ = s.PreviewMCPProxyImport(def)
		_, _ = s.ImportMCPProxy(def)
		_, _ = s.PreviewMCPProxyReimport(probeID, def)
		_, _ = s.ReimportMCPProxy(probeID, def)
		_, _ = s.ExportMCPProxy(probeID)
		_, _ = s.DuplicateMCPProxy(probeID, map[string]any{})
		for _, sec := range []MCPProxySection{MCPSectionConnection, MCPSectionEntrypoints, MCPSectionProtocolVersions} {
			_, _ = s.SetMCPProxySection(probeID, sec, map[string]any{})
		}
		_, _ = s.GetMCPProxyHumanApproval(probeID)
		_, _ = s.SetMCPProxyHumanApproval(probeID, true)

		_, _ = s.ListMCPServers(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetMCPServer(probeID)
		_, _ = s.CreateMCPServer(map[string]any{})
		_, _ = s.UpdateMCPServer(probeID, map[string]any{})
		_ = s.DeleteMCPServer(probeID)
		_, _ = s.ExportMCPServer(probeID)
		_, _ = s.ParseMCPServerEntry(map[string]any{})
		_, _ = s.ImportMCPServerEntry(def)
		for _, k := range []MCPChildKind{MCPTools, MCPPrompts, MCPResources} {
			_, _ = s.ListMCPServerChildren(probeID, k, ListOpts{Page: 1, PerPage: 10})
			_, _ = s.GetMCPServerChild(probeID, k, probeID)
			_, _ = s.AddMCPServerChild(probeID, k, map[string]any{})
			_, _ = s.UpdateMCPServerChild(probeID, k, probeID, map[string]any{})
			_ = s.DeleteMCPServerChild(probeID, k, probeID)
		}
		_, _ = s.ImportMCPServerToolsFromAPIs(probeID, map[string]any{})
		_, _ = s.DiscoverMCPServer(map[string]any{})
		_, _ = s.CreateMCPServerSource(map[string]any{})
		_ = s.DeleteMCPServerSource(probeID)
		_, _ = s.ImportMCPServerIntoSource(probeID, map[string]any{})
		_, _ = s.ResyncMCPServerSource(probeID)
		_, _ = s.TestMCPServerConnection(probeID, map[string]any{})
	})

	registerRouteProbe("studio", func(s Service) {
		_, _ = s.CreateMCPStudio(map[string]any{})
		_, _ = s.SetMCPStudioSpecification(probeID, map[string]any{})
		_, _ = s.SetMCPStudioFGA(probeID, true)
		_, _ = s.MCPStudioUnavailableItems(probeID)
		_, _ = s.SetMCPStudioFilterToolsList(probeID, true)
		_, _ = s.UpdateStudioAPI(probeID, map[string]any{})
	})

	registerRouteProbe("workflow", func(s Service) {
		_, _ = s.ListWorkflowTools(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetWorkflowTool(probeID)
		_, _ = s.CreateWorkflowTool(map[string]any{})
		_, _ = s.UpdateWorkflowTool(probeID, map[string]any{})
		_ = s.DeleteWorkflowTool(probeID)
		_, _ = s.ValidateWorkflowTool("arazzo: 1.1.0")
		_, _ = s.PublishWorkflowTool(probeID)
		_, _ = s.ListAPIToolSources(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GenerateAPIToolCapabilities([]string{probeID})
	})
}
