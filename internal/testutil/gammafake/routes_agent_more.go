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
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
)

// agentFetchCard answers POST agents/_fetchCard with the live 4.14.3 rules: a
// host that is not public (localhost, a loopback or private address) and a
// host that serves no card (example.com itself) answer 502
// agent.card.fetch_failed; any other http(s) host answers 200 with the keys of
// a live fetch [a2aCard, capabilities, description, entrypoints, metadata,
// models, name, tools, version]. The card is fetched from the URL as is when
// it ends in .json, else from {url}/.well-known/agent-card.json; its endpoint
// is {scheme}://{host}/a2a/v1.
func agentFetchCard(r *http.Request) Response {
	var req struct {
		URL string `json:"url"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	u, err := url.Parse(req.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return agentCardError(http.StatusBadRequest, "agent.card.invalid_url", "The card URL must be an http or https URL.")
	}

	if !agentPublicCardHost(u.Hostname()) || u.Hostname() == "example.com" {
		return agentCardError(http.StatusBadGateway, "agent.card.fetch_failed", "Could not fetch the agent card.")
	}

	endpoint := u.Scheme + "://" + u.Host + "/a2a/v1"
	card, _ := json.Marshal(map[string]any{
		"protocolVersion": "1.0", "name": "fetched", "description": "synthetic fetched card", "version": "0.1.0",
		"supportedInterfaces": []any{map[string]any{"url": endpoint, "protocolBinding": "JSONRPC"}},
		"capabilities":        map[string]any{}, "defaultInputModes": []any{"text"}, "defaultOutputModes": []any{"text"}, "skills": []any{},
	})

	body, _ := json.Marshal(map[string]any{
		"name": "fetched", "description": "synthetic fetched card", "version": "0.1.0",
		"capabilities": []any{}, "metadata": map[string]any{}, "models": []any{}, "tools": []any{},
		"entrypoints": []any{map[string]any{"name": "JSONRPC", "protocol": "A2A", "transport": "JSONRPC", "url": endpoint}},
		"a2aCard":     string(card),
	})

	return Response{Status: http.StatusOK, Body: body}
}

func agentCardError(status int, code, message string) Response {
	body, _ := json.Marshal(map[string]string{"code": code, "message": message})

	return Response{Status: status, Body: body}
}

// agentPublicCardHost mirrors the control plane's outbound rule: localhost
// names and loopback, private, link-local or unspecified addresses are not
// fetched.
func agentPublicCardHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return false
	}

	ip := net.ParseIP(h)
	if ip == nil {
		return true
	}

	return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
}

// agentSourceStores holds the source store of each fake (*Server →
// *agentSourceStore), so the agent routes can name a source.
var agentSourceStores sync.Map

// agentSourceName returns the definition name of a source the fake holds ("" if
// none).
func agentSourceName(s *Server, id string) string {
	v, ok := agentSourceStores.Load(s)
	if !ok {
		return ""
	}

	st, _ := v.(*agentSourceStore) // only this type is stored

	st.mu.Lock()
	defer st.mu.Unlock()

	if o, ok := st.find(id); ok {
		return agentDef(o, "name")
	}

	return ""
}

// filterValues answers GET agents/_filterValues with the live rule: the
// values are drawn from the agents that exist now. The recorded agents of
// the environment stand behind the fixed part (source s-1, REGISTERED,
// UNCLASSIFIED); every agent the fake created or changed adds its source
// and risk classification, and every agent it knows adds its catalog
// state; a deleted agent adds nothing. States follow the enum order,
// sources the base then the agent ids' order.
func (lc *agentLifecycle) filterValues(s *Server) Response {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	sources := []any{map[string]any{"id": "s-1", "name": "source"}}
	seen := map[string]bool{"s-1": true}
	states := map[string]bool{"REGISTERED": true}
	risks := []any{"UNCLASSIFIED"}

	ids := make([]string, 0, len(lc.agents))
	for id := range lc.agents {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	for _, id := range ids {
		st := lc.agents[id]
		if st.deleted {
			continue
		}

		states[st.catalog] = true

		if risk, _ := st.request["riskClassification"].(string); risk != "" && !slices.Contains(risks, any(risk)) {
			risks = append(risks, risk)
		}

		if src, _ := st.request["sourceId"].(string); src != "" && !seen[src] {
			seen[src] = true
			sources = append(sources, map[string]any{"id": src, "name": agentSourceName(s, src)})
		}
	}

	catalog := []any{}

	for _, state := range []string{"REGISTERED", "PUBLISHED", "DEPRECATED", "RETIRED"} {
		if states[state] {
			catalog = append(catalog, state)
		}
	}

	return agentJSON(http.StatusOK, map[string]any{"sources": sources, "sponsors": []any{}, "catalogStates": catalog, "riskClassifications": risks})
}
