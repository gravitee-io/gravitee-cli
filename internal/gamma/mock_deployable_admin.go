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

// MockDeployableAdmin is the test double for DeployableAdminService (wp11-platform). An unset func field
// makes the method fail with errNotMocked.
type MockDeployableAdmin struct {
	DeployableSectionFunc            func(id, section, kind string) ([]byte, error)
	SetDeployableSectionFunc         func(id, section string, body any) ([]byte, error)
	SetDeployableStartedFunc         func(id string, started bool) ([]byte, error)
	DeleteDeployableFunc             func(id, kind string) error
	RollbackDeployableFunc           func(id, eventID string) ([]byte, error)
	DeployableEventFunc              func(id, eventID string) ([]byte, error)
	DeployablePublishEventsFunc      func(id string, perPage int) ([]byte, error)
	TransferDeployableOwnershipFunc  func(id string, body any) ([]byte, error)
	RequestDeploymentFunc            func(id string) ([]byte, error)
	DeployableAuditFunc              func(id string, opts ListOpts, from, to int64) (Page, error)
	DeployableAuditEventsFunc        func(id string) ([]byte, error)
	DeployableLineageFunc            func(id string, from, to int64) ([]byte, error)
	EvaluateDeployableScoreFunc      func(id string) ([]byte, error)
	DeployableMembersFunc            func(id string) ([]byte, error)
	AddDeployableMemberFunc          func(id, userID, role string) ([]byte, error)
	UpdateDeployableMemberFunc       func(id, memberID, role string) ([]byte, error)
	RemoveDeployableMemberFunc       func(id, memberID string) error
	SetDeployableGroupsFunc          func(id string, groupIDs []string) ([]byte, error)
	DeployableGroupMembersFunc       func(id, groupID string) ([]byte, error)
	DeployableRolesFunc              func() ([]byte, error)
	DeployableGroupsFunc             func() ([]byte, error)
	DeployableMetadataFunc           func(id string, opts ListOpts) (Page, error)
	CreateDeployableMetadataFunc     func(id string, body any) ([]byte, error)
	UpdateDeployableMetadataFunc     func(id, key string, body any) ([]byte, error)
	DeleteDeployableMetadataFunc     func(id, key string) error
	AddDeployableNotificationFunc    func(id string, body any) ([]byte, error)
	UpdateDeployableNotificationFunc func(id, notificationID string, body any) ([]byte, error)
	RemoveDeployableNotificationFunc func(id, notificationID string) error
	DeployableAlertsFunc             func(id string) ([]byte, error)
	DeployableAlertFunc              func(id, alertID string) ([]byte, error)
	CreateDeployableAlertFunc        func(id string, body any) ([]byte, error)
	UpdateDeployableAlertFunc        func(id, alertID string, body any) ([]byte, error)
	DeleteDeployableAlertFunc        func(id, alertID string) error
	DeployableAlertEventsFunc        func(id, alertID string, opts ListOpts) (Page, error)
	DeployableAlertInfoFunc          func(id, info, arg string) ([]byte, error)
}

// DeployableSection implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableSection(id, section, kind string) ([]byte, error) {
	if m.DeployableSectionFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableSectionFunc(id, section, kind)
}

// SetDeployableSection implements DeployableAdminService.
func (m *MockDeployableAdmin) SetDeployableSection(id, section string, body any) ([]byte, error) {
	if m.SetDeployableSectionFunc == nil {
		return nil, errNotMocked
	}

	return m.SetDeployableSectionFunc(id, section, body)
}

// SetDeployableStarted implements DeployableAdminService.
func (m *MockDeployableAdmin) SetDeployableStarted(id string, started bool) ([]byte, error) {
	if m.SetDeployableStartedFunc == nil {
		return nil, errNotMocked
	}

	return m.SetDeployableStartedFunc(id, started)
}

// DeleteDeployable implements DeployableAdminService.
func (m *MockDeployableAdmin) DeleteDeployable(id, kind string) error {
	if m.DeleteDeployableFunc == nil {
		return errNotMocked
	}

	return m.DeleteDeployableFunc(id, kind)
}

// RollbackDeployable implements DeployableAdminService.
func (m *MockDeployableAdmin) RollbackDeployable(id, eventID string) ([]byte, error) {
	if m.RollbackDeployableFunc == nil {
		return nil, errNotMocked
	}

	return m.RollbackDeployableFunc(id, eventID)
}

// DeployableEvent implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableEvent(id, eventID string) ([]byte, error) {
	if m.DeployableEventFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableEventFunc(id, eventID)
}

// DeployablePublishEvents implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployablePublishEvents(id string, perPage int) ([]byte, error) {
	if m.DeployablePublishEventsFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployablePublishEventsFunc(id, perPage)
}

// TransferDeployableOwnership implements DeployableAdminService.
func (m *MockDeployableAdmin) TransferDeployableOwnership(id string, body any) ([]byte, error) {
	if m.TransferDeployableOwnershipFunc == nil {
		return nil, errNotMocked
	}

	return m.TransferDeployableOwnershipFunc(id, body)
}

// RequestDeployment implements DeployableAdminService.
func (m *MockDeployableAdmin) RequestDeployment(id string) ([]byte, error) {
	if m.RequestDeploymentFunc == nil {
		return nil, errNotMocked
	}

	return m.RequestDeploymentFunc(id)
}

// DeployableAudit implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableAudit(id string, opts ListOpts, from, to int64) (Page, error) {
	if m.DeployableAuditFunc == nil {
		return Page{}, errNotMocked
	}

	return m.DeployableAuditFunc(id, opts, from, to)
}

// DeployableAuditEvents implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableAuditEvents(id string) ([]byte, error) {
	if m.DeployableAuditEventsFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableAuditEventsFunc(id)
}

// DeployableLineage implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableLineage(id string, from, to int64) ([]byte, error) {
	if m.DeployableLineageFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableLineageFunc(id, from, to)
}

// EvaluateDeployableScore implements DeployableAdminService.
func (m *MockDeployableAdmin) EvaluateDeployableScore(id string) ([]byte, error) {
	if m.EvaluateDeployableScoreFunc == nil {
		return nil, errNotMocked
	}

	return m.EvaluateDeployableScoreFunc(id)
}

// DeployableMembers implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableMembers(id string) ([]byte, error) {
	if m.DeployableMembersFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableMembersFunc(id)
}

// AddDeployableMember implements DeployableAdminService.
func (m *MockDeployableAdmin) AddDeployableMember(id, userID, role string) ([]byte, error) {
	if m.AddDeployableMemberFunc == nil {
		return nil, errNotMocked
	}

	return m.AddDeployableMemberFunc(id, userID, role)
}

// UpdateDeployableMember implements DeployableAdminService.
func (m *MockDeployableAdmin) UpdateDeployableMember(id, memberID, role string) ([]byte, error) {
	if m.UpdateDeployableMemberFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateDeployableMemberFunc(id, memberID, role)
}

// RemoveDeployableMember implements DeployableAdminService.
func (m *MockDeployableAdmin) RemoveDeployableMember(id, memberID string) error {
	if m.RemoveDeployableMemberFunc == nil {
		return errNotMocked
	}

	return m.RemoveDeployableMemberFunc(id, memberID)
}

// SetDeployableGroups implements DeployableAdminService.
func (m *MockDeployableAdmin) SetDeployableGroups(id string, groupIDs []string) ([]byte, error) {
	if m.SetDeployableGroupsFunc == nil {
		return nil, errNotMocked
	}

	return m.SetDeployableGroupsFunc(id, groupIDs)
}

// DeployableGroupMembers implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableGroupMembers(id, groupID string) ([]byte, error) {
	if m.DeployableGroupMembersFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableGroupMembersFunc(id, groupID)
}

// DeployableRoles implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableRoles() ([]byte, error) {
	if m.DeployableRolesFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableRolesFunc()
}

// DeployableGroups implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableGroups() ([]byte, error) {
	if m.DeployableGroupsFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableGroupsFunc()
}

// DeployableMetadata implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableMetadata(id string, opts ListOpts) (Page, error) {
	if m.DeployableMetadataFunc == nil {
		return Page{}, errNotMocked
	}

	return m.DeployableMetadataFunc(id, opts)
}

// CreateDeployableMetadata implements DeployableAdminService.
func (m *MockDeployableAdmin) CreateDeployableMetadata(id string, body any) ([]byte, error) {
	if m.CreateDeployableMetadataFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateDeployableMetadataFunc(id, body)
}

// UpdateDeployableMetadata implements DeployableAdminService.
func (m *MockDeployableAdmin) UpdateDeployableMetadata(id, key string, body any) ([]byte, error) {
	if m.UpdateDeployableMetadataFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateDeployableMetadataFunc(id, key, body)
}

// DeleteDeployableMetadata implements DeployableAdminService.
func (m *MockDeployableAdmin) DeleteDeployableMetadata(id, key string) error {
	if m.DeleteDeployableMetadataFunc == nil {
		return errNotMocked
	}

	return m.DeleteDeployableMetadataFunc(id, key)
}

// AddDeployableNotification implements DeployableAdminService.
func (m *MockDeployableAdmin) AddDeployableNotification(id string, body any) ([]byte, error) {
	if m.AddDeployableNotificationFunc == nil {
		return nil, errNotMocked
	}

	return m.AddDeployableNotificationFunc(id, body)
}

// UpdateDeployableNotification implements DeployableAdminService.
func (m *MockDeployableAdmin) UpdateDeployableNotification(id, notificationID string, body any) ([]byte, error) {
	if m.UpdateDeployableNotificationFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateDeployableNotificationFunc(id, notificationID, body)
}

// RemoveDeployableNotification implements DeployableAdminService.
func (m *MockDeployableAdmin) RemoveDeployableNotification(id, notificationID string) error {
	if m.RemoveDeployableNotificationFunc == nil {
		return errNotMocked
	}

	return m.RemoveDeployableNotificationFunc(id, notificationID)
}

// DeployableAlerts implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableAlerts(id string) ([]byte, error) {
	if m.DeployableAlertsFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableAlertsFunc(id)
}

// DeployableAlert implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableAlert(id, alertID string) ([]byte, error) {
	if m.DeployableAlertFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableAlertFunc(id, alertID)
}

// CreateDeployableAlert implements DeployableAdminService.
func (m *MockDeployableAdmin) CreateDeployableAlert(id string, body any) ([]byte, error) {
	if m.CreateDeployableAlertFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateDeployableAlertFunc(id, body)
}

// UpdateDeployableAlert implements DeployableAdminService.
func (m *MockDeployableAdmin) UpdateDeployableAlert(id, alertID string, body any) ([]byte, error) {
	if m.UpdateDeployableAlertFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateDeployableAlertFunc(id, alertID, body)
}

// DeleteDeployableAlert implements DeployableAdminService.
func (m *MockDeployableAdmin) DeleteDeployableAlert(id, alertID string) error {
	if m.DeleteDeployableAlertFunc == nil {
		return errNotMocked
	}

	return m.DeleteDeployableAlertFunc(id, alertID)
}

// DeployableAlertEvents implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableAlertEvents(id, alertID string, opts ListOpts) (Page, error) {
	if m.DeployableAlertEventsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.DeployableAlertEventsFunc(id, alertID, opts)
}

// DeployableAlertInfo implements DeployableAdminService.
func (m *MockDeployableAdmin) DeployableAlertInfo(id, info, arg string) ([]byte, error) {
	if m.DeployableAlertInfoFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableAlertInfoFunc(id, info, arg)
}
