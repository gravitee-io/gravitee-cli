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
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// AMAgentCredentialKinds are the credential sub-resources of an AM agent.
var AMAgentCredentialKinds = []string{"identity", "jwks", "spiffe"}

// AMAgentTypes are the agentType values the server accepts (SB-ID-1).
var AMAgentTypes = []string{"AUTONOMOUS", "HOSTED_DELEGATED", "USER_EMBEDDED"}

// IdentityService covers agent identity: the AIM catalog agent identity
// providers and the AM agents, trust domains, identity providers and CIMD
// reached through AIM ({AIM}/identity/environments/{amEnv}/domains/{domain}).
// Owned by wp1-discovery.
type IdentityService interface {
	// IdentityProviders is GET {AIM}/catalog/agent-identity-providers.
	IdentityProviders(opts ListOpts) (Page, error)
	// IdentityProvider is GET …/agent-identity-providers/{id}.
	IdentityProvider(id string) ([]byte, error)
	// IdentityProviderCreate is POST …/agent-identity-providers {name,issuerUrl}.
	IdentityProviderCreate(body any) ([]byte, error)
	// IdentityProviderUpdate is PUT …/agent-identity-providers/{id}.
	IdentityProviderUpdate(id string, body any) ([]byte, error)
	// IdentityProviderDelete is DELETE …/agent-identity-providers/{id}.
	IdentityProviderDelete(id string) error
	// IdentityAMStatus is GET …/agent-identity-providers/access-management.
	IdentityAMStatus() ([]byte, error)
	// AMAgents is GET …/agents ({items,page,perPage,total}, 0-based).
	AMAgents(amEnv, domain string, opts ListOpts) (Page, error)
	// AMAgent is GET …/agents/{agentId}.
	AMAgent(amEnv, domain, agentID string) ([]byte, error)
	// AMAgentCreate is POST …/agents. The one-time client secret is taken
	// out of the response before it is redacted and returned as a
	// OneTimeSecret, which never prints (07 P1b-6).
	AMAgentCreate(amEnv, domain string, body any) ([]byte, OneTimeSecret, error)
	// AMAgentUpdate is PATCH …/agents/{agentId}.
	AMAgentUpdate(amEnv, domain, agentID string, body any) ([]byte, error)
	// AMAgentDelete is DELETE …/agents/{agentId}.
	AMAgentDelete(amEnv, domain, agentID string) error
	// AMAgentSetCredential is PUT …/agents/{agentId}/{identity|jwks|spiffe}.
	AMAgentSetCredential(amEnv, domain, agentID, kind string, body any) ([]byte, error)
	// AMTrustDomains is GET …/trust-domains (bare array).
	AMTrustDomains(amEnv, domain string) (Page, error)
	// AMTrustDomainCreate is POST …/trust-domains.
	AMTrustDomainCreate(amEnv, domain string, body any) ([]byte, error)
	// AMIdentityProviders is GET …/identity-providers (bare array).
	AMIdentityProviders(amEnv, domain string) (Page, error)
	// AMCimdStatus is GET …/cimd-status.
	AMCimdStatus(amEnv, domain string) ([]byte, error)
	// AMCimdValidate is POST …/cimd/validate (AM fetches the URL).
	AMCimdValidate(amEnv, domain string, body any) ([]byte, error)
}

func (s *service) idps() *client.PathBuilder {
	return s.aim().Lit("catalog", "agent-identity-providers")
}

func (s *service) amDomain(amEnv, domain string) *client.PathBuilder {
	return s.aim().Lit("identity", "environments").ID(amEnv).Lit("domains").ID(domain)
}

// IdentityProviders implements IdentityService.
func (s *service) IdentityProviders(opts ListOpts) (Page, error) {
	return s.list(s.idps(), AIMPage{}, opts, url.Values{})
}

// IdentityProvider implements IdentityService.
func (s *service) IdentityProvider(id string) ([]byte, error) {
	return s.get(s.idps().ID(id).Build())
}

// IdentityProviderCreate implements IdentityService.
func (s *service) IdentityProviderCreate(body any) ([]byte, error) {
	path, err := s.idps().Build()

	return s.post(path, err, body)
}

// IdentityProviderUpdate implements IdentityService.
func (s *service) IdentityProviderUpdate(id string, body any) ([]byte, error) {
	path, err := s.idps().ID(id).Build()

	return s.w1Put(path, err, body)
}

// IdentityProviderDelete implements IdentityService.
func (s *service) IdentityProviderDelete(id string) error {
	return s.w1Delete(s.idps().ID(id).Build())
}

// IdentityAMStatus implements IdentityService.
func (s *service) IdentityAMStatus() ([]byte, error) {
	return s.get(s.idps().Lit("access-management").Build())
}

// AMAgents implements IdentityService.
func (s *service) AMAgents(amEnv, domain string, opts ListOpts) (Page, error) {
	return s.list(s.amDomain(amEnv, domain).Lit("agents"), amItemsPage{}, opts, url.Values{})
}

// AMAgent implements IdentityService.
func (s *service) AMAgent(amEnv, domain, agentID string) ([]byte, error) {
	return s.get(s.amDomain(amEnv, domain).Lit("agents").ID(agentID).Build())
}

// AMAgentCreate implements IdentityService.
func (s *service) AMAgentCreate(amEnv, domain string, body any) ([]byte, OneTimeSecret, error) {
	path, err := s.amDomain(amEnv, domain).Lit("agents").Build()
	if err != nil {
		return nil, OneTimeSecret{}, err
	}

	raw, err := s.client.Post(path, body)
	if err != nil {
		return nil, OneTimeSecret{}, err
	}

	var created struct {
		ClientSecret string `json:"clientSecret"`
	}

	secret := OneTimeSecret{}
	if json.Unmarshal(raw, &created) == nil && created.ClientSecret != "" {
		secret = newOneTimeSecret(created.ClientSecret)
	}

	red, err := redact.JSON(raw)

	return red, secret, err
}

// AMAgentUpdate implements IdentityService.
func (s *service) AMAgentUpdate(amEnv, domain, agentID string, body any) ([]byte, error) {
	path, err := s.amDomain(amEnv, domain).Lit("agents").ID(agentID).Build()

	return s.w1Patch(path, err, body)
}

// AMAgentDelete implements IdentityService.
func (s *service) AMAgentDelete(amEnv, domain, agentID string) error {
	return s.w1Delete(s.amDomain(amEnv, domain).Lit("agents").ID(agentID).Build())
}

// AMAgentSetCredential implements IdentityService.
func (s *service) AMAgentSetCredential(amEnv, domain, agentID, kind string, body any) ([]byte, error) {
	ok := false

	for _, k := range AMAgentCredentialKinds {
		ok = ok || k == kind
	}

	if !ok {
		return nil, fmt.Errorf("unknown credential kind %q", kind)
	}

	path, err := s.amDomain(amEnv, domain).Lit("agents").ID(agentID).Lit(kind).Build()

	return s.w1Put(path, err, body)
}

// AMTrustDomains implements IdentityService.
func (s *service) AMTrustDomains(amEnv, domain string) (Page, error) {
	return s.list(s.amDomain(amEnv, domain).Lit("trust-domains"), BareArray{}, ListOpts{All: true}, url.Values{})
}

// AMTrustDomainCreate implements IdentityService.
func (s *service) AMTrustDomainCreate(amEnv, domain string, body any) ([]byte, error) {
	path, err := s.amDomain(amEnv, domain).Lit("trust-domains").Build()

	return s.post(path, err, body)
}

// AMIdentityProviders implements IdentityService.
func (s *service) AMIdentityProviders(amEnv, domain string) (Page, error) {
	return s.list(s.amDomain(amEnv, domain).Lit("identity-providers"), BareArray{}, ListOpts{All: true}, url.Values{})
}

// AMCimdStatus implements IdentityService.
func (s *service) AMCimdStatus(amEnv, domain string) ([]byte, error) {
	return s.get(s.amDomain(amEnv, domain).Lit("cimd-status").Build())
}

// AMCimdValidate implements IdentityService.
func (s *service) AMCimdValidate(amEnv, domain string, body any) ([]byte, error) {
	path, err := s.amDomain(amEnv, domain).Lit("cimd", "validate").Build()

	return s.post(path, err, body)
}

// amItemsPage is the AIM identity envelope {items,page,perPage,total}. Its
// page is 0-based (SB-ID-1: page=0 is the first page).
type amItemsPage struct{}

// Query implements Adapter.
func (amItemsPage) Query(p, n int) url.Values {
	return url.Values{"page": {strconv.Itoa(max(p-1, 0))}, "perPage": {strconv.Itoa(n)}}
}

// Paged implements Adapter.
func (amItemsPage) Paged() bool { return true }

// Decode implements Adapter.
func (amItemsPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Items   []json.RawMessage `json:"items"`
		Total   int               `json:"total"`
		PerPage int               `json:"perPage"`
	}

	err := decode(body, &env)

	return env.Items, env.Total, env.PerPage, err
}

// OneTimeSecret holds a secret the server returns once (an AM client
// secret). Its value never prints: String, GoString and MarshalJSON return
// "[secret]"; WriteFile is the only way out (07 P1b-6). The value is also
// registered with the known-secrets scrubber (SEC-03).
type OneTimeSecret struct {
	v []byte
}

func newOneTimeSecret(v string) OneTimeSecret {
	redact.RegisterKnown(v)

	return OneTimeSecret{v: []byte(v)}
}

// Empty reports whether no secret was returned.
func (s OneTimeSecret) Empty() bool { return len(s.v) == 0 }

// String implements fmt.Stringer.
func (OneTimeSecret) String() string { return "[secret]" }

// GoString implements fmt.GoStringer.
func (OneTimeSecret) GoString() string { return "[secret]" }

// MarshalJSON implements json.Marshaler.
func (OneTimeSecret) MarshalJSON() ([]byte, error) { return []byte(`"[secret]"`), nil }

// ErrSecretFileExists is returned when the secret file exists and force is off.
var ErrSecretFileExists = errors.New("the secret file already exists")

// ErrSecretFileSymlink is returned when the secret file path is a symlink.
var ErrSecretFileSymlink = errors.New("the secret file path is a symbolic link")

// CheckSecretFile is the pre-flight of WriteFile: it fails the same way for
// a symbolic link, an existing file without force, or a missing directory,
// so a command can refuse before it asks the server for a one-time secret.
func CheckSecretFile(path string, force bool) error {
	clean := filepath.Clean(path)

	if fi, err := os.Lstat(clean); err == nil {
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return ErrSecretFileSymlink
		case !force:
			return ErrSecretFileExists
		case !fi.Mode().IsRegular():
			return errors.New("the secret file path is not a regular file")
		}

		return nil
	}

	dir, err := os.Stat(filepath.Dir(clean))
	if err != nil || !dir.IsDir() {
		return errors.New("the directory of the secret file does not exist")
	}

	return nil
}

// WriteFile writes the secret to a new file with mode 0600. It refuses a
// symbolic link and, unless force is set, an existing file (O_EXCL). With
// force an existing regular file is replaced. It returns the bytes written.
func (s OneTimeSecret) WriteFile(path string, force bool) (int, error) {
	if s.Empty() {
		return 0, errors.New("no secret to write")
	}

	clean := filepath.Clean(path)

	if fi, err := os.Lstat(clean); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return 0, ErrSecretFileSymlink
		}

		if !force {
			return 0, ErrSecretFileExists
		}

		if !fi.Mode().IsRegular() {
			return 0, errors.New("the secret file path is not a regular file")
		}

		if err := os.Remove(clean); err != nil {
			return 0, err
		}
	}

	f, err := os.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user names the output file
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return 0, ErrSecretFileExists
		}

		return 0, err
	}

	n, werr := f.Write(s.v)
	cerr := f.Close()

	if werr != nil {
		return n, werr
	}

	return n, cerr
}
