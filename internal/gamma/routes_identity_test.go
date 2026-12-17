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
	registerRouteProbe("identity", func(s Service) {
		_, _ = s.IdentityProviders(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.IdentityProvider(probeID)
		_, _ = s.IdentityProviderCreate(map[string]any{})
		_, _ = s.IdentityProviderUpdate(probeID, map[string]any{})
		_ = s.IdentityProviderDelete(probeID)
		_, _ = s.IdentityAMStatus()
		_, _ = s.AMAgents(probeID, probeID, ListOpts{Page: 1, PerPage: 10})
		_, _ = s.AMAgent(probeID, probeID, probeID)
		_, _, _ = s.AMAgentCreate(probeID, probeID, map[string]any{})
		_, _ = s.AMAgentUpdate(probeID, probeID, probeID, map[string]any{})
		_ = s.AMAgentDelete(probeID, probeID, probeID)
		for _, k := range AMAgentCredentialKinds {
			_, _ = s.AMAgentSetCredential(probeID, probeID, probeID, k, map[string]any{})
		}
		_, _ = s.AMTrustDomains(probeID, probeID)
		_, _ = s.AMTrustDomainCreate(probeID, probeID, map[string]any{})
		_, _ = s.AMIdentityProviders(probeID, probeID)
		_, _ = s.AMCimdStatus(probeID, probeID)
		_, _ = s.AMCimdValidate(probeID, probeID, map[string]any{})
	})
}
