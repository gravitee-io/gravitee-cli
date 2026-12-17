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

import "strconv"

// AnalyticsService reads traffic numbers from management v2 analytics, never
// from AIM /stats, which under-counts (D10, 05 F17).
type AnalyticsService interface {
	// RequestsCount is GET {V2}/apis/{id}/analytics/requests-count?from&to (epoch ms).
	RequestsCount(id string, from, to int64) ([]byte, error)
	// StatusRanges is GET {V2}/apis/{id}/analytics/response-status-ranges?from&to.
	StatusRanges(id string, from, to int64) ([]byte, error)
}

// RequestsCount implements AnalyticsService.
func (s *service) RequestsCount(id string, from, to int64) ([]byte, error) {
	return s.get(s.v2().Lit("apis").ID(id).Lit("analytics", "requests-count").
		Query("from", strconv.FormatInt(from, 10)).Query("to", strconv.FormatInt(to, 10)).Build())
}

// StatusRanges implements AnalyticsService.
func (s *service) StatusRanges(id string, from, to int64) ([]byte, error) {
	return s.get(s.v2().Lit("apis").ID(id).Lit("analytics", "response-status-ranges").
		Query("from", strconv.FormatInt(from, 10)).Query("to", strconv.FormatInt(to, 10)).Build())
}
