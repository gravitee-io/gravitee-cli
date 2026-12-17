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

// MockESM is the test double for ESMService. An unset func field makes the
// method fail with errNotMocked.
type MockESM struct {
	ListESMConnectionsFunc       func(search string, opts ListOpts) (Page, error)
	GetESMConnectionFunc         func(id string) ([]byte, error)
	ESMConnectionSchemaFunc      func(target string) ([]byte, error)
	ESMConnectionPermissionsFunc func(id string) ([]byte, error)
	CreateESMConnectionFunc      func(body any) ([]byte, error)
	UpdateESMConnectionFunc      func(id string, body any) ([]byte, error)
	DeleteESMConnectionFunc      func(id string) error
	TestESMConnectionFunc        func(body any) ([]byte, error)
	ListESMMembersFunc           func(connectionID string) ([]byte, error)
	AddESMMemberFunc             func(connectionID string, body any) ([]byte, error)
	UpdateESMMemberFunc          func(connectionID, memberID string, body any) ([]byte, error)
	RemoveESMMemberFunc          func(connectionID, memberID string) error
	TransferESMOwnershipFunc     func(connectionID string, body any) ([]byte, error)
	ListESMGroupsFunc            func(connectionID string) ([]byte, error)
	AddESMGroupFunc              func(connectionID string, body any) ([]byte, error)
	UpdateESMGroupFunc           func(connectionID, groupID string, body any) ([]byte, error)
	RemoveESMGroupFunc           func(connectionID, groupID string) error
	ESMExploreFunc               func(op string, body any) ([]byte, error)
	ESMBrowseMessagesFunc        func(body any, limit int) ([]byte, error)
	ESMExplorePageFunc           func(op string, body any, opts ListOpts) (Page, error)
}

// ListESMConnections implements ESMService.
func (m *MockESM) ListESMConnections(search string, opts ListOpts) (Page, error) {
	if m.ListESMConnectionsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListESMConnectionsFunc(search, opts)
}

// GetESMConnection implements ESMService.
func (m *MockESM) GetESMConnection(id string) ([]byte, error) {
	if m.GetESMConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.GetESMConnectionFunc(id)
}

// ESMConnectionSchema implements ESMService.
func (m *MockESM) ESMConnectionSchema(target string) ([]byte, error) {
	if m.ESMConnectionSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.ESMConnectionSchemaFunc(target)
}

// ESMConnectionPermissions implements ESMService.
func (m *MockESM) ESMConnectionPermissions(id string) ([]byte, error) {
	if m.ESMConnectionPermissionsFunc == nil {
		return nil, errNotMocked
	}

	return m.ESMConnectionPermissionsFunc(id)
}

// CreateESMConnection implements ESMService.
func (m *MockESM) CreateESMConnection(body any) ([]byte, error) {
	if m.CreateESMConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateESMConnectionFunc(body)
}

// UpdateESMConnection implements ESMService.
func (m *MockESM) UpdateESMConnection(id string, body any) ([]byte, error) {
	if m.UpdateESMConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateESMConnectionFunc(id, body)
}

// DeleteESMConnection implements ESMService.
func (m *MockESM) DeleteESMConnection(id string) error {
	if m.DeleteESMConnectionFunc == nil {
		return errNotMocked
	}

	return m.DeleteESMConnectionFunc(id)
}

// TestESMConnection implements ESMService.
func (m *MockESM) TestESMConnection(body any) ([]byte, error) {
	if m.TestESMConnectionFunc == nil {
		return nil, errNotMocked
	}

	return m.TestESMConnectionFunc(body)
}

// ListESMMembers implements ESMService.
func (m *MockESM) ListESMMembers(connectionID string) ([]byte, error) {
	if m.ListESMMembersFunc == nil {
		return nil, errNotMocked
	}

	return m.ListESMMembersFunc(connectionID)
}

// AddESMMember implements ESMService.
func (m *MockESM) AddESMMember(connectionID string, body any) ([]byte, error) {
	if m.AddESMMemberFunc == nil {
		return nil, errNotMocked
	}

	return m.AddESMMemberFunc(connectionID, body)
}

// UpdateESMMember implements ESMService.
func (m *MockESM) UpdateESMMember(connectionID, memberID string, body any) ([]byte, error) {
	if m.UpdateESMMemberFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateESMMemberFunc(connectionID, memberID, body)
}

// RemoveESMMember implements ESMService.
func (m *MockESM) RemoveESMMember(connectionID, memberID string) error {
	if m.RemoveESMMemberFunc == nil {
		return errNotMocked
	}

	return m.RemoveESMMemberFunc(connectionID, memberID)
}

// TransferESMOwnership implements ESMService.
func (m *MockESM) TransferESMOwnership(connectionID string, body any) ([]byte, error) {
	if m.TransferESMOwnershipFunc == nil {
		return nil, errNotMocked
	}

	return m.TransferESMOwnershipFunc(connectionID, body)
}

// ListESMGroups implements ESMService.
func (m *MockESM) ListESMGroups(connectionID string) ([]byte, error) {
	if m.ListESMGroupsFunc == nil {
		return nil, errNotMocked
	}

	return m.ListESMGroupsFunc(connectionID)
}

// AddESMGroup implements ESMService.
func (m *MockESM) AddESMGroup(connectionID string, body any) ([]byte, error) {
	if m.AddESMGroupFunc == nil {
		return nil, errNotMocked
	}

	return m.AddESMGroupFunc(connectionID, body)
}

// UpdateESMGroup implements ESMService.
func (m *MockESM) UpdateESMGroup(connectionID, groupID string, body any) ([]byte, error) {
	if m.UpdateESMGroupFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateESMGroupFunc(connectionID, groupID, body)
}

// RemoveESMGroup implements ESMService.
func (m *MockESM) RemoveESMGroup(connectionID, groupID string) error {
	if m.RemoveESMGroupFunc == nil {
		return errNotMocked
	}

	return m.RemoveESMGroupFunc(connectionID, groupID)
}

// ESMExplore implements ESMService.
func (m *MockESM) ESMExplore(op string, body any) ([]byte, error) {
	if m.ESMExploreFunc == nil {
		return nil, errNotMocked
	}

	return m.ESMExploreFunc(op, body)
}

// ESMBrowseMessages implements ESMService.
func (m *MockESM) ESMBrowseMessages(body any, limit int) ([]byte, error) {
	if m.ESMBrowseMessagesFunc == nil {
		return nil, errNotMocked
	}

	return m.ESMBrowseMessagesFunc(body, limit)
}

// ESMExplorePage implements ESMService.
func (m *MockESM) ESMExplorePage(op string, body any, opts ListOpts) (Page, error) {
	if m.ESMExplorePageFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ESMExplorePageFunc(op, body, opts)
}
