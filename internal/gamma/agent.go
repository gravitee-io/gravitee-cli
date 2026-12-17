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

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
	"gravitee.io/gctl/internal/secretout"
)

// AgentRequestFields are the keys of an agent update (aim 6.0.0 AgentRequest).
// The server replaces every editable field with the one sent, so an update
// sends back these keys of the current agent merged with the patch.
var AgentRequestFields = []string{
	"sourceId", "entityId", "definition", "metadata", "applicationId", "state",
	"ownerId", "riskClassification", "origin", "sponsorId",
}

// AgentService covers catalog agents: CRUD, the catalog lifecycle, A2A
// cards, the kill switch, lineage, gateway subscriptions and the identity
// binding (owner: wp5-agent). Every method returns redacted JSON.
type AgentService interface {
	ListAgents(opts ListOpts, filter url.Values) (Page, error)
	GetAgent(id string) ([]byte, error)
	CreateAgent(body any) ([]byte, error)
	PrepareAgentUpdate(id string, patch []byte) (*PreparedWrite, error)
	DeleteAgent(id string) error
	PublishAgent(id string) ([]byte, error)
	UnpublishAgent(id string) ([]byte, error)
	RetireAgent(id string) ([]byte, error)

	AgentSwitch(id string) ([]byte, error)
	StopAgent(id string) ([]byte, error)
	StartAgent(id string) ([]byte, error)

	SetAgentCard(id string, body any) ([]byte, error)
	RemoveAgentCard(id string) ([]byte, error)
	FetchAgentCard(body any) ([]byte, error)
	ParseAgentCard(body any) ([]byte, error)

	AgentFilterValues() ([]byte, error)
	AgentLineage(id string, from, to int64) ([]byte, error)
	AgentGatewaySubscriptions(id, proxyType string) ([]byte, error)

	AgentIdentity(id string) ([]byte, error)
	AgentIdentitySuggestion(id string) ([]byte, error)
	LinkAgentIdentity(id string, body any) ([]byte, error)
	UnlinkAgentIdentity(id string) error
	LinkAgentIdentityAM(id string, body any) ([]byte, error)
	// CreateAgentIdentityAM creates the agent's client in Access Management
	// (and its gateway application). The one-time client secret comes back
	// only as the opaque secretout.Secret; the bytes are redacted.
	CreateAgentIdentityAM(id string, body any) ([]byte, secretout.Secret, error)
	AgentAMClients(id string) (Page, error)

	// CommitWrite sends an update prepared by a Prepare…Update method of
	// the agent, catalog or a2a area. An unchanged one sends nothing.
	CommitWrite(p *PreparedWrite) ([]byte, error)
}

func (s *service) agents() *client.PathBuilder {
	return s.aim().Lit("catalog", "agents")
}

// ListAgents implements AgentService.
func (s *service) ListAgents(opts ListOpts, filter url.Values) (Page, error) {
	return s.list(s.agents(), AIMPage{}, opts, filter)
}

// GetAgent implements AgentService.
func (s *service) GetAgent(id string) ([]byte, error) {
	return s.get(s.agents().ID(id).Build())
}

// CreateAgent implements AgentService.
func (s *service) CreateAgent(body any) ([]byte, error) {
	path, err := s.agents().Build()

	return s.post(path, err, body)
}

// PrepareAgentUpdate implements AgentService.
func (s *service) PrepareAgentUpdate(id string, patch []byte) (*PreparedWrite, error) {
	path, err := s.agents().ID(id).Build()
	if err != nil {
		return nil, err
	}

	return s.prepareMergeUpdate(path, patch, AgentRequestFields)
}

// DeleteAgent implements AgentService.
func (s *service) DeleteAgent(id string) error {
	return s.wp5Delete(s.agents().ID(id).Build())
}

// PublishAgent implements AgentService.
func (s *service) PublishAgent(id string) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("_publish").Build()

	return s.post(path, err, nil)
}

// UnpublishAgent implements AgentService.
func (s *service) UnpublishAgent(id string) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("_unpublish").Build()

	return s.post(path, err, nil)
}

// RetireAgent implements AgentService.
func (s *service) RetireAgent(id string) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("_retire").Build()

	return s.post(path, err, nil)
}

// AgentSwitch implements AgentService (a read; GetAgentSwitchUseCase).
func (s *service) AgentSwitch(id string) ([]byte, error) {
	return s.get(s.agents().ID(id).Lit("switch").Build())
}

// StopAgent implements AgentService (the kill switch).
func (s *service) StopAgent(id string) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("_stop").Build()

	return s.post(path, err, nil)
}

// StartAgent implements AgentService.
func (s *service) StartAgent(id string) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("_start").Build()

	return s.post(path, err, nil)
}

// SetAgentCard implements AgentService.
func (s *service) SetAgentCard(id string, body any) ([]byte, error) {
	return s.wp5Put(s.agents().ID(id).Lit("a2aCard").Build())(body)
}

// RemoveAgentCard implements AgentService. The server answers the agent.
func (s *service) RemoveAgentCard(id string) ([]byte, error) {
	if err := s.wp5Delete(s.agents().ID(id).Lit("a2aCard").Build()); err != nil {
		return nil, err
	}

	return s.GetAgent(id)
}

// FetchAgentCard implements AgentService (the control plane fetches the URL).
func (s *service) FetchAgentCard(body any) ([]byte, error) {
	path, err := s.agents().Lit("_fetchCard").Build()

	return s.post(path, err, body)
}

// ParseAgentCard implements AgentService (no network call, no persistence).
func (s *service) ParseAgentCard(body any) ([]byte, error) {
	path, err := s.agents().Lit("_parseCard").Build()

	return s.post(path, err, body)
}

// AgentFilterValues implements AgentService.
func (s *service) AgentFilterValues() ([]byte, error) {
	return s.get(s.agents().Lit("_filterValues").Build())
}

// AgentLineage implements AgentService. from and to are epoch milliseconds
// and both are required by the server.
func (s *service) AgentLineage(id string, from, to int64) ([]byte, error) {
	return s.get(s.agents().ID(id).Lit("lineage").
		Query("from", strconv.FormatInt(from, 10)).Query("to", strconv.FormatInt(to, 10)).Build())
}

// AgentGatewaySubscriptions implements AgentService; proxyType is llm, mcp,
// a2a or empty for every kind.
func (s *service) AgentGatewaySubscriptions(id, proxyType string) ([]byte, error) {
	return s.get(s.agents().ID(id).Lit("gateway-subscriptions").Query("type", proxyType).Build())
}

// AgentIdentity implements AgentService. An agent with no identity answers
// 204: the result is then empty.
func (s *service) AgentIdentity(id string) ([]byte, error) {
	return s.get(s.agents().ID(id).Lit("identity").Build())
}

// AgentIdentitySuggestion implements AgentService (204: nothing to suggest).
func (s *service) AgentIdentitySuggestion(id string) ([]byte, error) {
	return s.get(s.agents().ID(id).Lit("identity", "suggestion").Build())
}

// LinkAgentIdentity implements AgentService.
func (s *service) LinkAgentIdentity(id string, body any) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("identity").Build()

	return s.post(path, err, body)
}

// UnlinkAgentIdentity implements AgentService.
func (s *service) UnlinkAgentIdentity(id string) error {
	return s.wp5Delete(s.agents().ID(id).Lit("identity").Build())
}

// LinkAgentIdentityAM implements AgentService.
func (s *service) LinkAgentIdentityAM(id string, body any) ([]byte, error) {
	path, err := s.agents().ID(id).Lit("identity", "access-management", "_link").Build()

	return s.post(path, err, body)
}

// CreateAgentIdentityAM implements AgentService. The answer
// {identity, clientSecret} carries the secret once (aim 6.0.0); it is
// decoded into a secretout.Secret (registered with the scrubber) and the
// returned bytes are redacted, like AMAgentCreate.
func (s *service) CreateAgentIdentityAM(id string, body any) ([]byte, secretout.Secret, error) {
	path, err := s.agents().ID(id).Lit("identity", "access-management").Build()
	if err != nil {
		return nil, secretout.Secret{}, err
	}

	raw, err := s.client.Post(path, body)
	if err != nil {
		return nil, secretout.Secret{}, err
	}

	var created struct {
		ClientSecret string `json:"clientSecret"`
	}

	secret := secretout.Secret{}
	if json.Unmarshal(raw, &created) == nil && created.ClientSecret != "" {
		secret = secretout.New(created.ClientSecret)
	}

	red, err := redact.JSON(raw)

	return red, secret, err
}

// AgentAMClients implements AgentService (a bare array).
func (s *service) AgentAMClients(id string) (Page, error) {
	return s.list(s.agents().ID(id).Lit("identity", "access-management", "clients"), BareArray{}, ListOpts{All: true}, nil)
}

// --- writes shared by the wp5 areas (agent, catalog, a2a) ---
//
// The names carry the wp5 prefix so that another area's helpers of the same
// purpose never collide with these on the shared service type.

// wp5Put returns a PUT of body to path whose response is redacted.
func (s *service) wp5Put(path string, err error) func(body any) ([]byte, error) {
	return func(body any) ([]byte, error) {
		if err != nil {
			return nil, err
		}

		resp, err := s.client.Put(path, body)
		if err != nil {
			return nil, err
		}

		return redact.JSON(resp)
	}
}

// wp5Delete performs a DELETE.
func (s *service) wp5Delete(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

// PreparedWrite is an update read from the server, merged with a patch and
// ready to send. The merged body is unexported: it is built from the raw
// (unredacted) current object, so that a secret the patch does not touch is
// sent back as stored and never as a mask. It never reaches a printer: only
// Before (redacted), Changed and the redacted digest input are exported.
type PreparedWrite struct {
	path string
	body []byte
	// Before is the redacted current object (the plan's before-state).
	Before []byte
	// Changed is false when the merged request equals the current one: an
	// update then sends nothing (idempotent re-run, zero PUTs).
	Changed bool
}

// RedactedBody is the merged request body, redacted: the input of the plan's
// body digest, never the bytes that are sent.
func (p *PreparedWrite) RedactedBody() []byte {
	red, err := redact.JSON(p.body)
	if err != nil {
		return nil
	}

	return red
}

// MarshalJSON never encodes the merged body.
func (p *PreparedWrite) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"changed": p.Changed})
}

// String never prints the merged body.
func (p *PreparedWrite) String() string {
	return fmt.Sprintf("PreparedWrite{changed:%t}", p.Changed)
}

// CommitWrite implements AgentService: it sends a prepared update and
// returns the redacted response.
// A write that changes nothing sends nothing and returns nil.
func (s *service) CommitWrite(p *PreparedWrite) ([]byte, error) {
	if p == nil || !p.Changed {
		return nil, nil
	}

	return s.wp5Put(p.path, nil)(json.RawMessage(p.body))
}

// prepareMergeUpdate reads path raw, keeps the request fields of the current
// object, merges the patch into them (RFC 7386 JSON merge patch) and reports
// whether anything changed. A patch key outside fields is a usage error: the
// server would ignore it, and silently dropping it would hide a mistake.
func (s *service) prepareMergeUpdate(path string, patch []byte, fields []string) (*PreparedWrite, error) {
	var p map[string]any
	if err := decodeNumber(patch, &p); err != nil || p == nil {
		return nil, clierr.Usage("the update document must be a JSON or YAML object")
	}

	allowed := map[string]bool{}
	for _, f := range fields {
		allowed[f] = true
	}

	var unknown []string

	for k := range p {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}

	if len(unknown) > 0 {
		sort.Strings(unknown)

		return nil, clierr.Usage("the update document sets fields that cannot be updated: %s", clierr.Sanitize(strings.Join(unknown, ", "))).
			WithHint("updatable fields: " + strings.Join(fields, ", "))
	}

	raw, err := s.getUnredacted(path, nil)
	if err != nil {
		return nil, err
	}

	var current map[string]any
	if decodeNumber(raw, &current) != nil {
		return nil, fmt.Errorf("failed to parse the server response")
	}

	request := map[string]any{}

	for _, f := range fields {
		if v, ok := current[f]; ok && v != nil {
			request[f] = v
		}
	}

	merged, _ := mergePatch(cloneJSON(request), p).(map[string]any)

	body, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the update")
	}

	before, err := redact.JSON(raw)
	if err != nil {
		return nil, err
	}

	// A patch that sets a secret is always a change: comparing it with the
	// stored secret would make "unchanged" an equality oracle on that secret
	// (SR-WP5-07).
	changed := setsSecret(p) || !reflect.DeepEqual(request, merged)

	return &PreparedWrite{path: path, body: body, Before: before, Changed: changed}, nil
}

// setsSecret reports whether a decoded JSON value sets a secret-keyed field
// (redact.IsSecretKey) to a non-null value anywhere.
func setsSecret(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if x != nil && redact.IsSecretKey(k) {
				return true
			}

			if setsSecret(x) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if setsSecret(x) {
				return true
			}
		}
	}

	return false
}

func decodeNumber(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	return dec.Decode(v)
}

// cloneJSON deep-copies a decoded JSON value.
func cloneJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = cloneJSON(x)
		}

		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = cloneJSON(x)
		}

		return out
	default:
		return v
	}
}

// mergePatch applies an RFC 7386 JSON merge patch: objects merge key by key,
// null deletes a key, anything else replaces.
func mergePatch(target, patch any) any {
	p, ok := patch.(map[string]any)
	if !ok {
		return patch
	}

	t, ok := target.(map[string]any)
	if !ok {
		t = map[string]any{}
	}

	for k, v := range p {
		if v == nil {
			delete(t, k)

			continue
		}

		t[k] = mergePatch(t[k], v)
	}

	return t
}
