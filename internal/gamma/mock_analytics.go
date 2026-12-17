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

// MockAnalytics is the test double for AnalyticsService.
type MockAnalytics struct {
	RequestsCountFunc func(id string, from, to int64) ([]byte, error)
	StatusRangesFunc  func(id string, from, to int64) ([]byte, error)
}

// RequestsCount implements AnalyticsService.
func (m *MockAnalytics) RequestsCount(id string, from, to int64) ([]byte, error) {
	if m.RequestsCountFunc == nil {
		return nil, errNotMocked
	}

	return m.RequestsCountFunc(id, from, to)
}

// StatusRanges implements AnalyticsService.
func (m *MockAnalytics) StatusRanges(id string, from, to int64) ([]byte, error) {
	if m.StatusRangesFunc == nil {
		return nil, errNotMocked
	}

	return m.StatusRangesFunc(id, from, to)
}
