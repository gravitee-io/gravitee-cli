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

func init() {
	registerRouteProbe("edge", func(s Service) {
		_, _ = s.EdgeConfiguration()
		_, _ = s.EdgeValidation()
		_, _ = s.EdgeValidateDraft(map[string]any{})
		_, _ = s.EdgeSaveConfiguration("", map[string]any{})
		_, _ = s.EdgeSaveConfiguration("proxy", map[string]any{})
		_, _ = s.EdgeSaveConfiguration("shadow-ai", map[string]any{})
		_, _ = s.EdgeSaveConfiguration("urls", map[string]any{})
		_, _ = s.EdgeDaemon()
		_, _ = s.EdgeDaemonAuth()
		_, _ = s.EdgeSetDaemonAuthMethods(map[string]any{})
		_, _ = s.EdgeInspectCertificate("pem")
		_, _ = s.EdgeEnrolCertificate("pem")
		_ = s.EdgeRemoveCertificate(probeID)
		_, _ = s.EdgeAgentTemplates()
		_, _ = s.EdgeAPIs("q")
		_, _ = s.EdgeAPI(probeID)
		_, _ = s.EdgeCreateAPI(map[string]any{})
		_, _ = s.EdgeAPISubscriptions(probeID, probeID)
		_, _ = s.EdgePlatformURLs()
	})
}
