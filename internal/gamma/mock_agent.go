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
	"net/url"

	"gravitee.io/gctl/internal/secretout"
)

// MockAgent is the test double for AgentService (owner: wp5-agent). An unset func field
// makes the method fail with errNotMocked.
type MockAgent struct {
	ListAgentsFunc                func(opts ListOpts, filter url.Values) (Page, error)
	GetAgentFunc                  func(id string) ([]byte, error)
	CreateAgentFunc               func(body any) ([]byte, error)
	PrepareAgentUpdateFunc        func(id string, patch []byte) (*PreparedWrite, error)
	DeleteAgentFunc               func(id string) error
	PublishAgentFunc              func(id string) ([]byte, error)
	UnpublishAgentFunc            func(id string) ([]byte, error)
	RetireAgentFunc               func(id string) ([]byte, error)
	AgentSwitchFunc               func(id string) ([]byte, error)
	StopAgentFunc                 func(id string) ([]byte, error)
	StartAgentFunc                func(id string) ([]byte, error)
	SetAgentCardFunc              func(id string, body any) ([]byte, error)
	RemoveAgentCardFunc           func(id string) ([]byte, error)
	FetchAgentCardFunc            func(body any) ([]byte, error)
	ParseAgentCardFunc            func(body any) ([]byte, error)
	AgentFilterValuesFunc         func() ([]byte, error)
	AgentLineageFunc              func(id string, from, to int64) ([]byte, error)
	AgentGatewaySubscriptionsFunc func(id, proxyType string) ([]byte, error)
	AgentIdentityFunc             func(id string) ([]byte, error)
	AgentIdentitySuggestionFunc   func(id string) ([]byte, error)
	LinkAgentIdentityFunc         func(id string, body any) ([]byte, error)
	UnlinkAgentIdentityFunc       func(id string) error
	LinkAgentIdentityAMFunc       func(id string, body any) ([]byte, error)
	CreateAgentIdentityAMFunc     func(id string, body any) ([]byte, secretout.Secret, error)
	AgentAMClientsFunc            func(id string) (Page, error)
	CommitWriteFunc               func(p *PreparedWrite) ([]byte, error)
}

// ListAgents implements AgentService.
func (m *MockAgent) ListAgents(opts ListOpts, filter url.Values) (Page, error) {
	if m.ListAgentsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAgentsFunc(opts, filter)
}

// GetAgent implements AgentService.
func (m *MockAgent) GetAgent(id string) ([]byte, error) {
	if m.GetAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAgentFunc(id)
}

// CreateAgent implements AgentService.
func (m *MockAgent) CreateAgent(body any) ([]byte, error) {
	if m.CreateAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateAgentFunc(body)
}

// PrepareAgentUpdate implements AgentService.
func (m *MockAgent) PrepareAgentUpdate(id string, patch []byte) (*PreparedWrite, error) {
	if m.PrepareAgentUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.PrepareAgentUpdateFunc(id, patch)
}

// DeleteAgent implements AgentService.
func (m *MockAgent) DeleteAgent(id string) error {
	if m.DeleteAgentFunc == nil {
		return errNotMocked
	}

	return m.DeleteAgentFunc(id)
}

// PublishAgent implements AgentService.
func (m *MockAgent) PublishAgent(id string) ([]byte, error) {
	if m.PublishAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.PublishAgentFunc(id)
}

// UnpublishAgent implements AgentService.
func (m *MockAgent) UnpublishAgent(id string) ([]byte, error) {
	if m.UnpublishAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.UnpublishAgentFunc(id)
}

// RetireAgent implements AgentService.
func (m *MockAgent) RetireAgent(id string) ([]byte, error) {
	if m.RetireAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.RetireAgentFunc(id)
}

// AgentSwitch implements AgentService.
func (m *MockAgent) AgentSwitch(id string) ([]byte, error) {
	if m.AgentSwitchFunc == nil {
		return nil, errNotMocked
	}

	return m.AgentSwitchFunc(id)
}

// StopAgent implements AgentService.
func (m *MockAgent) StopAgent(id string) ([]byte, error) {
	if m.StopAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.StopAgentFunc(id)
}

// StartAgent implements AgentService.
func (m *MockAgent) StartAgent(id string) ([]byte, error) {
	if m.StartAgentFunc == nil {
		return nil, errNotMocked
	}

	return m.StartAgentFunc(id)
}

// SetAgentCard implements AgentService.
func (m *MockAgent) SetAgentCard(id string, body any) ([]byte, error) {
	if m.SetAgentCardFunc == nil {
		return nil, errNotMocked
	}

	return m.SetAgentCardFunc(id, body)
}

// RemoveAgentCard implements AgentService.
func (m *MockAgent) RemoveAgentCard(id string) ([]byte, error) {
	if m.RemoveAgentCardFunc == nil {
		return nil, errNotMocked
	}

	return m.RemoveAgentCardFunc(id)
}

// FetchAgentCard implements AgentService.
func (m *MockAgent) FetchAgentCard(body any) ([]byte, error) {
	if m.FetchAgentCardFunc == nil {
		return nil, errNotMocked
	}

	return m.FetchAgentCardFunc(body)
}

// ParseAgentCard implements AgentService.
func (m *MockAgent) ParseAgentCard(body any) ([]byte, error) {
	if m.ParseAgentCardFunc == nil {
		return nil, errNotMocked
	}

	return m.ParseAgentCardFunc(body)
}

// AgentFilterValues implements AgentService.
func (m *MockAgent) AgentFilterValues() ([]byte, error) {
	if m.AgentFilterValuesFunc == nil {
		return nil, errNotMocked
	}

	return m.AgentFilterValuesFunc()
}

// AgentLineage implements AgentService.
func (m *MockAgent) AgentLineage(id string, from, to int64) ([]byte, error) {
	if m.AgentLineageFunc == nil {
		return nil, errNotMocked
	}

	return m.AgentLineageFunc(id, from, to)
}

// AgentGatewaySubscriptions implements AgentService.
func (m *MockAgent) AgentGatewaySubscriptions(id, proxyType string) ([]byte, error) {
	if m.AgentGatewaySubscriptionsFunc == nil {
		return nil, errNotMocked
	}

	return m.AgentGatewaySubscriptionsFunc(id, proxyType)
}

// AgentIdentity implements AgentService.
func (m *MockAgent) AgentIdentity(id string) ([]byte, error) {
	if m.AgentIdentityFunc == nil {
		return nil, errNotMocked
	}

	return m.AgentIdentityFunc(id)
}

// AgentIdentitySuggestion implements AgentService.
func (m *MockAgent) AgentIdentitySuggestion(id string) ([]byte, error) {
	if m.AgentIdentitySuggestionFunc == nil {
		return nil, errNotMocked
	}

	return m.AgentIdentitySuggestionFunc(id)
}

// LinkAgentIdentity implements AgentService.
func (m *MockAgent) LinkAgentIdentity(id string, body any) ([]byte, error) {
	if m.LinkAgentIdentityFunc == nil {
		return nil, errNotMocked
	}

	return m.LinkAgentIdentityFunc(id, body)
}

// UnlinkAgentIdentity implements AgentService.
func (m *MockAgent) UnlinkAgentIdentity(id string) error {
	if m.UnlinkAgentIdentityFunc == nil {
		return errNotMocked
	}

	return m.UnlinkAgentIdentityFunc(id)
}

// LinkAgentIdentityAM implements AgentService.
func (m *MockAgent) LinkAgentIdentityAM(id string, body any) ([]byte, error) {
	if m.LinkAgentIdentityAMFunc == nil {
		return nil, errNotMocked
	}

	return m.LinkAgentIdentityAMFunc(id, body)
}

// CreateAgentIdentityAM implements AgentService.
func (m *MockAgent) CreateAgentIdentityAM(id string, body any) ([]byte, secretout.Secret, error) {
	if m.CreateAgentIdentityAMFunc == nil {
		return nil, secretout.Secret{}, errNotMocked
	}

	return m.CreateAgentIdentityAMFunc(id, body)
}

// AgentAMClients implements AgentService.
func (m *MockAgent) AgentAMClients(id string) (Page, error) {
	if m.AgentAMClientsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.AgentAMClientsFunc(id)
}

// CommitWrite implements AgentService.
func (m *MockAgent) CommitWrite(p *PreparedWrite) ([]byte, error) {
	if m.CommitWriteFunc == nil {
		return nil, errNotMocked
	}

	return m.CommitWriteFunc(p)
}
