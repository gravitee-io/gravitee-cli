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
	registerRouteProbe("proxyplan", func(s Service) {
		_, _ = s.ResolveProxyType(probeID)

		for _, t := range []ProxyType{LLMProxy, MCPProxy, A2AProxy} {
			_, _ = s.ListProxyPlans(t, probeID)
			_, _ = s.CreateProxyPlan(t, probeID, map[string]string{})
			_, _ = s.UpdateProxyPlan(t, probeID, probeID, map[string]string{})

			for _, a := range []string{PlanPublish, PlanDeprecate, PlanClose, PlanReorder} {
				_, _ = s.ProxyPlanAction(t, probeID, probeID, a, nil)
			}
		}
	})
}
