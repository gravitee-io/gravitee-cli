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
	"io"
	"net/http"
	"sync"
)

// agent routes (owner: wp5-agent). Reads serve the recorded 4.14.3
// fixtures; the other answers are synthetic bodies with the keys spike
// SB-AG-1 recorded live (design/spikes.md).

const wp5Agents = "/gamma/organizations/{org}/environments/{env}/modules/aim/catalog/agents"

func init() {
	register("agent", func(s *Server) {
		s.Handle(http.MethodGet, wp5Agents, Fixture("aim.catalog.agents"))
		s.Handle(http.MethodPost, wp5Agents, func(r *http.Request) Response { return wp5LifecycleOf(s).create(r) })
		s.Handle(http.MethodGet, wp5Agents+"/_filterValues", func(*http.Request) Response { return wp5LifecycleOf(s).filterValues(s) })
		s.Handle(http.MethodPost, wp5Agents+"/_parseCard", JSON(`{"name":"card","description":"synthetic","version":"1.0.0","capabilities":[],"entrypoints":[{"protocol":"A2A","name":"JSONRPC","transport":"JSONRPC","url":"https://agents.example.com/a"}],"metadata":{},"models":[],"tools":[],"a2aCard":"{}"}`))
		s.Handle(http.MethodPost, wp5Agents+"/_fetchCard", wp5FetchCard)
		// The catalog lifecycle, the kill switch and the stored request
		// fields are stateful per fake (live rules: spikes SB-AG-1, WP5-R3).
		ids := &wp5Identities{bound: map[string]map[string]any{}}
		lc := wp5LifecycleOf(s)
		lc.ids = ids
		s.Handle(http.MethodGet, wp5Agents+"/{id}", lc.get)
		s.Handle(http.MethodPut, wp5Agents+"/{id}", lc.put)
		s.Handle(http.MethodDelete, wp5Agents+"/{id}", lc.deleteAgent)
		s.Handle(http.MethodGet, wp5Agents+"/{id}/switch", lc.getSwitch)
		s.Handle(http.MethodPost, wp5Agents+"/{id}/_stop", lc.kill("STOP", "STOPPED"))
		s.Handle(http.MethodPost, wp5Agents+"/{id}/_start", lc.kill("START", "RUNNING"))
		s.Handle(http.MethodPost, wp5Agents+"/{id}/_publish", lc.move("PUBLISHED", "REGISTERED"))
		s.Handle(http.MethodPost, wp5Agents+"/{id}/_unpublish", lc.move("REGISTERED", "PUBLISHED"))
		s.Handle(http.MethodPost, wp5Agents+"/{id}/_retire", lc.move("RETIRED", "REGISTERED", "PUBLISHED", "DEPRECATED"))

		s.Handle(http.MethodPut, wp5Agents+"/{id}/a2aCard", lc.setCard)
		s.Handle(http.MethodDelete, wp5Agents+"/{id}/a2aCard", lc.removeCard)
		s.Handle(http.MethodGet, wp5Agents+"/{id}/lineage", wp5Lineage)
		s.Handle(http.MethodGet, wp5Agents+"/{id}/gateway-subscriptions", JSON(`{"subscriptions":[]}`))
		// The identity binding is stateful per fake (spikes WP5-R2): link,
		// link-am and create-am answer 201 once and 409 while bound; unlink
		// answers 204, then 404; an agent with an identity is not deleted.
		s.Handle(http.MethodGet, wp5Agents+"/{id}/identity", ids.get)
		s.Handle(http.MethodPost, wp5Agents+"/{id}/identity", ids.link)
		s.Handle(http.MethodDelete, wp5Agents+"/{id}/identity", ids.unlink)
		s.Handle(http.MethodGet, wp5Agents+"/{id}/identity/suggestion", ids.suggestion)
		s.Handle(http.MethodPost, wp5Agents+"/{id}/identity/access-management/_link", ids.linkAM)
		// create-am answers the client secret once (aim 6.0.0
		// AccessManagementAgentIdentity); the value is synthetic.
		s.Handle(http.MethodPost, wp5Agents+"/{id}/identity/access-management", ids.createAM)
		s.Handle(http.MethodGet, wp5Agents+"/{id}/identity/access-management/clients", JSON(`[{"identityId":"am-1","name":"client","description":"synthetic"}]`))
	})
}

// wp5Lineage requires the window, as the server does (400
// agent.lineage.window.invalid without from and to).
func wp5Lineage(r *http.Request) Response {
	q := r.URL.Query()
	if q.Get("from") == "" || q.Get("to") == "" {
		return Response{Status: http.StatusBadRequest, Body: []byte(`{"code":"agent.lineage.window.invalid","message":"from and to are required"}`)}
	}

	return Response{Status: http.StatusOK, Body: []byte(`{"trafficKnown":true,"proxiesWithheld":false,"truncated":false,"nodes":[{"id":"agent:x","kind":"AGENT"}],"edges":[],"window":{}}`)}
}

// wp5Status serves a fixed body with a status (an empty body when body is "").
func wp5Status(code int, body string) Handler {
	return func(*http.Request) Response {
		if body == "" {
			return Response{Status: code}
		}

		return Response{Status: code, Body: []byte(body)}
	}
}

// wp5FakeAMSecret is the synthetic one-time secret create-am answers.
const wp5FakeAMSecret = "fake-one-time-secret-0123456789" //nolint:gosec // synthetic test value, not a credential

// wp5Identities holds the identity bindings of one fake, keyed by agent id.
// The answers carry the keys recorded live on 4.14.3 (spikes WP5-R2).
type wp5Identities struct {
	bound map[string]map[string]any
	mu    sync.Mutex
}

func wp5AgentID(r *http.Request) string {
	segs := split(r.URL.EscapedPath())
	for i, seg := range segs {
		if seg == "agents" && i+1 < len(segs) {
			return segs[i+1]
		}
	}

	return ""
}

func wp5Error(status int, code, msg string) Response {
	b, _ := json.Marshal(map[string]any{"code": code, "message": msg})

	return Response{Status: status, Body: b}
}

func wp5Body(r *http.Request) map[string]any {
	var m map[string]any

	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(data, &m)

	return m
}

func wp5App(agentID string) map[string]any {
	return map[string]any{"id": "app-" + agentID, "name": "fake"}
}

func (ids *wp5Identities) get(r *http.Request) Response {
	ids.mu.Lock()
	defer ids.mu.Unlock()

	if cur, ok := ids.bound[wp5AgentID(r)]; ok {
		b, _ := json.Marshal(cur)

		return Response{Status: http.StatusOK, Body: b}
	}

	return Response{Status: http.StatusNoContent}
}

// bind stores identity for the agent of r and answers it (201), or 409
// when the agent is bound already.
func (ids *wp5Identities) bind(r *http.Request, identity map[string]any, answer any) Response {
	ids.mu.Lock()
	defer ids.mu.Unlock()

	id := wp5AgentID(r)
	if _, ok := ids.bound[id]; ok {
		return wp5Error(http.StatusConflict, "agent.identity.present", "the agent already has an identity")
	}

	ids.bound[id] = identity
	b, _ := json.Marshal(answer)

	return Response{Status: http.StatusCreated, Body: b}
}

func (ids *wp5Identities) link(r *http.Request) Response {
	body := wp5Body(r)

	provider, _ := body["providerId"].(string)
	clientID, _ := body["clientId"].(string)

	if provider == "" || clientID == "" {
		return wp5Error(http.StatusBadRequest, "agent.identity.invalid", "providerId and clientId are required")
	}

	identity := map[string]any{
		"source": "EXTERNAL_PROVIDER", "clientId": clientID, "application": wp5App(wp5AgentID(r)),
		"provider": map[string]any{"id": provider, "name": "provider", "issuerUrl": "https://idp.example.com"},
	}

	return ids.bind(r, identity, identity)
}

func (ids *wp5Identities) linkAM(r *http.Request) Response {
	identityID, _ := wp5Body(r)["identityId"].(string)
	if identityID == "" {
		return wp5Error(http.StatusBadRequest, "agent.identity.invalid", "identityId is required")
	}

	identity := map[string]any{
		"source": "ACCESS_MANAGEMENT", "accessManagementClient": "LINKED", "accessManagementClientReachable": true,
		"accessManagementIdentityId": identityID, "accessManagementUrl": "https://am.example.com", "clientId": "client-1",
		"application": wp5App(wp5AgentID(r)),
	}

	return ids.bind(r, identity, identity)
}

func (ids *wp5Identities) createAM(r *http.Request) Response {
	identity := map[string]any{
		"source": "ACCESS_MANAGEMENT", "accessManagementClient": "CREATED", "accessManagementClientReachable": true,
		"accessManagementIdentityId": "am-" + wp5AgentID(r), "accessManagementUrl": "https://am.example.com",
		"clientId": "client-1", "application": wp5App(wp5AgentID(r)),
	}

	return ids.bind(r, identity, map[string]any{"identity": identity, "clientSecret": wp5FakeAMSecret})
}

func (ids *wp5Identities) unlink(r *http.Request) Response {
	ids.mu.Lock()
	defer ids.mu.Unlock()

	id := wp5AgentID(r)
	if _, ok := ids.bound[id]; !ok {
		return wp5Error(http.StatusNotFound, "agent.identity.not_found", "the agent has no identity")
	}

	delete(ids.bound, id)

	return Response{Status: http.StatusNoContent}
}

func (ids *wp5Identities) deleteAgent(r *http.Request) Response {
	ids.mu.Lock()
	defer ids.mu.Unlock()

	if _, ok := ids.bound[wp5AgentID(r)]; ok {
		return wp5Error(http.StatusConflict, "agent.identity.present", "the agent has an identity, which must be deleted first")
	}

	return Response{Status: http.StatusNoContent}
}

// WP5SuggestedAgent is the agent whose identity suggestion is a body (an
// import found one: aim 6.0.0 AgentIdentitySuggestion, live keys
// blueprintId, clientId, issuerUrl, provider); every other agent answers
// 204, like a bound one (spec: 204 once the agent has an identity).
const WP5SuggestedAgent = "9a1c7e52-0000-4000-8000-000000000005"

func (ids *wp5Identities) suggestion(r *http.Request) Response {
	ids.mu.Lock()
	defer ids.mu.Unlock()

	id := wp5AgentID(r)
	if _, bound := ids.bound[id]; bound || id != WP5SuggestedAgent {
		return Response{Status: http.StatusNoContent}
	}

	return Response{Status: http.StatusOK, Body: []byte(`{"clientId":"client-5","blueprintId":"blueprint-5",` +
		`"issuerUrl":"https://login.example.com/tenant-5/v2.0","provider":{"id":"idp-5","name":"tenant",` +
		`"issuerUrl":"https://login.example.com/tenant-5/v2.0"}}`)}
}

// wp5AgentRequestFields are the editable keys a PUT replaces (aim 6.0.0
// AgentRequest; SB-AG-1: an omitted one is cleared).
var wp5AgentRequestFields = []string{
	"sourceId", "entityId", "definition", "metadata", "applicationId", "state",
	"ownerId", "riskClassification", "origin", "sponsorId",
}

// wp5AgentState is what the fake keeps about one agent.
type wp5AgentState struct {
	request map[string]any // the fields of the last PUT (nil: the recorded agent)
	catalog string         // catalogState
	stored  string         // switchState (what the last stop/start asked for)
	fronted bool           // an A2A proxy was created for the agent (canStop, lever A2A_PROXY)
	deleted bool
	card    *string // nil: the recorded definition; "": card removed; else the card set
}

// wp5Lifecycle keeps the agents of one fake.
type wp5Lifecycle struct {
	ids    *wp5Identities
	agents map[string]*wp5AgentState
	mu     sync.Mutex
}

var wp5Lifecycles sync.Map // *Server → *wp5Lifecycle

// wp5LifecycleOf returns the agent state of a fake, shared by the agent and
// the a2a routes (an A2A proxy created for an agent fronts it).
func wp5LifecycleOf(s *Server) *wp5Lifecycle {
	v, _ := wp5Lifecycles.LoadOrStore(s, &wp5Lifecycle{agents: map[string]*wp5AgentState{}})

	lc, _ := v.(*wp5Lifecycle) // only this type is stored

	return lc
}

// state returns the agent's state; the caller holds lc.mu.
func (lc *wp5Lifecycle) state(id string) *wp5AgentState {
	st, ok := lc.agents[id]
	if !ok {
		st = &wp5AgentState{catalog: "REGISTERED", stored: "RUNNING"}
		lc.agents[id] = st
	}

	return st
}

// front marks the agent as fronted by an A2A proxy.
func (lc *wp5Lifecycle) front(agentID string) {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	lc.state(agentID).fronted = true
}

var wp5NotFound = wp5Error(http.StatusNotFound, "agent.not_found", "agent not found")

// view renders the agent: the recorded envelope with the fake's state.
func (lc *wp5Lifecycle) view(id string, st *wp5AgentState) Response {
	base, err := LoadFixture("aim.agent")
	if err != nil {
		return Response{Status: http.StatusInternalServerError, Body: []byte(`{"message":"missing fixture"}`)}
	}

	var m map[string]any
	if err := json.Unmarshal(base.Body, &m); err != nil {
		return Response{Status: http.StatusInternalServerError, Body: []byte(`{"message":"bad fixture"}`)}
	}

	if st.request != nil {
		for _, k := range wp5AgentRequestFields {
			if v, ok := st.request[k]; ok {
				m[k] = v
			} else {
				delete(m, k)
			}
		}
	}

	if def, ok := m["definition"].(map[string]any); ok && st.card != nil {
		// SB-AG-1: a card brings its endpoints; its removal takes them away.
		delete(def, "a2aCard")
		def["entrypoints"] = []any{}

		if *st.card != "" {
			def["a2aCard"] = *st.card
			def["entrypoints"] = []any{map[string]any{"protocol": "A2A", "name": "JSONRPC", "transport": "JSONRPC", "url": "https://agents.example.com/a"}}
		}
	}

	m["id"], m["catalogState"], m["switchState"], m["canStop"] = id, st.catalog, st.stored, st.fronted
	b, _ := json.Marshal(m)

	return Response{Status: http.StatusOK, Body: b}
}

func (lc *wp5Lifecycle) get(r *http.Request) Response {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	id := wp5AgentID(r)
	if st := lc.state(id); !st.deleted {
		return lc.view(id, st)
	}

	return wp5NotFound
}

// put replaces the editable fields (SB-AG-1); a retired agent is read-only
// (409 agent.retired).
func (lc *wp5Lifecycle) put(r *http.Request) Response {
	body := wp5Body(r)

	lc.mu.Lock()
	defer lc.mu.Unlock()

	id := wp5AgentID(r)
	st := lc.state(id)

	switch {
	case st.deleted:
		return wp5NotFound
	case st.catalog == "RETIRED":
		return wp5Error(http.StatusConflict, "agent.retired", "a retired agent is read-only")
	}

	st.request = map[string]any{}

	for _, k := range wp5AgentRequestFields {
		if v, ok := body[k]; ok {
			st.request[k] = v
		}
	}

	return lc.view(id, st)
}

// move is a catalog transition to target from one of the from states;
// any other start answers 409 agent.catalog_state.transition_not_allowed
// (SB-AG-1: _publish after retire).
func (lc *wp5Lifecycle) move(target string, from ...string) Handler {
	return func(r *http.Request) Response {
		lc.mu.Lock()
		defer lc.mu.Unlock()

		id := wp5AgentID(r)

		st := lc.state(id)
		if st.deleted {
			return wp5NotFound
		}

		for _, f := range from {
			if st.catalog == f {
				st.catalog = target

				return lc.view(id, st)
			}
		}

		return wp5Error(http.StatusConflict, "agent.catalog_state.transition_not_allowed", "the agent is "+st.catalog)
	}
}

// kill stops or starts the agent: the stored switch state moves, the A2A
// lever applies when the agent is fronted (SB-AG-1 S8).
func (lc *wp5Lifecycle) kill(action, stored string) Handler {
	return func(r *http.Request) Response {
		lc.mu.Lock()
		defer lc.mu.Unlock()

		id := wp5AgentID(r)

		st := lc.state(id)
		if st.deleted {
			return wp5NotFound
		}

		st.stored = stored
		agent := lc.view(id, st)
		b, _ := json.Marshal(map[string]any{
			"action": action, "outcome": "APPLIED", "tasks": []any{map[string]any{"lever": "A2A_PROXY", "status": "DONE"}},
			"agent": json.RawMessage(agent.Body),
		})

		return Response{Status: http.StatusOK, Body: b}
	}
}

// getSwitch renders the live switch (keys of SB-AG-1 / WP5-R3): GATEWAY
// follows the identity's application, A2A_PROXY the front, PROVIDER is
// never reached (no import); NO_LEVER while nothing applies.
func (lc *wp5Lifecycle) getSwitch(r *http.Request) Response {
	id := wp5AgentID(r)

	lc.ids.mu.Lock()
	identity, bound := lc.ids.bound[id]
	lc.ids.mu.Unlock()

	lc.mu.Lock()
	defer lc.mu.Unlock()

	st := lc.state(id)
	if st.deleted {
		return wp5NotFound
	}

	gateway := map[string]any{"lever": "GATEWAY", "notReached": []any{}, "pulled": false, "reason": "NO_IDENTITY", "stopApplies": false, "subscriptions": []any{}}
	if bound {
		gateway["reason"] = "NO_SUBSCRIPTIONS"
		if app, ok := identity["application"].(map[string]any); ok {
			gateway["applicationId"] = app["id"]
		}
	}

	a2a := map[string]any{"lever": "A2A_PROXY", "pulled": st.fronted && st.stored == "STOPPED", "stopApplies": st.fronted}
	if !st.fronted {
		a2a["reason"] = "NOT_FRONTED"
	}

	state := st.stored
	if !st.fronted {
		state = "NO_LEVER"
	}

	b, _ := json.Marshal(map[string]any{
		"stored": st.stored, "state": state,
		"levers": []any{gateway, a2a, map[string]any{"lever": "PROVIDER", "pulled": false, "reason": "NOT_IMPORTED", "stopApplies": false}},
	})

	return Response{Status: http.StatusOK, Body: b}
}

// wp5CreatedAgent is the id every agent created in the fake gets.
const wp5CreatedAgent = "9a1c7e52-0000-4000-8000-000000000001"

// create stores the request fields of the body over the recorded agent, so
// the read-back reports the sourceId and definition asked for, and answers
// 201 with the agent.
func (lc *wp5Lifecycle) create(r *http.Request) Response {
	body := wp5Body(r)

	lc.mu.Lock()
	defer lc.mu.Unlock()

	st := lc.state(wp5CreatedAgent)
	*st = wp5AgentState{catalog: "REGISTERED", stored: "RUNNING", fronted: st.fronted}

	resp := lc.view(wp5CreatedAgent, st)

	var m map[string]any
	if err := json.Unmarshal(resp.Body, &m); err != nil {
		return resp
	}

	st.request = map[string]any{}

	for _, k := range wp5AgentRequestFields {
		if v, ok := body[k]; ok {
			st.request[k] = v
		} else if v, ok := m[k]; ok {
			st.request[k] = v
		}
	}

	resp = lc.view(wp5CreatedAgent, st)
	resp.Status = http.StatusCreated

	return resp
}

// item answers the generic catalog item route for an agent the fake knows
// (read, created, bound or changed): the agent, kind agent, same id (live,
// K5b.7: agent items share the agent's id). ok is false for any other id.
func (lc *wp5Lifecycle) item(id string) (Response, bool) {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	st, known := lc.agents[id]
	if !known && lc.ids != nil {
		lc.ids.mu.Lock()
		_, known = lc.ids.bound[id]
		lc.ids.mu.Unlock()

		if known {
			st = lc.state(id)
		}
	}

	switch {
	case !known:
		return Response{}, false
	case st.deleted:
		return wp5NotFound, true
	}

	return lc.view(id, st), true
}

// setCard stores the card of the request ({card}) and answers the agent.
func (lc *wp5Lifecycle) setCard(r *http.Request) Response {
	card, _ := wp5Body(r)["card"].(string)

	return lc.withCard(r, card)
}

// removeCard takes the card and its endpoints off the agent.
func (lc *wp5Lifecycle) removeCard(r *http.Request) Response {
	return lc.withCard(r, "")
}

func (lc *wp5Lifecycle) withCard(r *http.Request, card string) Response {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	id := wp5AgentID(r)

	st := lc.state(id)
	if st.deleted {
		return wp5NotFound
	}

	st.card = &card

	return lc.view(id, st)
}

// deleteAgent refuses a bound agent (409 agent.identity.present), then
// forgets the agent (GET → 404).
func (lc *wp5Lifecycle) deleteAgent(r *http.Request) Response {
	if resp := lc.ids.deleteAgent(r); resp.Status != http.StatusNoContent {
		return resp
	}

	lc.mu.Lock()
	defer lc.mu.Unlock()

	st := lc.state(wp5AgentID(r))
	if st.deleted {
		return wp5NotFound
	}

	st.deleted = true

	return Response{Status: http.StatusNoContent}
}
