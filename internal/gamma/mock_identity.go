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

// MockIdentity is the test double for IdentityService. An unset func field fails with errNotMocked.
type MockIdentity struct {
	IdentityProvidersFunc      func(opts ListOpts) (Page, error)
	IdentityProviderFunc       func(id string) ([]byte, error)
	IdentityProviderCreateFunc func(body any) ([]byte, error)
	IdentityProviderUpdateFunc func(id string, body any) ([]byte, error)
	IdentityProviderDeleteFunc func(id string) error
	IdentityAMStatusFunc       func() ([]byte, error)
	AMAgentsFunc               func(amEnv, domain string, opts ListOpts) (Page, error)
	AMAgentFunc                func(amEnv, domain, agentID string) ([]byte, error)
	AMAgentCreateFunc          func(amEnv, domain string, body any) ([]byte, OneTimeSecret, error)
	AMAgentUpdateFunc          func(amEnv, domain, agentID string, body any) ([]byte, error)
	AMAgentDeleteFunc          func(amEnv, domain, agentID string) error
	AMAgentSetCredentialFunc   func(amEnv, domain, agentID, kind string, body any) ([]byte, error)
	AMTrustDomainsFunc         func(amEnv, domain string) (Page, error)
	AMTrustDomainCreateFunc    func(amEnv, domain string, body any) ([]byte, error)
	AMIdentityProvidersFunc    func(amEnv, domain string) (Page, error)
	AMCimdStatusFunc           func(amEnv, domain string) ([]byte, error)
	AMCimdValidateFunc         func(amEnv, domain string, body any) ([]byte, error)
}

// IdentityProviders implements IdentityService.
func (m *MockIdentity) IdentityProviders(opts ListOpts) (Page, error) {
	if m.IdentityProvidersFunc == nil {
		return Page{}, errNotMocked
	}

	return m.IdentityProvidersFunc(opts)
}

// IdentityProvider implements IdentityService.
func (m *MockIdentity) IdentityProvider(id string) ([]byte, error) {
	if m.IdentityProviderFunc == nil {
		return nil, errNotMocked
	}

	return m.IdentityProviderFunc(id)
}

// IdentityProviderCreate implements IdentityService.
func (m *MockIdentity) IdentityProviderCreate(body any) ([]byte, error) {
	if m.IdentityProviderCreateFunc == nil {
		return nil, errNotMocked
	}

	return m.IdentityProviderCreateFunc(body)
}

// IdentityProviderUpdate implements IdentityService.
func (m *MockIdentity) IdentityProviderUpdate(id string, body any) ([]byte, error) {
	if m.IdentityProviderUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.IdentityProviderUpdateFunc(id, body)
}

// IdentityProviderDelete implements IdentityService.
func (m *MockIdentity) IdentityProviderDelete(id string) error {
	if m.IdentityProviderDeleteFunc == nil {
		return errNotMocked
	}

	return m.IdentityProviderDeleteFunc(id)
}

// IdentityAMStatus implements IdentityService.
func (m *MockIdentity) IdentityAMStatus() ([]byte, error) {
	if m.IdentityAMStatusFunc == nil {
		return nil, errNotMocked
	}

	return m.IdentityAMStatusFunc()
}

// AMAgents implements IdentityService.
func (m *MockIdentity) AMAgents(amEnv, domain string, opts ListOpts) (Page, error) {
	if m.AMAgentsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AMAgentsFunc(amEnv, domain, opts)
}

// AMAgent implements IdentityService.
func (m *MockIdentity) AMAgent(amEnv, domain, agentID string) ([]byte, error) {
	if m.AMAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.AMAgentFunc(amEnv, domain, agentID)
}

// AMAgentCreate implements IdentityService.
func (m *MockIdentity) AMAgentCreate(amEnv, domain string, body any) ([]byte, OneTimeSecret, error) {
	if m.AMAgentCreateFunc == nil {
		return nil, OneTimeSecret{}, errNotMocked
	}

	return m.AMAgentCreateFunc(amEnv, domain, body)
}

// AMAgentUpdate implements IdentityService.
func (m *MockIdentity) AMAgentUpdate(amEnv, domain, agentID string, body any) ([]byte, error) {
	if m.AMAgentUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.AMAgentUpdateFunc(amEnv, domain, agentID, body)
}

// AMAgentDelete implements IdentityService.
func (m *MockIdentity) AMAgentDelete(amEnv, domain, agentID string) error {
	if m.AMAgentDeleteFunc == nil {
		return errNotMocked
	}

	return m.AMAgentDeleteFunc(amEnv, domain, agentID)
}

// AMAgentSetCredential implements IdentityService.
func (m *MockIdentity) AMAgentSetCredential(amEnv, domain, agentID, kind string, body any) ([]byte, error) {
	if m.AMAgentSetCredentialFunc == nil {
		return nil, errNotMocked
	}

	return m.AMAgentSetCredentialFunc(amEnv, domain, agentID, kind, body)
}

// AMTrustDomains implements IdentityService.
func (m *MockIdentity) AMTrustDomains(amEnv, domain string) (Page, error) {
	if m.AMTrustDomainsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AMTrustDomainsFunc(amEnv, domain)
}

// AMTrustDomainCreate implements IdentityService.
func (m *MockIdentity) AMTrustDomainCreate(amEnv, domain string, body any) ([]byte, error) {
	if m.AMTrustDomainCreateFunc == nil {
		return nil, errNotMocked
	}

	return m.AMTrustDomainCreateFunc(amEnv, domain, body)
}

// AMIdentityProviders implements IdentityService.
func (m *MockIdentity) AMIdentityProviders(amEnv, domain string) (Page, error) {
	if m.AMIdentityProvidersFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AMIdentityProvidersFunc(amEnv, domain)
}

// AMCimdStatus implements IdentityService.
func (m *MockIdentity) AMCimdStatus(amEnv, domain string) ([]byte, error) {
	if m.AMCimdStatusFunc == nil {
		return nil, errNotMocked
	}

	return m.AMCimdStatusFunc(amEnv, domain)
}

// AMCimdValidate implements IdentityService.
func (m *MockIdentity) AMCimdValidate(amEnv, domain string, body any) ([]byte, error) {
	if m.AMCimdValidateFunc == nil {
		return nil, errNotMocked
	}

	return m.AMCimdValidateFunc(amEnv, domain, body)
}
