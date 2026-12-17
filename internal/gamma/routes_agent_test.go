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

// Route probe of the agent area (owner: wp5-agent): every AgentService method
// is called once; the recorded set must equal routes-used/agent.txt.
func init() {
	registerRouteProbe("agent", func(s Service) {
		_, _ = s.ListAgents(ListOpts{Page: 1, PerPage: 10}, nil)
		_, _ = s.GetAgent(probeID)
		_, _ = s.CreateAgent(map[string]any{})
		if p, err := s.PrepareAgentUpdate(probeID, []byte(`{"definition":{"name":"probe"}}`)); err == nil {
			_, _ = s.CommitWrite(p)
		}
		_ = s.DeleteAgent(probeID)
		_, _ = s.PublishAgent(probeID)
		_, _ = s.UnpublishAgent(probeID)
		_, _ = s.RetireAgent(probeID)
		_, _ = s.AgentSwitch(probeID)
		_, _ = s.StopAgent(probeID)
		_, _ = s.StartAgent(probeID)
		_, _ = s.SetAgentCard(probeID, map[string]any{})
		_, _ = s.RemoveAgentCard(probeID)
		_, _ = s.FetchAgentCard(map[string]any{})
		_, _ = s.ParseAgentCard(map[string]any{})
		_, _ = s.AgentFilterValues()
		_, _ = s.AgentLineage(probeID, 1, 2)
		_, _ = s.AgentGatewaySubscriptions(probeID, "llm")
		_, _ = s.AgentIdentity(probeID)
		_, _ = s.AgentIdentitySuggestion(probeID)
		_, _ = s.LinkAgentIdentity(probeID, map[string]any{})
		_ = s.UnlinkAgentIdentity(probeID)
		_, _ = s.LinkAgentIdentityAM(probeID, map[string]any{})
		_, _, _ = s.CreateAgentIdentityAM(probeID, map[string]any{})
		_, _ = s.AgentAMClients(probeID)
	})
}
