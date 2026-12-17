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

package identity

import (
	"net"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
)

// agentCosmeticKeys are the AM agent fields whose change neither grants nor
// widens access: an update that changes only these stays write.
var agentCosmeticKeys = map[string]bool{"name": true, "description": true}

// agentPatchKeys are the fields the AIM agent PATCH applies: its request DTO
// (UpdateAgentRequest, aim 6.0.0) holds name and description only, and the
// server answers 200 while it drops every other key, or 400 when no key is
// left (spikes.md WP1-FIX, WP1-R2S3). A change to any other field is refused
// before the PATCH, so a partly applied update cannot happen. Keys that
// keep their current value are allowed (a get, edit, update round trip) and
// are not sent. If the DTO grows, add the key here: agentUpdateTier already
// classifies it.
var agentPatchKeys = map[string]bool{"name": true, "description": true}

// providerUpdateKeys are the fields of AgentIdentityProviderRequest (aim
// 6.0.0), the body of the provider PUT. The server ignores any other key, so
// a change to another field would be reported as unchanged (or as a rename
// only) while it is never applied (spikes.md WP1-R2S4).
var providerUpdateKeys = map[string]bool{"name": true, "issuerUrl": true}

// providerOutputKeys are the server-owned fields of a provider answer
// (AgentIdentityProviderResponse). A get, edit, update round trip carries
// them, and a re-run of the same file holds a stale updatedAt, so they are
// never a requested change: providerChange drops them (id must name the
// provider of the command).
var providerOutputKeys = []string{"agentCount", "createdAt", "updatedAt"}

// agentOutputKeys are the server-owned timestamps of an AM agent answer
// (AgentResponse, aim 6.0.0). updatedAt moves on every PATCH, so a re-run of
// an edited get output would otherwise read as a change the PATCH drops
// (exit 2) instead of unchanged: agentChange drops them (review r2s4).
var agentOutputKeys = []string{"createdAt", "updatedAt"}

// providerChange is the change of a provider update file without the
// server-owned keys; a file whose id names another provider exits 2.
func providerChange(id string, change map[string]any) (map[string]any, error) {
	return outputChange("provider", id, change, providerOutputKeys)
}

// agentChange is the change of an am-agent update file without the
// server-owned keys; a file whose id names another agent exits 2.
func agentChange(id string, change map[string]any) (map[string]any, error) {
	return outputChange("agent", id, change, agentOutputKeys)
}

// outputChange drops id and the server-owned keys of a get output from an
// update file (a get, edit, update round trip and its re-run carry them). A
// file whose id is not the object of the command exits 2.
func outputChange(what, id string, change map[string]any, owned []string) (map[string]any, error) {
	if v, ok := change["id"]; ok {
		if s, _ := v.(string); s != id {
			return nil, clierr.Usage("the file's id is not the %s of the command; nothing was changed", what).
				WithHint("remove id from the file, or pass the file to the update of that " + what)
		}
	}

	out := make(map[string]any, len(change))

	for k, v := range change {
		if k != "id" && !slices.Contains(owned, k) {
			out[k] = v
		}
	}

	return out, nil
}

// droppedAgentChanges lists, sorted, the keys of change whose value differs
// from the agent's and that the AIM PATCH would drop.
func droppedAgentChanges(cur, change map[string]any) []string {
	return droppedChanges(cur, change, agentPatchKeys)
}

// droppedChanges lists, sorted and sanitised, the keys of change outside
// applied whose value differs from cur's: changes the server would drop.
// Keys that keep their current value (an edited get output) are not listed.
func droppedChanges(cur, change map[string]any, applied map[string]bool) []string {
	var keys []string

	for k, v := range change {
		if !applied[k] && !reflect.DeepEqual(norm(cur[k]), norm(v)) {
			keys = append(keys, clierr.Sanitize(k))
		}
	}

	sort.Strings(keys)

	return keys
}

// agentPatchBody is the part of change the AIM PATCH applies.
func agentPatchBody(change map[string]any) map[string]any {
	body := map[string]any{}

	for k, v := range change {
		if agentPatchKeys[k] {
			body[k] = v
		}
	}

	return body
}

// droppedProviderFieldsUsage is the refusal of a provider update that
// changes a field the PUT does not carry.
func droppedProviderFieldsUsage(keys []string) *clierr.Error {
	return clierr.Usage("the AIM provider update applies only name and issuerUrl; it would drop the change to %s; nothing was changed",
		strings.Join(keys, ", ")).
		WithHint("an agent identity provider has no other writable field: create another provider instead")
}

func droppedAgentFieldsUsage(keys []string) *clierr.Error {
	return clierr.Usage("the AIM agent update applies only name and description; it would drop the change to %s",
		strings.Join(keys, ", ")).
		WithHint("change the agent's credential with 'gctl ai identity am-agent set-credential'; " +
			"change other agent settings in the AM console")
}

// agentUpdateTier is the runtime tier of an am-agent update (07 T3/T6/T7):
// write when every changed field is cosmetic (name, description) or the
// agent is being disabled (a containment); dangerous when the change
// re-enables the agent (reverses a containment) or touches anything else
// (redirectUris, grant types, scopes, token exchange, identity providers,
// settings: how the agent authenticates and what it may access). Unknown
// fields count as dangerous. The notes name the escalating fields only,
// never a value.
func agentUpdateTier(cur, change map[string]any) (string, []string) {
	keys := make([]string, 0, len(change))
	for k := range change {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	var notes []string

	for _, k := range keys {
		if reflect.DeepEqual(norm(cur[k]), norm(change[k])) {
			continue
		}

		switch {
		case agentCosmeticKeys[k]:
		case k == "enabled" && change[k] == false:
		case k == "enabled":
			notes = append(notes, "escalated to dangerous: enabled re-enables a disabled agent (reverses a containment)")
		default:
			notes = append(notes, "escalated to dangerous: "+clierr.Sanitize(k)+
				" changes how the agent authenticates or what it may access")
		}
	}

	if len(notes) > 0 {
		return cmdmeta.TierDangerous, notes
	}

	return cmdmeta.TierWrite, nil
}

// validIssuer reports whether s is an acceptable issuer URL for an agent
// identity provider: https with a host, or http only for a loopback host
// (a local test issuer).
func validIssuer(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" {
		return false
	}

	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		if strings.EqualFold(h, "localhost") {
			return true
		}

		ip := net.ParseIP(h)

		return ip != nil && ip.IsLoopback()
	}

	return false
}

// checkIssuerChange validates an issuerUrl the update file sets (exit 2).
func checkIssuerChange(change map[string]any) error {
	v, ok := change["issuerUrl"]
	if !ok {
		return nil
	}

	if iss, _ := v.(string); !validIssuer(iss) {
		return issuerUsage()
	}

	return nil
}

// providerUpdateTier is the runtime tier of a provider update: a new issuer
// URL replaces the trust anchor of the provider's agents (T4) and is
// dangerous; a rename stays write.
func providerUpdateTier(cur, change map[string]any) (string, []string) {
	iss, ok := change["issuerUrl"].(string)
	if !ok || iss == fieldString(cur, "issuerUrl") {
		return cmdmeta.TierWrite, nil
	}

	return cmdmeta.TierDangerous, []string{"escalated to dangerous: a new issuer URL replaces the trust anchor; " +
		"tokens from the new issuer are recognised as this provider's agent identities"}
}

func fieldString(m map[string]any, k string) string {
	s, _ := m[k].(string)

	return s
}

func issuerUsage() *clierr.Error {
	return clierr.Usage("the issuer URL must be an https URL (http only for a loopback host), without userinfo")
}
