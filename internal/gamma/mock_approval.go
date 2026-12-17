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

// MockApproval is the test double for ApprovalService. An unset func field makes the
// method fail with errNotMocked.
type MockApproval struct {
	ListApprovalsFunc                    func(q ApprovalQuery, opts ListOpts) (Page, error)
	GetApprovalFunc                      func(id string) ([]byte, error)
	ExportApprovalsFunc                  func(q ApprovalQuery) ([]byte, error)
	DecideApprovalFunc                   func(id string, body any) ([]byte, error)
	EndApprovalFunc                      func(id string) ([]byte, error)
	ListApprovalRulesFunc                func(search string, opts ListOpts) (Page, error)
	GetApprovalRuleFunc                  func(id string) ([]byte, error)
	ApprovalRuleCapabilitiesFunc         func() ([]byte, error)
	ListApprovalRuleInfoFunc             func(which string, opts ListOpts) (Page, error)
	CreateApprovalRuleFunc               func(body any) ([]byte, error)
	UpdateApprovalRuleFunc               func(id string, body any) ([]byte, error)
	DeleteApprovalRuleFunc               func(id string) error
	ListApprovalNotificationsFunc        func(opts ListOpts) (Page, error)
	GetApprovalNotificationFunc          func(id string) ([]byte, error)
	ApprovalNotificationCapabilitiesFunc func() ([]byte, error)
	CreateApprovalNotificationFunc       func(body any) ([]byte, error)
	UpdateApprovalNotificationFunc       func(id string, body any) ([]byte, error)
	DeleteApprovalNotificationFunc       func(id string) error
}

// ListApprovals implements ApprovalService.
func (m *MockApproval) ListApprovals(q ApprovalQuery, opts ListOpts) (Page, error) {
	if m.ListApprovalsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListApprovalsFunc(q, opts)
}

// GetApproval implements ApprovalService.
func (m *MockApproval) GetApproval(id string) ([]byte, error) {
	if m.GetApprovalFunc == nil {
		return nil, errNotMocked
	}

	return m.GetApprovalFunc(id)
}

// ExportApprovals implements ApprovalService.
func (m *MockApproval) ExportApprovals(q ApprovalQuery) ([]byte, error) {
	if m.ExportApprovalsFunc == nil {
		return nil, errNotMocked
	}

	return m.ExportApprovalsFunc(q)
}

// DecideApproval implements ApprovalService.
func (m *MockApproval) DecideApproval(id string, body any) ([]byte, error) {
	if m.DecideApprovalFunc == nil {
		return nil, errNotMocked
	}

	return m.DecideApprovalFunc(id, body)
}

// EndApproval implements ApprovalService.
func (m *MockApproval) EndApproval(id string) ([]byte, error) {
	if m.EndApprovalFunc == nil {
		return nil, errNotMocked
	}

	return m.EndApprovalFunc(id)
}

// ListApprovalRules implements ApprovalService.
func (m *MockApproval) ListApprovalRules(search string, opts ListOpts) (Page, error) {
	if m.ListApprovalRulesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListApprovalRulesFunc(search, opts)
}

// GetApprovalRule implements ApprovalService.
func (m *MockApproval) GetApprovalRule(id string) ([]byte, error) {
	if m.GetApprovalRuleFunc == nil {
		return nil, errNotMocked
	}

	return m.GetApprovalRuleFunc(id)
}

// ApprovalRuleCapabilities implements ApprovalService.
func (m *MockApproval) ApprovalRuleCapabilities() ([]byte, error) {
	if m.ApprovalRuleCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.ApprovalRuleCapabilitiesFunc()
}

// ListApprovalRuleInfo implements ApprovalService.
func (m *MockApproval) ListApprovalRuleInfo(which string, opts ListOpts) (Page, error) {
	if m.ListApprovalRuleInfoFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListApprovalRuleInfoFunc(which, opts)
}

// CreateApprovalRule implements ApprovalService.
func (m *MockApproval) CreateApprovalRule(body any) ([]byte, error) {
	if m.CreateApprovalRuleFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateApprovalRuleFunc(body)
}

// UpdateApprovalRule implements ApprovalService.
func (m *MockApproval) UpdateApprovalRule(id string, body any) ([]byte, error) {
	if m.UpdateApprovalRuleFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateApprovalRuleFunc(id, body)
}

// DeleteApprovalRule implements ApprovalService.
func (m *MockApproval) DeleteApprovalRule(id string) error {
	if m.DeleteApprovalRuleFunc == nil {
		return errNotMocked
	}

	return m.DeleteApprovalRuleFunc(id)
}

// ListApprovalNotifications implements ApprovalService.
func (m *MockApproval) ListApprovalNotifications(opts ListOpts) (Page, error) {
	if m.ListApprovalNotificationsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListApprovalNotificationsFunc(opts)
}

// GetApprovalNotification implements ApprovalService.
func (m *MockApproval) GetApprovalNotification(id string) ([]byte, error) {
	if m.GetApprovalNotificationFunc == nil {
		return nil, errNotMocked
	}

	return m.GetApprovalNotificationFunc(id)
}

// ApprovalNotificationCapabilities implements ApprovalService.
func (m *MockApproval) ApprovalNotificationCapabilities() ([]byte, error) {
	if m.ApprovalNotificationCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.ApprovalNotificationCapabilitiesFunc()
}

// CreateApprovalNotification implements ApprovalService.
func (m *MockApproval) CreateApprovalNotification(body any) ([]byte, error) {
	if m.CreateApprovalNotificationFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateApprovalNotificationFunc(body)
}

// UpdateApprovalNotification implements ApprovalService.
func (m *MockApproval) UpdateApprovalNotification(id string, body any) ([]byte, error) {
	if m.UpdateApprovalNotificationFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateApprovalNotificationFunc(id, body)
}

// DeleteApprovalNotification implements ApprovalService.
func (m *MockApproval) DeleteApprovalNotification(id string) error {
	if m.DeleteApprovalNotificationFunc == nil {
		return errNotMocked
	}

	return m.DeleteApprovalNotificationFunc(id)
}
