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
	"encoding/json"
	"net/url"
)

// Phase-1b page adapters (07 §3.2, wp11-platform P0).

// ItemsPage: AIM identity lists {items,page,perPage,total} and the edge API
// search {items,matchingApis,truncated}. 1-based request. The total is
// "total", or "matchingApis" when the surface reports that instead.
type ItemsPage struct{}

// Query implements Adapter.
func (ItemsPage) Query(p, n int) url.Values { return pageQuery(max(p, 1), n) }

// Paged implements Adapter.
func (ItemsPage) Paged() bool { return true }

// Decode implements Adapter.
func (ItemsPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Items        []json.RawMessage `json:"items"`
		Total        *int              `json:"total"`
		MatchingAPIs *int              `json:"matchingApis"`
		PerPage      int               `json:"perPage"`
	}

	err := decode(body, &env)

	total := 0

	switch {
	case env.Total != nil:
		total = *env.Total
	case env.MatchingAPIs != nil:
		total = *env.MatchingAPIs
	}

	return env.Items, total, env.PerPage, err
}

// AuditPage: AIM deployable audit, metadata and alert events
// {data,page,perPage,totalCount,pageCount}. 1-based request (VERIFIED live:
// page=0 is served as page 1, WP11 spikes).
type AuditPage struct{}

// Query implements Adapter.
func (AuditPage) Query(p, n int) url.Values { return pageQuery(max(p, 1), n) }

// Paged implements Adapter.
func (AuditPage) Paged() bool { return true }

// Decode implements Adapter.
func (AuditPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Data       []json.RawMessage `json:"data"`
		TotalCount int               `json:"totalCount"`
		PerPage    int               `json:"perPage"`
	}

	err := decode(body, &env)

	return env.Data, env.TotalCount, env.PerPage, err
}
