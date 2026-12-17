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

// ListInstancesParams holds parameters for listing gateway instances.
// Page is 1-based here; the server's page is 0-based.
type ListInstancesParams struct {
	IncludeStopped bool
	Page           int
	PerPage        int
}

// InstanceService defines gateway instance operations.
type InstanceService interface {
	ListInstances(params ListInstancesParams) (*PaginatedResponse, error)
	GetInstance(eventID string) (json.RawMessage, error)
}

// instancePage is the v1 page shape: {content, pageNumber (0-based),
// pageElements, totalElements}.
type instancePage struct {
	Content       []json.RawMessage `json:"content"`
	PageNumber    int               `json:"pageNumber"`
	PageElements  int               `json:"pageElements"`
	TotalElements int               `json:"totalElements"`
}

// ListInstances calls GET /management/organizations/{org}/environments/{env}/instances
// and returns the page in the house {data, pagination} shape (1-based).
func (s *service) ListInstances(p ListInstancesParams) (*PaginatedResponse, error) {
	page := p.Page
	if page < 1 {
		page = 1
	}

	q := url.Values{}
	q.Set("includeStopped", fmt.Sprint(p.IncludeStopped))
	q.Set("page", fmt.Sprint(page-1))
	q.Set("size", fmt.Sprint(p.PerPage))

	data, err := s.client.Get(s.v1("instances?" + q.Encode()))
	if err != nil {
		return nil, fmt.Errorf("instance list failed: %w", err)
	}

	var ip instancePage
	if err := json.Unmarshal(data, &ip); err != nil {
		return nil, fmt.Errorf("failed to parse instance list: %w", err)
	}

	pageCount := 0
	if p.PerPage > 0 {
		pageCount = (ip.TotalElements + p.PerPage - 1) / p.PerPage
	}

	if ip.Content == nil {
		ip.Content = []json.RawMessage{}
	}

	return &PaginatedResponse{
		Data: ip.Content,
		Pagination: Pagination{
			Page: ip.PageNumber + 1, PerPage: p.PerPage, PageCount: pageCount,
			TotalCount: ip.TotalElements, PageItemsCount: len(ip.Content),
		},
	}, nil
}

// GetInstance calls GET .../instances/{eventId}. The server keys an instance
// by the id of its start event (the "event" field of a list item), not by
// the gateway id.
func (s *service) GetInstance(eventID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.v1("instances/" + url.PathEscape(eventID)))
	if err != nil {
		return nil, err
	}

	return raw(data), nil
}
