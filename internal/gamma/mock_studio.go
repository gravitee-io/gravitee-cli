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

// MockStudio is the test double for StudioService. An unset func field makes the
// method fail with errNotMocked.
type MockStudio struct {
	CreateMCPStudioFunc           func(body any) ([]byte, error)
	SetMCPStudioSpecificationFunc func(id string, body any) ([]byte, error)
	SetMCPStudioFGAFunc           func(id string, enabled bool) ([]byte, error)
	MCPStudioUnavailableItemsFunc func(id string) ([]byte, error)
	// SetMCPStudioFilterToolsListFunc and UpdateStudioAPIFunc: wp3 r2.
	SetMCPStudioFilterToolsListFunc func(id string, filter bool) ([]byte, error)
	UpdateStudioAPIFunc             func(id string, body any) ([]byte, error)
}

// CreateMCPStudio implements StudioService.
func (m *MockStudio) CreateMCPStudio(body any) ([]byte, error) {
	if m.CreateMCPStudioFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateMCPStudioFunc(body)
}

// SetMCPStudioSpecification implements StudioService.
func (m *MockStudio) SetMCPStudioSpecification(id string, body any) ([]byte, error) {
	if m.SetMCPStudioSpecificationFunc == nil {
		return nil, errNotMocked
	}

	return m.SetMCPStudioSpecificationFunc(id, body)
}

// SetMCPStudioFGA implements StudioService.
func (m *MockStudio) SetMCPStudioFGA(id string, enabled bool) ([]byte, error) {
	if m.SetMCPStudioFGAFunc == nil {
		return nil, errNotMocked
	}

	return m.SetMCPStudioFGAFunc(id, enabled)
}

// MCPStudioUnavailableItems implements StudioService.
func (m *MockStudio) MCPStudioUnavailableItems(id string) ([]byte, error) {
	if m.MCPStudioUnavailableItemsFunc == nil {
		return nil, errNotMocked
	}

	return m.MCPStudioUnavailableItemsFunc(id)
}

// SetMCPStudioFilterToolsList implements StudioService.
func (m *MockStudio) SetMCPStudioFilterToolsList(id string, filter bool) ([]byte, error) {
	if m.SetMCPStudioFilterToolsListFunc == nil {
		return nil, errNotMocked
	}

	return m.SetMCPStudioFilterToolsListFunc(id, filter)
}

// UpdateStudioAPI implements StudioService.
func (m *MockStudio) UpdateStudioAPI(id string, body any) ([]byte, error) {
	if m.UpdateStudioAPIFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateStudioAPIFunc(id, body)
}
