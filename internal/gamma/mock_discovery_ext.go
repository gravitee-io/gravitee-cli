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

// MockDiscoveryExt is the test double for DiscoveryExt. Embed it next to MockService in a test service that ExtOf must see.
type MockDiscoveryExt struct {
	ObservabilityCapabilitiesFunc func() ([]byte, error)
	DoctorPDPsFunc                func() ([]byte, error)
	DoctorPoliciesFunc            func() (Page, error)
	DoctorGroupsFunc              func() (Page, error)
	DoctorUsersSyncFunc           func() ([]byte, error)
	DoctorMCPProxyFunc            func(id string) ([]byte, error)
	DoctorLLMProxiesFunc          func() (Page, error)
	DoctorGatewayInstancesFunc    func() ([]byte, error)
	DoctorPublishEventsFunc       func(from, to int64, page int) ([]byte, error)
	DoctorGatewayInstanceFunc     func(event string) ([]byte, error)
}

// ObservabilityCapabilities implements DiscoveryExt.
func (m *MockDiscoveryExt) ObservabilityCapabilities() ([]byte, error) {
	if m.ObservabilityCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.ObservabilityCapabilitiesFunc()
}

// DoctorPDPs implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorPDPs() ([]byte, error) {
	if m.DoctorPDPsFunc == nil {
		return nil, errNotMocked
	}

	return m.DoctorPDPsFunc()
}

// DoctorGroups implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorGroups() (Page, error) {
	if m.DoctorGroupsFunc == nil {
		return Page{}, nil
	}

	return m.DoctorGroupsFunc()
}

// DoctorPolicies implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorPolicies() (Page, error) {
	if m.DoctorPoliciesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.DoctorPoliciesFunc()
}

// DoctorUsersSync implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorUsersSync() ([]byte, error) {
	if m.DoctorUsersSyncFunc == nil {
		return nil, errNotMocked
	}

	return m.DoctorUsersSyncFunc()
}

// DoctorMCPProxy implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorMCPProxy(id string) ([]byte, error) {
	if m.DoctorMCPProxyFunc == nil {
		return nil, errNotMocked
	}

	return m.DoctorMCPProxyFunc(id)
}

// DoctorLLMProxies implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorLLMProxies() (Page, error) {
	if m.DoctorLLMProxiesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.DoctorLLMProxiesFunc()
}

var _ DiscoveryExt = (*MockDiscoveryExt)(nil)

// DoctorGatewayInstances implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorGatewayInstances() ([]byte, error) {
	if m.DoctorGatewayInstancesFunc == nil {
		return nil, errNotMocked
	}

	return m.DoctorGatewayInstancesFunc()
}

// DoctorPublishEvents implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorPublishEvents(from, to int64, page int) ([]byte, error) {
	if m.DoctorPublishEventsFunc == nil {
		return nil, errNotMocked
	}

	return m.DoctorPublishEventsFunc(from, to, page)
}

// DoctorGatewayInstance implements DiscoveryExt.
func (m *MockDiscoveryExt) DoctorGatewayInstance(event string) ([]byte, error) {
	if m.DoctorGatewayInstanceFunc == nil {
		return nil, errNotMocked
	}

	return m.DoctorGatewayInstanceFunc(event)
}
