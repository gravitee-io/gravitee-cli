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

// MockPlatform is the test double for PlatformService. An unset func field fails with errNotMocked.
type MockPlatform struct {
	PlatformAMConfigFunc            func() ([]byte, error)
	PlatformSetAMConfigFunc         func(body any) ([]byte, error)
	PlatformTestAMConfigFunc        func(body any) ([]byte, error)
	PlatformAMEnvironmentsFunc      func() (Page, error)
	PlatformAMDomainsFunc           func(amEnvID string) (Page, error)
	PlatformAMDomainFunc            func(amEnvID, domainID string) ([]byte, error)
	PlatformAMDomainEntrypointsFunc func(amEnvID, domainID string) (Page, error)
}

// PlatformAMConfig implements PlatformService.
func (m *MockPlatform) PlatformAMConfig() ([]byte, error) {
	if m.PlatformAMConfigFunc == nil {
		return nil, errNotMocked
	}

	return m.PlatformAMConfigFunc()
}

// PlatformSetAMConfig implements PlatformService.
func (m *MockPlatform) PlatformSetAMConfig(body any) ([]byte, error) {
	if m.PlatformSetAMConfigFunc == nil {
		return nil, errNotMocked
	}

	return m.PlatformSetAMConfigFunc(body)
}

// PlatformTestAMConfig implements PlatformService.
func (m *MockPlatform) PlatformTestAMConfig(body any) ([]byte, error) {
	if m.PlatformTestAMConfigFunc == nil {
		return nil, errNotMocked
	}

	return m.PlatformTestAMConfigFunc(body)
}

// PlatformAMEnvironments implements PlatformService.
func (m *MockPlatform) PlatformAMEnvironments() (Page, error) {
	if m.PlatformAMEnvironmentsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.PlatformAMEnvironmentsFunc()
}

// PlatformAMDomains implements PlatformService.
func (m *MockPlatform) PlatformAMDomains(amEnvID string) (Page, error) {
	if m.PlatformAMDomainsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.PlatformAMDomainsFunc(amEnvID)
}

// PlatformAMDomain implements PlatformService.
func (m *MockPlatform) PlatformAMDomain(amEnvID, domainID string) ([]byte, error) {
	if m.PlatformAMDomainFunc == nil {
		return nil, errNotMocked
	}

	return m.PlatformAMDomainFunc(amEnvID, domainID)
}

// PlatformAMDomainEntrypoints implements PlatformService.
func (m *MockPlatform) PlatformAMDomainEntrypoints(amEnvID, domainID string) (Page, error) {
	if m.PlatformAMDomainEntrypointsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.PlatformAMDomainEntrypointsFunc(amEnvID, domainID)
}
