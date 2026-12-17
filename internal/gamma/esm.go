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
	"strconv"

	"gravitee.io/gctl/internal/client"
)

// ESM explorer operations: POST {ESM}/<op>, each a read (07 P1b-7).
const (
	ESMDescribeCluster       = "describe-cluster"
	ESMDescribeBroker        = "describe-broker"
	ESMListTopics            = "list-topics"
	ESMDescribeTopic         = "describe-topic"
	ESMListConsumerGroups    = "list-consumer-groups"
	ESMDescribeConsumerGroup = "describe-consumer-group"
)

// ESMPagedOps are the explorer lists the server pages (spec: page 1-based,
// perPage at most ESMMaxPerPage; list-topics answers 10 per page by
// default, list-consumer-groups 25).
var ESMPagedOps = map[string]bool{ESMListTopics: true, ESMListConsumerGroups: true}

// ESMMaxPerPage is the largest perPage the explorer lists accept (spec).
const ESMMaxPerPage = 100

// ESMExplorerOps are the explorer operations ESMExplore accepts.
var ESMExplorerOps = map[string]bool{
	ESMDescribeCluster: true, ESMDescribeBroker: true, ESMListTopics: true,
	ESMDescribeTopic: true, ESMListConsumerGroups: true, ESMDescribeConsumerGroup: true,
}

// ESMService covers the ESM module: Kafka explorer connections, their
// members and groups, and the explorer reads (spec: esm-2.0.2
// openapi-kafka-explorer.yaml). The base is {GAMMA}/modules/esm/kafka-explorer
// (SB-ESM-1).
type ESMService interface {
	// ListESMConnections is GET {ESM}/connections.
	ListESMConnections(search string, opts ListOpts) (Page, error)
	// GetESMConnection is GET {ESM}/connections/{id}.
	GetESMConnection(id string) ([]byte, error)
	// ESMConnectionSchema is GET {ESM}/connections/schema?target=.
	ESMConnectionSchema(target string) ([]byte, error)
	// ESMConnectionPermissions is GET {ESM}/connections/{id}/permissions.
	ESMConnectionPermissions(id string) ([]byte, error)
	// CreateESMConnection is POST {ESM}/connections.
	CreateESMConnection(body any) ([]byte, error)
	// UpdateESMConnection is PUT {ESM}/connections/{id}.
	UpdateESMConnection(id string, body any) ([]byte, error)
	// DeleteESMConnection is DELETE {ESM}/connections/{id}.
	DeleteESMConnection(id string) error
	// TestESMConnection is POST {ESM}/connections/_test (no persistence).
	TestESMConnection(body any) ([]byte, error)
	// ListESMMembers is GET {ESM}/connections/{id}/members (bare array).
	ListESMMembers(connectionID string) ([]byte, error)
	// AddESMMember is POST {ESM}/connections/{id}/members.
	AddESMMember(connectionID string, body any) ([]byte, error)
	// UpdateESMMember is PUT {ESM}/connections/{id}/members/{memberId}.
	UpdateESMMember(connectionID, memberID string, body any) ([]byte, error)
	// RemoveESMMember is DELETE {ESM}/connections/{id}/members/{memberId}.
	RemoveESMMember(connectionID, memberID string) error
	// TransferESMOwnership is POST {ESM}/connections/{id}/members/_transfer-ownership.
	TransferESMOwnership(connectionID string, body any) ([]byte, error)
	// ListESMGroups is GET {ESM}/connections/{id}/members/groups (bare array).
	ListESMGroups(connectionID string) ([]byte, error)
	// AddESMGroup is POST {ESM}/connections/{id}/members/groups.
	AddESMGroup(connectionID string, body any) ([]byte, error)
	// UpdateESMGroup is PUT {ESM}/connections/{id}/members/groups/{groupId}.
	UpdateESMGroup(connectionID, groupID string, body any) ([]byte, error)
	// RemoveESMGroup is DELETE {ESM}/connections/{id}/members/groups/{groupId}.
	RemoveESMGroup(connectionID, groupID string) error
	// ESMExplore is POST {ESM}/<op> for one of ESMExplorerOps.
	ESMExplore(op string, body any) ([]byte, error)
	// ESMExplorePage is POST {ESM}/<op>?page=&perPage= for a paged explorer
	// list (ESMPagedOps): one page, or every page with opts.All.
	ESMExplorePage(op string, body any, opts ListOpts) (Page, error)
	// ESMBrowseMessages is POST {ESM}/browse-messages?limit=.
	ESMBrowseMessages(body any, limit int) ([]byte, error)
}

// esm is {GAMMA}/modules/esm/kafka-explorer.
func (s *service) esm() *client.PathBuilder {
	return s.module("esm").Lit("kafka-explorer")
}

func (s *service) esmConn(id string) *client.PathBuilder {
	return s.esm().Lit("connections").ID(id)
}

// ListESMConnections implements ESMService.
func (s *service) ListESMConnections(search string, opts ListOpts) (Page, error) {
	extra := url.Values{}
	if search != "" {
		extra.Set("q", search)
	}

	return s.list(s.esm().Lit("connections"), AIMPage{}, opts, extra)
}

// GetESMConnection implements ESMService.
func (s *service) GetESMConnection(id string) ([]byte, error) {
	return s.get(s.esmConn(id).Build())
}

// ESMConnectionSchema implements ESMService. The schema names the SASL
// and SSL secret fields (password, clientSecret, token, keystore
// passwords); the generic key rule would mask their type, title and
// description and rename their $ref keys (live 4.14.3, spike WP12-R2S3),
// so it gets the plugin-schema redaction (RedactSchema), as plugin
// schemas do.
func (s *service) ESMConnectionSchema(target string) ([]byte, error) {
	raw, err := s.esmConnectionSchemaUnredacted(target)
	if err != nil {
		return nil, err
	}

	return RedactSchema(raw)
}

// esmConnectionSchemaUnredacted is the raw GET …/connections/schema. Only
// ESMConnectionSchema calls it, and it redacts the body before returning
// it.
func (s *service) esmConnectionSchemaUnredacted(target string) ([]byte, error) {
	return s.getUnredacted(s.esm().Lit("connections", "schema").Query("target", target).Build())
}

// ESMConnectionPermissions implements ESMService.
func (s *service) ESMConnectionPermissions(id string) ([]byte, error) {
	return s.get(s.esmConn(id).Lit("permissions").Build())
}

// CreateESMConnection implements ESMService.
func (s *service) CreateESMConnection(body any) ([]byte, error) {
	path, err := s.esm().Lit("connections").Build()

	return s.post(path, err, body)
}

// UpdateESMConnection implements ESMService.
func (s *service) UpdateESMConnection(id string, body any) ([]byte, error) {
	path, err := s.esmConn(id).Build()

	return s.observePut(path, err, body)
}

// DeleteESMConnection implements ESMService.
func (s *service) DeleteESMConnection(id string) error {
	return s.observeDelete(s.esmConn(id).Build())
}

// TestESMConnection implements ESMService.
func (s *service) TestESMConnection(body any) ([]byte, error) {
	path, err := s.esm().Lit("connections", "_test").Build()

	return s.observePost(path, err, body)
}

// ListESMMembers implements ESMService.
func (s *service) ListESMMembers(connectionID string) ([]byte, error) {
	return s.get(s.esmConn(connectionID).Lit("members").Build())
}

// AddESMMember implements ESMService.
func (s *service) AddESMMember(connectionID string, body any) ([]byte, error) {
	path, err := s.esmConn(connectionID).Lit("members").Build()

	return s.observePost(path, err, body)
}

// UpdateESMMember implements ESMService.
func (s *service) UpdateESMMember(connectionID, memberID string, body any) ([]byte, error) {
	path, err := s.esmConn(connectionID).Lit("members").ID(memberID).Build()

	return s.observePut(path, err, body)
}

// RemoveESMMember implements ESMService.
func (s *service) RemoveESMMember(connectionID, memberID string) error {
	return s.observeDelete(s.esmConn(connectionID).Lit("members").ID(memberID).Build())
}

// TransferESMOwnership implements ESMService.
func (s *service) TransferESMOwnership(connectionID string, body any) ([]byte, error) {
	path, err := s.esmConn(connectionID).Lit("members", "_transfer-ownership").Build()

	return s.observePost(path, err, body)
}

// ListESMGroups implements ESMService.
func (s *service) ListESMGroups(connectionID string) ([]byte, error) {
	return s.get(s.esmConn(connectionID).Lit("members", "groups").Build())
}

// AddESMGroup implements ESMService.
func (s *service) AddESMGroup(connectionID string, body any) ([]byte, error) {
	path, err := s.esmConn(connectionID).Lit("members", "groups").Build()

	return s.observePost(path, err, body)
}

// UpdateESMGroup implements ESMService.
func (s *service) UpdateESMGroup(connectionID, groupID string, body any) ([]byte, error) {
	path, err := s.esmConn(connectionID).Lit("members", "groups").ID(groupID).Build()

	return s.observePut(path, err, body)
}

// RemoveESMGroup implements ESMService.
func (s *service) RemoveESMGroup(connectionID, groupID string) error {
	return s.observeDelete(s.esmConn(connectionID).Lit("members", "groups").ID(groupID).Build())
}

// ESMExplore implements ESMService. op must be one of ESMExplorerOps.
func (s *service) ESMExplore(op string, body any) ([]byte, error) {
	if !ESMExplorerOps[op] {
		return nil, &client.IDError{Reason: "unknown explorer operation"}
	}

	path, err := s.esm().Lit(op).Build()

	return s.post(path, err, body)
}

// ESMExplorePage implements ESMService. The explorer pages are AIM-shaped
// ({data, pagination}); --all fetches ESMMaxPerPage items per request.
func (s *service) ESMExplorePage(op string, body any, opts ListOpts) (Page, error) {
	if !ESMPagedOps[op] {
		return Page{}, &client.IDError{Reason: "not a paged explorer operation"}
	}

	path, err := s.esm().Lit(op).Build()
	if err != nil {
		return Page{}, err
	}

	fetch := func(q url.Values) ([]byte, error) {
		return s.post(path+"?"+q.Encode(), nil, body)
	}

	if opts.All {
		return FetchAll(fetch, AIMPage{}, ESMMaxPerPage, FetchAllCap)
	}

	return ListPage(fetch, AIMPage{}, max(opts.Page, 1), max(opts.PerPage, 1))
}

// ESMBrowseMessages implements ESMService.
func (s *service) ESMBrowseMessages(body any, limit int) ([]byte, error) {
	path, err := s.esm().Lit("browse-messages").Query("limit", strconv.Itoa(limit)).Build()

	return s.post(path, err, body)
}
