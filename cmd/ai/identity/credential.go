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
	"reflect"
	"slices"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
)

// credentialKeys are the request DTOs of PUT …/agents/{id}/{kind} (aim 6.0.0:
// SetIdentityRequest, SetJwksRequest, SetSpiffeRequest). The server ignores
// an unknown key, and "enabled" is a primitive boolean there: a body without
// it DISABLES the credential. So the client refuses unknown keys and needs an
// explicit enabled for jwks and spiffe (exit 2).
var credentialKeys = map[string][]string{
	"identity": {"idpId"},
	"jwks":     {"enabled", "jwks", "jwksUri"},
	"spiffe":   {"enabled", "trustDomain", "subject", "subjectMatchMode"},
}

// privateKeyJWT is the token endpoint auth method AM sets on an agent whose
// JWKS credential is enabled (spikes.md WP1-C3); disabling it restores the
// client secret.
const privateKeyJWT = "private_key_jwt"

// checkCredentialBody validates the -f body of set-credential against its
// kind's DTO.
func checkCredentialBody(kind string, body map[string]any) error {
	allowed := credentialKeys[kind]

	for k := range body {
		if !slices.Contains(allowed, k) {
			return clierr.Usage("the %s credential has an unknown key %q: the server would ignore it", kind, clierr.Sanitize(k)).
				WithHint("allowed keys: " + strings.Join(allowed, ", "))
		}
	}

	if kind == "identity" {
		if v, has := body["idpId"]; has {
			if _, isStr := v.(string); !isStr {
				return clierr.Usage("idpId must be a string (an id from 'gctl ai identity idp list'); {} unlinks")
			}
		}

		return nil
	}

	enabled, isBool := body["enabled"].(bool)
	if !isBool {
		return clierr.Usage("the %s credential needs \"enabled\": true or false (without it the server disables the credential)", kind)
	}

	if enabled && kind == "jwks" && body["jwks"] == nil && strings.TrimSpace(str(body["jwksUri"])) == "" {
		return clierr.Usage("an enabled jwks credential needs jwksUri or jwks")
	}

	// The agent's JWKS holds the keys AM trusts to verify its assertions:
	// public keys only. A private member (d, p, q, dp, dq, qi, k) would
	// upload the agent's signing key to the server (SR-WP1C-03).
	if kind == "jwks" {
		if p := aileaf.JWKPrivateMemberPath(body["jwks"]); p != "" {
			return clierr.Usage("the jwks credential holds a private key member at jwks.%s: a JWKS credential takes public keys only; nothing was sent", p).
				WithHint("export the public JWK set (kty, kid, use, alg, n, e, x, y, crv) without d, p, q, dp, dq, qi or k")
		}
	}

	if enabled && kind == "spiffe" && (str(body["trustDomain"]) == "" || str(body["subject"]) == "") {
		return clierr.Usage("an enabled spiffe credential needs trustDomain and subject")
	}

	return nil
}

func str(v any) string {
	s, _ := v.(string)

	return s
}

// credentialHolds reports whether the agent (decoded GET) already holds the
// credential the body asks for, so a second identical run sends no PUT and a
// read-back can be checked. A value that reads back masked is never
// considered equal (the PUT is sent, and the read-back accepts it).
func credentialHolds(agent map[string]any, kind string, body map[string]any) bool {
	settings, _ := agent["settings"].(map[string]any)
	oauth, _ := settings["oauth"].(map[string]any)

	switch kind {
	case "identity":
		want := []string{}
		if id := str(body["idpId"]); id != "" {
			want = append(want, id)
		}

		return slices.Equal(linkedIDPs(agent), want)
	case "jwks":
		enabled, _ := body["enabled"].(bool)
		if !enabled {
			return str(oauth["tokenEndpointAuthMethod"]) != privateKeyJWT && oauth["jwksUri"] == nil && oauth["jwks"] == nil
		}

		if str(oauth["tokenEndpointAuthMethod"]) != privateKeyJWT {
			return false
		}

		return sameOrBothUnset(oauth, body, "jwksUri") && sameOrBothUnset(oauth, body, "jwks")
	default: // spiffe
		spiffe, _ := settings["spiffe"].(map[string]any)

		return spiffeHolds(spiffe, body)
	}
}

// spiffeHolds compares every field of SetSpiffeRequest (SR-WP1C-04).
func spiffeHolds(spiffe, body map[string]any) bool {
	if enabled, _ := body["enabled"].(bool); !enabled {
		return len(spiffe) == 0
	}

	if len(spiffe) == 0 {
		return false
	}

	for _, k := range []string{"trustDomain", "subject", "subjectMatchMode"} {
		want, asked := body[k]
		if !asked && k == "subjectMatchMode" {
			want = spiffeDefaultMatchMode
		}

		if !sameValue(spiffe[k], want) {
			return false
		}
	}

	return true
}

// spiffeDefaultMatchMode is what AIM stores for a spiffe credential whose
// body omits subjectMatchMode (live, 4.14.3: the raw agent then holds
// subjectMatchMode EXACT, W1b.9).
const spiffeDefaultMatchMode = "EXACT"

// sameOrBothUnset compares every field of the kind's DTO (SR-WP1C-04): the
// agent holds the value the body sets, or, when the body omits k, the agent
// holds none. A field the agent holds and the body omits counts as a change
// (the server's handling of it is not proven), so the PUT is sent.
func sameOrBothUnset(cur, body map[string]any, k string) bool {
	v, asked := body[k]
	if !asked {
		return isUnset(cur[k])
	}

	return sameValue(cur[k], v)
}

func isUnset(v any) bool {
	return v == nil || v == ""
}

func sameValue(a, b any) bool {
	if aileaf.MaskedPath(a) != "" {
		return false
	}

	return reflect.DeepEqual(norm(a), norm(b))
}

// linkedIDPs are the identity provider ids linked to the agent, sorted.
func linkedIDPs(agent map[string]any) []string {
	items, _ := agent["identityProviders"].([]any)

	out := []string{}

	for _, it := range items {
		if m, ok := it.(map[string]any); ok && str(m["identity"]) != "" {
			out = append(out, str(m["identity"]))
		}
	}

	sort.Strings(out)

	return out
}

// credentialReadBackOK is credentialHolds for the read-back, except that a
// value that reads back masked is accepted (redaction hides it; the PUT
// answer was 2xx).
func credentialReadBackOK(agent map[string]any, kind string, body map[string]any) bool {
	if credentialHolds(agent, kind, body) {
		return true
	}

	if kind != "jwks" {
		return false
	}

	settings, _ := agent["settings"].(map[string]any)
	oauth, _ := settings["oauth"].(map[string]any)

	if enabled, _ := body["enabled"].(bool); !enabled || str(oauth["tokenEndpointAuthMethod"]) != privateKeyJWT {
		return false
	}

	for _, k := range []string{"jwksUri", "jwks"} {
		if v, asked := body[k]; asked && !sameValue(oauth[k], v) && aileaf.MaskedPath(oauth[k]) == "" {
			return false
		}
	}

	return true
}

// trustDomainKeys are the fields of CreateTrustDomainRequest (aim 6.0.0),
// both @NotBlank.
var trustDomainKeys = []string{"name", "jwksUrl"}

// checkTrustDomainBody refuses unknown keys and a JWKS URL that is not an
// acceptable trust anchor (the issuer rule of agent identity providers).
func checkTrustDomainBody(body map[string]any) error {
	for k := range body {
		if !slices.Contains(trustDomainKeys, k) {
			return clierr.Usage("the trust domain has an unknown key %q: the server would ignore it", clierr.Sanitize(k)).
				WithHint("allowed keys: " + strings.Join(trustDomainKeys, ", "))
		}
	}

	if !validIssuer(str(body["jwksUrl"])) {
		return clierr.Usage("jwksUrl is required and must be an https URL (http only for a loopback host), without userinfo")
	}

	return nil
}
