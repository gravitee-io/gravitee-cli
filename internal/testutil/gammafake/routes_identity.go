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

package gammafake

import (
	"encoding/json"
	"io"
	"net/http"
)

// FakeAMClientSecret is the synthetic one-time client secret of the fake AM
// agent create; a test asserts it reaches the --secret-file only.
const FakeAMClientSecret = "fake-am-client-secret-0123456789abcdef" //nolint:gosec // a synthetic test value, never a credential

// identity routes (owner: wp1-discovery): synthetic agent identity reads.
func init() {
	register("identity", func(s *Server) {
		const idps = "/gamma/organizations/{org}/environments/{env}/modules/aim/catalog/agent-identity-providers"

		const dom = "/gamma/organizations/{org}/environments/{env}/modules/aim/identity/environments/{amEnv}/domains/{domain}"

		s.Handle(http.MethodGet, idps, JSON(`{"data":[{"id":"idp-1","name":"issuer","issuerUrl":"https://idp.example.com","agentCount":0}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`))
		s.Handle(http.MethodGet, idps+"/{id}", JSON(`{"id":"idp-1","name":"issuer","issuerUrl":"https://idp.example.com","agentCount":0}`))
		s.Handle(http.MethodGet, idps+"/access-management", JSON(`{"connected":true,"issuerUrl":"https://am.example.com/agents/oidc","agentCount":0}`))
		s.Handle(http.MethodGet, dom+"/agents", JSON(`{"items":[{"id":"agent-1","name":"agent","type":"AGENT","subType":"AUTONOMOUS","enabled":true}],"page":0,"perPage":10,"total":1}`))
		s.Handle(http.MethodGet, dom+"/agents/{id}", JSON(`{"id":"agent-1","name":"agent","clientId":"client-1","enabled":true}`))
		s.Handle(http.MethodGet, dom+"/trust-domains", JSON(`[]`))
		s.Handle(http.MethodGet, dom+"/identity-providers", JSON(`[{"id":"default-idp","name":"Default","type":"mongo-am-idp"}]`))
		s.Handle(http.MethodGet, dom+"/cimd-status", JSON(`{"enabled":false}`))

		// Writes and outbound checks, with the 4.14.3 answer shapes (spikes.md
		// WP1-C2/C3). A credential PUT answers the agent (AgentResponse).
		for _, kind := range []string{"identity", "jwks", "spiffe"} {
			s.Handle(http.MethodPut, dom+"/agents/{id}/"+kind, JSON(`{"id":"agent-1","name":"agent","clientId":"client-1","enabled":true,"identityProviders":[],"settings":{"agent":{"agentType":"AUTONOMOUS"},"oauth":{"clientId":"client-1","tokenEndpointAuthMethod":"client_secret_basic"}}}`))
		}

		// Provider and AM agent writes (spikes.md WP1 identity provider,
		// SB-ID-1, WP1-C7): create answers 201 with the object (an AM agent
		// create carries the one-time clientSecret, a synthetic value here),
		// update 200, delete 204. The replay is stateless: a read after a
		// write still answers the object above.
		s.Handle(http.MethodPost, idps, w1Status(http.StatusCreated, `{"id":"idp-1","name":"issuer","issuerUrl":"https://idp.example.com","agentCount":0,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`))
		s.Handle(http.MethodPut, idps+"/{id}", JSON(`{"id":"idp-1","name":"issuer","issuerUrl":"https://idp.example.com","agentCount":0,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`))
		s.Handle(http.MethodDelete, idps+"/{id}", w1Status(http.StatusNoContent, ""))
		s.Handle(http.MethodPost, dom+"/agents", w1Status(http.StatusCreated, `{"id":"agent-1","name":"agent","clientId":"client-1","clientSecret":"`+FakeAMClientSecret+`","type":"AGENT","subType":"AUTONOMOUS","enabled":true,"identityProviders":[],"settings":{"agent":{"agentType":"AUTONOMOUS"}},"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`))
		s.Handle(http.MethodPatch, dom+"/agents/{id}", w1AgentPatch)
		s.Handle(http.MethodDelete, dom+"/agents/{id}", w1Status(http.StatusNoContent, ""))

		s.Handle(http.MethodPost, dom+"/trust-domains", JSON(`{"id":"td-1","name":"spire","bundleSource":"JWKS_URL","jwksUrl":"https://spire.example.com/keys"}`))
		s.Handle(http.MethodPost, dom+"/cimd/validate", JSON(`{"clientName":"client","redirectUris":["https://client.example.com/cb"],"grantTypes":["authorization_code"],"responseTypes":["code"],"scopes":[],"tokenEndpointAuthMethod":"none","raw":{}}`))
	})
}

func w1Status(code int, body string) Handler {
	return func(*http.Request) Response {
		if body == "" {
			return Response{Status: code}
		}

		return Response{Status: code, Body: []byte(body)}
	}
}

// w1AgentPatch is the aim 6.0.0 agent PATCH (spikes.md WP1-FIX, WP1-R2S3):
// its DTO holds name and description only; every other key is dropped, and a
// body with neither answers 400. The answer is the agent with the applied
// fields (stateless: a later GET still answers the agent above).
func w1AgentPatch(r *http.Request) Response {
	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

	var body map[string]any

	_ = json.Unmarshal(data, &body)

	agent := map[string]any{"id": "agent-1", "name": "agent", "clientId": "client-1", "enabled": true}
	applied := false

	for _, k := range []string{"name", "description"} {
		if v, ok := body[k].(string); ok {
			agent[k] = v
			applied = true
		}
	}

	if !applied {
		return Response{Status: http.StatusBadRequest,
			Body: []byte(`{"http_status":400,"message":"You need to specify at least one value to update."}`)}
	}

	out, _ := json.Marshal(agent)

	return Response{Status: http.StatusOK, Body: out}
}
