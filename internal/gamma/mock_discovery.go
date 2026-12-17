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

import "errors"

var errNotMocked = errors.New("gamma mock: method not mocked")

// MockDiscovery is the test double for DiscoveryService.
type MockDiscovery struct {
	ModulesFunc       func() ([]byte, error)
	SettingsFunc      func() ([]byte, error)
	CurrentUserFunc   func() ([]byte, error)
	CapabilitiesFunc  func() (*Capabilities, error)
	CheckRequiresFunc func(reqs []string) error
}

// Modules implements DiscoveryService.
func (m *MockDiscovery) Modules() ([]byte, error) {
	if m.ModulesFunc == nil {
		return nil, errNotMocked
	}

	return m.ModulesFunc()
}

// Settings implements DiscoveryService.
func (m *MockDiscovery) Settings() ([]byte, error) {
	if m.SettingsFunc == nil {
		return nil, errNotMocked
	}

	return m.SettingsFunc()
}

// CurrentUser implements DiscoveryService.
func (m *MockDiscovery) CurrentUser() ([]byte, error) {
	if m.CurrentUserFunc == nil {
		return nil, errNotMocked
	}

	return m.CurrentUserFunc()
}

// Capabilities implements DiscoveryService.
func (m *MockDiscovery) Capabilities() (*Capabilities, error) {
	if m.CapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.CapabilitiesFunc()
}

// CheckRequires implements DiscoveryService; unset means every gate passes.
func (m *MockDiscovery) CheckRequires(reqs []string) error {
	if m.CheckRequiresFunc == nil {
		return nil
	}

	return m.CheckRequiresFunc(reqs)
}
