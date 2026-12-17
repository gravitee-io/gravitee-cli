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
	"net/http"
	"sync"
)

// a2a routes. Reads serve the recorded 4.14.3 fixtures; the other answers
// are synthetic bodies with the keys recorded live.

const agentA2A = "/gamma/organizations/{org}/environments/{env}/modules/aim/a2a-proxies"

const agentProxy = `{"id":"9a1c7e52-0000-4000-8000-000000000003","name":"fake","contextPath":"/fake","status":"RUNNING",
"targetUrl":"https://agents.example.com/a","connectionUrl":"https://gateway.example.com/fake","apiVersion":"1.0.0",
"entityId":"a2a-proxy.fake","visibility":"PUBLIC","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z",
"plans":[{"id":"pl-1","name":"Default Keyless Plan","security":{"type":"KEY_LESS"},"validation":"MANUAL","status":"PUBLISHED"}]}`

func init() {
	register("a2a", func(s *Server) {
		s.Handle(http.MethodGet, agentA2A, Fixture("aim.a2a-proxies.page0"))
		// A proxy created for an agent fronts it: its kill switch then
		// reaches it (canStop, lever A2A_PROXY).
		lc := agentLifecycleOf(s)
		s.Handle(http.MethodPost, agentA2A, func(r *http.Request) Response {
			if agentID, _ := agentBody(r)["agentId"].(string); agentID != "" {
				lc.front(agentID)
			}

			return Response{Status: http.StatusCreated, Body: []byte(agentProxy)}
		})
		s.Handle(http.MethodGet, agentA2A+"/_agent-options", JSON(`[{"id":"9a1c7e52-0000-4000-8000-000000000001","name":"fake","endpointUrls":["https://agents.example.com/a"]}]`))
		s.Handle(http.MethodPost, agentA2A+"/_verify/paths", JSON(`{"ok":true}`))
		s.Handle(http.MethodPost, agentA2A+"/_import/preview", JSON(`{"name":"fake","contextPath":"/fake","targetUrl":"https://agents.example.com/a","plans":[],"upstreamAuthProvided":false,"identityProviderProvided":false,"version":"1.0.0"}`))
		s.Handle(http.MethodPost, agentA2A+"/_import/definition", agentStatus(http.StatusCreated, agentProxy))
		// A deleted proxy answers 404 on every route (live, K5b.2).
		gone := &agentGoneProxies{ids: map[string]bool{}}
		s.Handle(http.MethodGet, agentA2A+"/{id}", gone.unless(Fixture("aim.a2a-proxy")))
		s.Handle(http.MethodDelete, agentA2A+"/{id}", gone.remove)
		s.Handle(http.MethodGet, agentA2A+"/{id}/_export", JSON(`{"api":{"id":"9a1c7e52-0000-4000-8000-000000000003","name":"fake","type":"A2A_PROXY","endpointGroups":[{"name":"default-group","type":"a2a-proxy","endpoints":[{"name":"default","type":"a2a-proxy","configuration":{"target":"https://agents.example.com/a"}}]}]},"plans":[],"members":[],"pages":[],"metadata":[],"apiMedia":[],"export":{"source":"gamma"},"gamma":{"entityId":"a2a-proxy.fake"}}`))
		s.Handle(http.MethodPost, agentA2A+"/{id}/_duplicate", agentStatus(http.StatusCreated, agentProxy))
		s.Handle(http.MethodPost, agentA2A+"/{id}/_import/preview", JSON(`{"name":"fake","contextPath":"/fake","targetUrl":"https://agents.example.com/a","plans":[]}`))
		s.Handle(http.MethodPut, agentA2A+"/{id}/_import/definition", JSON(agentProxy))
		s.Handle(http.MethodPut, agentA2A+"/{id}/connection", JSON(agentProxy))
		// The deploy of set-connection and a2a-proxy deploy (management v2);
		// its read-back is foundation's deployable/{id}/general fixture
		// (DEPLOYED).
		s.Handle(http.MethodPost, "/management/v2/organizations/{org}/environments/{env}/apis/{id}/deployments",
			JSON(`{"id":"9a1c7e52-0000-4000-8000-000000000003","deploymentState":"DEPLOYED"}`))
	})
}

// agentGoneProxies are the A2A proxies deleted on one fake.
type agentGoneProxies struct {
	ids map[string]bool
	mu  sync.Mutex
}

func agentProxyID(r *http.Request) string {
	segs := split(r.URL.EscapedPath())
	for i, seg := range segs {
		if seg == "a2a-proxies" && i+1 < len(segs) {
			return segs[i+1]
		}
	}

	return ""
}

// agentProxyNotFound carries no code: the live 404 body of a deleted proxy is
// not recorded (K5b.2 checks the status only).
var agentProxyNotFound = Response{Status: http.StatusNotFound, Body: []byte(`{"message":"A2A proxy not found"}`)}

func (g *agentGoneProxies) unless(h Handler) Handler {
	return func(r *http.Request) Response {
		g.mu.Lock()
		gone := g.ids[agentProxyID(r)]
		g.mu.Unlock()

		if gone {
			return agentProxyNotFound
		}

		return h(r)
	}
}

func (g *agentGoneProxies) remove(r *http.Request) Response {
	g.mu.Lock()
	defer g.mu.Unlock()

	id := agentProxyID(r)
	if g.ids[id] {
		return agentProxyNotFound
	}

	g.ids[id] = true

	return Response{Status: http.StatusNoContent}
}
