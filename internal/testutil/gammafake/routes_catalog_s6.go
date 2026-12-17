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

package gammafake

import (
	"fmt"
	"net/http"
	"strings"
)

// Agent-provider connection tests, discovery and import jobs and the Azure
// deployment listing of one fake, with the live 4.14.3 rules of a live
// probe. The fake reaches no provider:
//   - _test: no providerId → 400 source.input.invalid; a providerId that is
//     not an agent-provider plugin of the fake → 400 agent-provider.not-found;
//     no configuration → 400 agent-provider.configuration.invalid; any other
//     test → 200 {success:false, message, elapsedMillis} (nothing stored);
//   - azure-deployments: missing coordinates → 400 source.input.invalid; no
//     azureToken and no discoveryCredentialId → 400
//     llm-provider.azure-token-required; a credential → 400
//     llm-provider.credential.not-found; a token → 200 [] (nothing stored);
//   - _discover-agents / _import-agents of a source that is not
//     agent.provider.* → 400 source.not-agent-provider, of a deleted source
//     → 404; else 202 {jobId} (a new job each time). Nothing is ever
//     discovered, so discovered-agents is empty and an import of every
//     discovered agent (no or empty agentIds) → 400 source.no-agent-discovered.
var agentFakeAgentProviders = map[string]bool{"azure-foundry": true, "google-agent": true, "aws-bedrock-agentcore": true}

func (st *agentSourceStore) testConnection(r *http.Request) Response {
	body := agentBody(r)
	provider, _ := body["providerId"].(string)

	switch {
	case provider == "":
		return agentError(http.StatusBadRequest, "source.input.invalid", "providerId is required")
	case !agentFakeAgentProviders[provider]:
		return agentError(http.StatusBadRequest, "agent-provider.not-found", "No agent-provider plugin is deployed with id '"+provider+"'")
	case body["configuration"] == nil || body["configuration"] == "":
		return agentError(http.StatusBadRequest, "agent-provider.configuration.invalid",
			"The configuration of agent-provider '"+provider+"' is invalid: $: required property 'authentication' not found")
	}

	return agentJSON(http.StatusOK, map[string]any{"success": false, "message": "synthetic: the fake reaches no agent provider", "elapsedMillis": 1})
}

func (st *agentSourceStore) azureDeployments(r *http.Request) Response {
	body := agentBody(r)

	for _, k := range []string{"subscriptionId", "resourceGroup", "accountName"} {
		if v, _ := body[k].(string); strings.TrimSpace(v) == "" {
			return agentError(http.StatusBadRequest, "source.input.invalid", "subscriptionId, resourceGroup and accountName are required")
		}
	}

	token, _ := body["azureToken"].(string)
	cred, _ := body["discoveryCredentialId"].(string)

	switch {
	case token != "":
		return agentJSON(http.StatusOK, []any{})
	case cred != "":
		return agentError(http.StatusBadRequest, "llm-provider.credential.not-found", "The credential '"+cred+"' does not exist.")
	}

	return agentError(http.StatusBadRequest, "llm-provider.azure-token-required",
		"Listing the deployments of the Azure account needs a bearer token or a discovery credential")
}

// agentJob answers a discovery or import start on the source of the path.
func (st *agentSourceStore) agentJob(importing bool) Handler {
	return func(r *http.Request) Response {
		segs := split(r.URL.EscapedPath())
		id := segs[len(segs)-2]

		var body map[string]any
		if importing {
			body = agentBody(r)
		}

		st.mu.Lock()
		defer st.mu.Unlock()

		s, ok := st.find(id)

		switch {
		case !ok && st.gone[id]:
			return agentPlain(http.StatusNotFound, "not found")
		case ok && !strings.HasPrefix(fmt.Sprint(s["sourceKind"]), "agent.provider."):
			return agentError(http.StatusBadRequest, "source.not-agent-provider", "the source is not an agent-provider source")
		case importing:
			if ids, _ := body["agentIds"].([]any); len(ids) == 0 {
				return agentError(http.StatusBadRequest, "source.no-agent-discovered",
					"No agent was ever discovered for source '"+id+"': discover its agents before importing them all")
			}
		}

		st.next++

		return agentJSON(http.StatusAccepted, map[string]any{"jobId": fmt.Sprintf("9a1c7e52-0000-4000-8000-0000000f%04d", st.next)})
	}
}

// discovered answers the (always empty) discovered agents of a source.
func (st *agentSourceStore) discovered(r *http.Request) Response {
	segs := split(r.URL.EscapedPath())
	id := segs[len(segs)-2]

	st.mu.Lock()
	defer st.mu.Unlock()

	s, ok := st.find(id)

	switch {
	case !ok && st.gone[id]:
		return agentPlain(http.StatusNotFound, "not found")
	case ok && !strings.HasPrefix(fmt.Sprint(s["sourceKind"]), "agent.provider."):
		return agentError(http.StatusBadRequest, "source.not-agent-provider", "the source is not an agent-provider source")
	}

	return Response{Status: http.StatusOK, Body: []byte(agentEmptyPage)}
}
