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

// MockAuthProfile is the test double for AuthProfileService. Owned by wp4-llm: one <Method>Func field and one method per
// interface method; an unset field fails with errNotMocked.
type MockAuthProfile struct {
	ListAuthProfilesFunc  func(opts ListOpts) (Page, error)
	GetAuthProfileFunc    func(id string) ([]byte, error)
	AuthProfileUsagesFunc func(id string) ([]byte, error)
	CreateAuthProfileFunc func(body any) ([]byte, error)
	UpdateAuthProfileFunc func(id string, body any) ([]byte, error)
	DeleteAuthProfileFunc func(id string) error
	TestAuthProfileFunc   func(id string, body any) ([]byte, error)
}

// ListAuthProfiles implements the area interface.
func (m *MockAuthProfile) ListAuthProfiles(opts ListOpts) (Page, error) {
	if m.ListAuthProfilesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAuthProfilesFunc(opts)
}

// GetAuthProfile implements the area interface.
func (m *MockAuthProfile) GetAuthProfile(id string) ([]byte, error) {
	if m.GetAuthProfileFunc == nil {
		return nil, errNotMocked
	}

	return m.GetAuthProfileFunc(id)
}

// AuthProfileUsages implements the area interface.
func (m *MockAuthProfile) AuthProfileUsages(id string) ([]byte, error) {
	if m.AuthProfileUsagesFunc == nil {
		return nil, errNotMocked
	}

	return m.AuthProfileUsagesFunc(id)
}

// CreateAuthProfile implements the area interface.
func (m *MockAuthProfile) CreateAuthProfile(body any) ([]byte, error) {
	if m.CreateAuthProfileFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateAuthProfileFunc(body)
}

// UpdateAuthProfile implements the area interface.
func (m *MockAuthProfile) UpdateAuthProfile(id string, body any) ([]byte, error) {
	if m.UpdateAuthProfileFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateAuthProfileFunc(id, body)
}

// DeleteAuthProfile implements the area interface.
func (m *MockAuthProfile) DeleteAuthProfile(id string) error {
	if m.DeleteAuthProfileFunc == nil {
		return errNotMocked
	}

	return m.DeleteAuthProfileFunc(id)
}

// TestAuthProfile implements the area interface.
func (m *MockAuthProfile) TestAuthProfile(id string, body any) ([]byte, error) {
	if m.TestAuthProfileFunc == nil {
		return nil, errNotMocked
	}

	return m.TestAuthProfileFunc(id, body)
}
