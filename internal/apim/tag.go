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

package apim

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// NewTag is the body of a sharding tag creation.
type NewTag struct {
	Key              string   `json:"key"`
	Name             string   `json:"name"`
	Description      string   `json:"description,omitempty"`
	RestrictedGroups []string `json:"restricted_groups,omitempty"`
}

// TagService defines sharding tag operations. Sharding tags belong to the
// organization: every environment shares them.
type TagService interface {
	ListTags() (json.RawMessage, error)
	GetTag(tagID string) (json.RawMessage, error)
	CreateTag(tag NewTag) (json.RawMessage, error)
	DeleteTag(tagID string) error
}

// ListTags calls GET /management/organizations/{org}/configuration/tags.
func (s *service) ListTags() (json.RawMessage, error) {
	data, err := s.client.Get(s.orgV1("configuration/tags"))
	if err != nil {
		return nil, fmt.Errorf("tag list failed: %w", err)
	}

	return raw(data), nil
}

// GetTag calls GET .../configuration/tags/{tag}.
func (s *service) GetTag(tagID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.orgV1("configuration/tags/" + url.PathEscape(tagID)))
	if err != nil {
		return nil, err
	}

	return raw(data), nil
}

// CreateTag calls POST .../configuration/tags.
func (s *service) CreateTag(tag NewTag) (json.RawMessage, error) {
	data, err := s.client.Post(s.orgV1("configuration/tags"), tag)
	if err != nil {
		return nil, fmt.Errorf("tag creation failed: %w", err)
	}

	return raw(data), nil
}

// DeleteTag calls DELETE .../configuration/tags/{tag}.
func (s *service) DeleteTag(tagID string) error {
	if err := s.client.Delete(s.orgV1("configuration/tags/" + url.PathEscape(tagID))); err != nil {
		return fmt.Errorf("tag deletion failed: %w", err)
	}

	return nil
}
