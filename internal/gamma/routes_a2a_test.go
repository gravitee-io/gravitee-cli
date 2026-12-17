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

// Route probe of the a2a area (owner: wp5-agent).
func init() {
	registerRouteProbe("a2a", func(s Service) {
		_, _ = s.ListA2AProxies(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetA2AProxy(probeID)
		_, _ = s.A2AAgentOptions()
		_, _ = s.VerifyA2APaths([]string{"/probe"})
		_, _ = s.CreateA2AProxy(map[string]any{})
		_, _ = s.PreviewA2AImport(map[string]any{})
		_, _ = s.ImportA2AProxy(map[string]any{})
		_, _ = s.PreviewA2AReimport(probeID, map[string]any{})
		_, _ = s.ReimportA2AProxy(probeID, map[string]any{})
		_, _ = s.ExportA2AProxy(probeID)
		_, _ = s.DuplicateA2AProxy(probeID, map[string]any{})
		if p, err := s.PrepareA2AConnection(probeID, []byte(`{"targetUrl":"https://example.com/a2a"}`)); err == nil {
			_, _ = s.CommitWrite(p)
		}
		_ = s.DeleteA2AProxy(probeID)
	})
}
