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

// a2a routes (owner: wp5-agent). Reads serve the recorded 4.14.3 fixtures;
// the other answers are synthetic bodies with the keys spike SB-A2A-1
// recorded live (design/spikes.md).

const wp5A2A = "/gamma/organizations/{org}/environments/{env}/modules/aim/a2a-proxies"

const wp5Proxy = `{"id":"9a1c7e52-0000-4000-8000-000000000003","name":"fake","contextPath":"/fake","status":"RUNNING",
"targetUrl":"https://agents.example.com/a","connectionUrl":"https://gateway.example.com/fake","apiVersion":"1.0.0",
"entityId":"a2a-proxy.fake","visibility":"PUBLIC","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z",
"plans":[{"id":"pl-1","name":"Default Keyless Plan","security":{"type":"KEY_LESS"},"validation":"MANUAL","status":"PUBLISHED"}]}`

func init() {
	register("a2a", func(s *Server) {
		s.Handle(http.MethodGet, wp5A2A, Fixture("aim.a2a-proxies.page0"))
		// A proxy created for an agent fronts it: its kill switch then
		// reaches it (canStop, lever A2A_PROXY; SB-AG-1 S8).
		lc := wp5LifecycleOf(s)
		s.Handle(http.MethodPost, wp5A2A, func(r *http.Request) Response {
			if agentID, _ := wp5Body(r)["agentId"].(string); agentID != "" {
				lc.front(agentID)
			}

			return Response{Status: http.StatusCreated, Body: []byte(wp5Proxy)}
		})
		s.Handle(http.MethodGet, wp5A2A+"/_agent-options", JSON(`[{"id":"9a1c7e52-0000-4000-8000-000000000001","name":"fake","endpointUrls":["https://agents.example.com/a"]}]`))
		s.Handle(http.MethodPost, wp5A2A+"/_verify/paths", JSON(`{"ok":true}`))
		s.Handle(http.MethodPost, wp5A2A+"/_import/preview", JSON(`{"name":"fake","contextPath":"/fake","targetUrl":"https://agents.example.com/a","plans":[],"upstreamAuthProvided":false,"identityProviderProvided":false,"version":"1.0.0"}`))
		s.Handle(http.MethodPost, wp5A2A+"/_import/definition", wp5Status(http.StatusCreated, wp5Proxy))
		// A deleted proxy answers 404 on every route (live, K5b.2).
		gone := &wp5GoneProxies{ids: map[string]bool{}}
		s.Handle(http.MethodGet, wp5A2A+"/{id}", gone.unless(Fixture("aim.a2a-proxy")))
		s.Handle(http.MethodDelete, wp5A2A+"/{id}", gone.remove)
		s.Handle(http.MethodGet, wp5A2A+"/{id}/_export", JSON(`{"api":{"id":"9a1c7e52-0000-4000-8000-000000000003","name":"fake","type":"A2A_PROXY","endpointGroups":[{"name":"default-group","type":"a2a-proxy","endpoints":[{"name":"default","type":"a2a-proxy","configuration":{"target":"https://agents.example.com/a"}}]}]},"plans":[],"members":[],"pages":[],"metadata":[],"apiMedia":[],"export":{"source":"gamma"},"gamma":{"entityId":"a2a-proxy.fake"}}`))
		s.Handle(http.MethodPost, wp5A2A+"/{id}/_duplicate", wp5Status(http.StatusCreated, wp5Proxy))
		s.Handle(http.MethodPost, wp5A2A+"/{id}/_import/preview", JSON(`{"name":"fake","contextPath":"/fake","targetUrl":"https://agents.example.com/a","plans":[]}`))
		s.Handle(http.MethodPut, wp5A2A+"/{id}/_import/definition", JSON(wp5Proxy))
		s.Handle(http.MethodPut, wp5A2A+"/{id}/connection", JSON(wp5Proxy))
		// The deploy of set-connection and a2a-proxy deploy (management v2);
		// its read-back is WP0's deployable/{id}/general fixture (DEPLOYED).
		s.Handle(http.MethodPost, "/management/v2/organizations/{org}/environments/{env}/apis/{id}/deployments",
			JSON(`{"id":"9a1c7e52-0000-4000-8000-000000000003","deploymentState":"DEPLOYED"}`))
	})
}

// wp5GoneProxies are the A2A proxies deleted on one fake.
type wp5GoneProxies struct {
	ids map[string]bool
	mu  sync.Mutex
}

func wp5ProxyID(r *http.Request) string {
	segs := split(r.URL.EscapedPath())
	for i, seg := range segs {
		if seg == "a2a-proxies" && i+1 < len(segs) {
			return segs[i+1]
		}
	}

	return ""
}

// wp5ProxyNotFound carries no code: the live 404 body of a deleted proxy is
// not recorded (K5b.2 checks the status only).
var wp5ProxyNotFound = Response{Status: http.StatusNotFound, Body: []byte(`{"message":"A2A proxy not found"}`)}

func (g *wp5GoneProxies) unless(h Handler) Handler {
	return func(r *http.Request) Response {
		g.mu.Lock()
		gone := g.ids[wp5ProxyID(r)]
		g.mu.Unlock()

		if gone {
			return wp5ProxyNotFound
		}

		return h(r)
	}
}

func (g *wp5GoneProxies) remove(r *http.Request) Response {
	g.mu.Lock()
	defer g.mu.Unlock()

	id := wp5ProxyID(r)
	if g.ids[id] {
		return wp5ProxyNotFound
	}

	g.ids[id] = true

	return Response{Status: http.StatusNoContent}
}
