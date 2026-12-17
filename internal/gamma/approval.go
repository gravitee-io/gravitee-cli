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
)

// ApprovalQuery narrows GET {AIM}/approvals (and _export).
type ApprovalQuery struct {
	Status      []string
	APIID       string
	RuleID      string
	Tool        string
	Search      string
	Decidable   bool
	ActiveGrant bool
}

func (q ApprovalQuery) values() url.Values {
	v := url.Values{}

	for _, st := range q.Status {
		v.Add("status", st)
	}

	set := func(k, val string) {
		if val != "" {
			v.Set(k, val)
		}
	}

	set("apiId", q.APIID)
	set("ruleId", q.RuleID)
	set("toolName", q.Tool)
	set("q", q.Search)

	if q.Decidable {
		v.Set("decidable", "true")
	}

	if q.ActiveGrant {
		v.Set("activeGrant", "true")
	}

	return v
}

// ApprovalService covers human-in-the-loop approvals, rules and
// notification channels: {AIM}/approvals, /approval-rules and
// /approval-notifications (spec: aim-6.0.0 openapi-approval.yaml). Every
// route needs the gamma-aim-hitl licence feature (403 feature.missing).
type ApprovalService interface {
	// ListApprovals is GET {AIM}/approvals.
	ListApprovals(q ApprovalQuery, opts ListOpts) (Page, error)
	// GetApproval is GET {AIM}/approvals/{id}.
	GetApproval(id string) ([]byte, error)
	// ExportApprovals is GET {AIM}/approvals/_export?format=json.
	ExportApprovals(q ApprovalQuery) ([]byte, error)
	// DecideApproval is POST {AIM}/approvals/{id}/_decide.
	DecideApproval(id string, body any) ([]byte, error)
	// EndApproval is POST {AIM}/approvals/{id}/_end.
	EndApproval(id string) ([]byte, error)
	// ListApprovalRules is GET {AIM}/approval-rules.
	ListApprovalRules(search string, opts ListOpts) (Page, error)
	// GetApprovalRule is GET {AIM}/approval-rules/{id}.
	GetApprovalRule(id string) ([]byte, error)
	// ApprovalRuleCapabilities is GET {AIM}/approval-rules/_capabilities.
	ApprovalRuleCapabilities() ([]byte, error)
	// ListApprovalRuleInfo is GET {AIM}/approval-rules/{_catalog-tools|_saved-notifications}?page&perPage.
	ListApprovalRuleInfo(which string, opts ListOpts) (Page, error)
	// CreateApprovalRule is POST {AIM}/approval-rules.
	CreateApprovalRule(body any) ([]byte, error)
	// UpdateApprovalRule is PUT {AIM}/approval-rules/{id}.
	UpdateApprovalRule(id string, body any) ([]byte, error)
	// DeleteApprovalRule is DELETE {AIM}/approval-rules/{id}.
	DeleteApprovalRule(id string) error
	// ListApprovalNotifications is GET {AIM}/approval-notifications.
	ListApprovalNotifications(opts ListOpts) (Page, error)
	// GetApprovalNotification is GET {AIM}/approval-notifications/{id}.
	GetApprovalNotification(id string) ([]byte, error)
	// ApprovalNotificationCapabilities is GET …/approval-notifications/_capabilities.
	ApprovalNotificationCapabilities() ([]byte, error)
	// CreateApprovalNotification is POST {AIM}/approval-notifications.
	CreateApprovalNotification(body any) ([]byte, error)
	// UpdateApprovalNotification is PUT {AIM}/approval-notifications/{id}.
	UpdateApprovalNotification(id string, body any) ([]byte, error)
	// DeleteApprovalNotification is DELETE {AIM}/approval-notifications/{id}.
	DeleteApprovalNotification(id string) error
}

// Rule info lists (constant path segments).
const (
	RuleInfoCatalogTools       = "_catalog-tools"
	RuleInfoSavedNotifications = "_saved-notifications"
)

// ListApprovals implements ApprovalService.
func (s *service) ListApprovals(q ApprovalQuery, opts ListOpts) (Page, error) {
	return s.list(s.aim().Lit("approvals"), AIMPage{}, opts, q.values())
}

// GetApproval implements ApprovalService.
func (s *service) GetApproval(id string) ([]byte, error) {
	return s.get(s.aim().Lit("approvals").ID(id).Build())
}

// ExportApprovals implements ApprovalService. It always asks for JSON, so
// the answer is redacted like every other body.
func (s *service) ExportApprovals(q ApprovalQuery) ([]byte, error) {
	path, err := s.aim().Lit("approvals", "_export").Build()
	if err != nil {
		return nil, err
	}

	v := q.values()
	v.Set("format", "json")

	return s.get(path+"?"+v.Encode(), nil)
}

// DecideApproval implements ApprovalService.
func (s *service) DecideApproval(id string, body any) ([]byte, error) {
	path, err := s.aim().Lit("approvals").ID(id).Lit("_decide").Build()

	return s.observePost(path, err, body)
}

// EndApproval implements ApprovalService.
func (s *service) EndApproval(id string) ([]byte, error) {
	path, err := s.aim().Lit("approvals").ID(id).Lit("_end").Build()

	return s.observePost(path, err, nil)
}

// ListApprovalRules implements ApprovalService.
func (s *service) ListApprovalRules(search string, opts ListOpts) (Page, error) {
	extra := url.Values{}
	if search != "" {
		extra.Set("q", search)
	}

	return s.list(s.aim().Lit("approval-rules"), AIMPage{}, opts, extra)
}

// GetApprovalRule implements ApprovalService.
func (s *service) GetApprovalRule(id string) ([]byte, error) {
	return s.get(s.aim().Lit("approval-rules").ID(id).Build())
}

// ApprovalRuleCapabilities implements ApprovalService.
func (s *service) ApprovalRuleCapabilities() ([]byte, error) {
	return s.get(s.aim().Lit("approval-rules", "_capabilities").Build())
}

// ListApprovalRuleInfo implements ApprovalService. which is one of the
// RuleInfo* constants.
func (s *service) ListApprovalRuleInfo(which string, opts ListOpts) (Page, error) {
	return s.list(s.aim().Lit("approval-rules").ID(which), AIMPage{}, opts, url.Values{})
}

// CreateApprovalRule implements ApprovalService.
func (s *service) CreateApprovalRule(body any) ([]byte, error) {
	path, err := s.aim().Lit("approval-rules").Build()

	return s.post(path, err, body)
}

// UpdateApprovalRule implements ApprovalService.
func (s *service) UpdateApprovalRule(id string, body any) ([]byte, error) {
	path, err := s.aim().Lit("approval-rules").ID(id).Build()

	return s.observePut(path, err, body)
}

// DeleteApprovalRule implements ApprovalService.
func (s *service) DeleteApprovalRule(id string) error {
	return s.observeDelete(s.aim().Lit("approval-rules").ID(id).Build())
}

// ListApprovalNotifications implements ApprovalService.
func (s *service) ListApprovalNotifications(opts ListOpts) (Page, error) {
	return s.list(s.aim().Lit("approval-notifications"), AIMPage{}, opts, url.Values{})
}

// GetApprovalNotification implements ApprovalService.
func (s *service) GetApprovalNotification(id string) ([]byte, error) {
	return s.get(s.aim().Lit("approval-notifications").ID(id).Build())
}

// ApprovalNotificationCapabilities implements ApprovalService.
func (s *service) ApprovalNotificationCapabilities() ([]byte, error) {
	return s.get(s.aim().Lit("approval-notifications", "_capabilities").Build())
}

// CreateApprovalNotification implements ApprovalService.
func (s *service) CreateApprovalNotification(body any) ([]byte, error) {
	path, err := s.aim().Lit("approval-notifications").Build()

	return s.post(path, err, body)
}

// UpdateApprovalNotification implements ApprovalService.
func (s *service) UpdateApprovalNotification(id string, body any) ([]byte, error) {
	path, err := s.aim().Lit("approval-notifications").ID(id).Build()

	return s.observePut(path, err, body)
}

// DeleteApprovalNotification implements ApprovalService.
func (s *service) DeleteApprovalNotification(id string) error {
	return s.observeDelete(s.aim().Lit("approval-notifications").ID(id).Build())
}
