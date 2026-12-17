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

// MockObserve is the test double for ObserveService. An unset func field makes the
// method fail with errNotMocked.
type MockObserve struct {
	ObservabilityCapabilitiesFunc func() ([]byte, error)
	SearchLogsFunc                func(body any, opts ListOpts) (Page, error)
	SearchLogsFirstPageFunc       func(body any) ([]byte, error)
	SearchEnvLogsFunc             func(body any) ([]byte, error)
	GetLogFunc                    func(requestID, apiID string) ([]byte, error)
	GetLogMessagesFunc            func(requestID, apiID string, opts ListOpts) (Page, error)
	GetDecisionFunc               func(eventID, apiID string) ([]byte, error)
	SearchTracesFunc              func(body any, opts ListOpts) (Page, error)
	GetTraceFunc                  func(traceID, apiID string) ([]byte, error)
	TraceFilterDefinitionsFunc    func() ([]byte, error)
	TraceFilterValuesFunc         func(name string, opts ListOpts) (Page, error)
	AnalyticsDefinitionFunc       func(apiType string) ([]byte, error)
	AnalyticsQueryFunc            func(kind string, body any) ([]byte, error)
	V2AnalyticsQueryFunc          func(kind string, body any) ([]byte, error)
	FilterDefinitionsFunc         func() ([]byte, error)
	FilterValuesFunc              func(name string, opts ListOpts) (Page, error)
	FilterValuesByNameFunc        func(name string, opts ListOpts) (Page, error)
	ResolveFiltersFunc            func(body any) ([]byte, error)
	ListDashboardsFunc            func(module string, opts ListOpts) (Page, error)
	GetDashboardFunc              func(id string) ([]byte, error)
	CreateDashboardFunc           func(body any) ([]byte, error)
	UpdateDashboardFunc           func(id string, body any, version int) ([]byte, error)
	DeleteDashboardFunc           func(id string) error
	ListMetricDefinitionsFunc     func(origins []string) ([]byte, error)
	GetMetricDefinitionFunc       func(name string) ([]byte, error)
	DeclareMetricDefinitionFunc   func(body any) ([]byte, error)
	SaveMetricDefinitionFunc      func(name string, body any) ([]byte, error)
	DeleteMetricDefinitionFunc    func(name string) error
}

// ObservabilityCapabilities implements ObserveService.
func (m *MockObserve) ObservabilityCapabilities() ([]byte, error) {
	if m.ObservabilityCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.ObservabilityCapabilitiesFunc()
}

// SearchLogs implements ObserveService.
func (m *MockObserve) SearchLogs(body any, opts ListOpts) (Page, error) {
	if m.SearchLogsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.SearchLogsFunc(body, opts)
}

// SearchLogsFirstPage implements ObserveService.
func (m *MockObserve) SearchLogsFirstPage(body any) ([]byte, error) {
	if m.SearchLogsFirstPageFunc == nil {
		return nil, errNotMocked
	}

	return m.SearchLogsFirstPageFunc(body)
}

// SearchEnvLogs implements ObserveService.
func (m *MockObserve) SearchEnvLogs(body any) ([]byte, error) {
	if m.SearchEnvLogsFunc == nil {
		return nil, errNotMocked
	}

	return m.SearchEnvLogsFunc(body)
}

// GetLog implements ObserveService.
func (m *MockObserve) GetLog(requestID, apiID string) ([]byte, error) {
	if m.GetLogFunc == nil {
		return nil, errNotMocked
	}

	return m.GetLogFunc(requestID, apiID)
}

// GetLogMessages implements ObserveService.
func (m *MockObserve) GetLogMessages(requestID, apiID string, opts ListOpts) (Page, error) {
	if m.GetLogMessagesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.GetLogMessagesFunc(requestID, apiID, opts)
}

// GetDecision implements ObserveService.
func (m *MockObserve) GetDecision(eventID, apiID string) ([]byte, error) {
	if m.GetDecisionFunc == nil {
		return nil, errNotMocked
	}

	return m.GetDecisionFunc(eventID, apiID)
}

// SearchTraces implements ObserveService.
func (m *MockObserve) SearchTraces(body any, opts ListOpts) (Page, error) {
	if m.SearchTracesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.SearchTracesFunc(body, opts)
}

// GetTrace implements ObserveService.
func (m *MockObserve) GetTrace(traceID, apiID string) ([]byte, error) {
	if m.GetTraceFunc == nil {
		return nil, errNotMocked
	}

	return m.GetTraceFunc(traceID, apiID)
}

// TraceFilterDefinitions implements ObserveService.
func (m *MockObserve) TraceFilterDefinitions() ([]byte, error) {
	if m.TraceFilterDefinitionsFunc == nil {
		return nil, errNotMocked
	}

	return m.TraceFilterDefinitionsFunc()
}

// TraceFilterValues implements ObserveService.
func (m *MockObserve) TraceFilterValues(name string, opts ListOpts) (Page, error) {
	if m.TraceFilterValuesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.TraceFilterValuesFunc(name, opts)
}

// AnalyticsDefinition implements ObserveService.
func (m *MockObserve) AnalyticsDefinition(apiType string) ([]byte, error) {
	if m.AnalyticsDefinitionFunc == nil {
		return nil, errNotMocked
	}

	return m.AnalyticsDefinitionFunc(apiType)
}

// AnalyticsQuery implements ObserveService.
func (m *MockObserve) AnalyticsQuery(kind string, body any) ([]byte, error) {
	if m.AnalyticsQueryFunc == nil {
		return nil, errNotMocked
	}

	return m.AnalyticsQueryFunc(kind, body)
}

// V2AnalyticsQuery implements ObserveService.
func (m *MockObserve) V2AnalyticsQuery(kind string, body any) ([]byte, error) {
	if m.V2AnalyticsQueryFunc == nil {
		return nil, errNotMocked
	}

	return m.V2AnalyticsQueryFunc(kind, body)
}

// FilterDefinitions implements ObserveService.
func (m *MockObserve) FilterDefinitions() ([]byte, error) {
	if m.FilterDefinitionsFunc == nil {
		return nil, errNotMocked
	}

	return m.FilterDefinitionsFunc()
}

// FilterValues implements ObserveService.
func (m *MockObserve) FilterValues(name string, opts ListOpts) (Page, error) {
	if m.FilterValuesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.FilterValuesFunc(name, opts)
}

// FilterValuesByName implements ObserveService.
func (m *MockObserve) FilterValuesByName(name string, opts ListOpts) (Page, error) {
	if m.FilterValuesByNameFunc == nil {
		return Page{}, errNotMocked
	}

	return m.FilterValuesByNameFunc(name, opts)
}

// ResolveFilters implements ObserveService.
func (m *MockObserve) ResolveFilters(body any) ([]byte, error) {
	if m.ResolveFiltersFunc == nil {
		return nil, errNotMocked
	}

	return m.ResolveFiltersFunc(body)
}

// ListDashboards implements ObserveService.
func (m *MockObserve) ListDashboards(module string, opts ListOpts) (Page, error) {
	if m.ListDashboardsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListDashboardsFunc(module, opts)
}

// GetDashboard implements ObserveService.
func (m *MockObserve) GetDashboard(id string) ([]byte, error) {
	if m.GetDashboardFunc == nil {
		return nil, errNotMocked
	}

	return m.GetDashboardFunc(id)
}

// CreateDashboard implements ObserveService.
func (m *MockObserve) CreateDashboard(body any) ([]byte, error) {
	if m.CreateDashboardFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateDashboardFunc(body)
}

// UpdateDashboard implements ObserveService.
func (m *MockObserve) UpdateDashboard(id string, body any, version int) ([]byte, error) {
	if m.UpdateDashboardFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateDashboardFunc(id, body, version)
}

// DeleteDashboard implements ObserveService.
func (m *MockObserve) DeleteDashboard(id string) error {
	if m.DeleteDashboardFunc == nil {
		return errNotMocked
	}

	return m.DeleteDashboardFunc(id)
}

// ListMetricDefinitions implements ObserveService.
func (m *MockObserve) ListMetricDefinitions(origins []string) ([]byte, error) {
	if m.ListMetricDefinitionsFunc == nil {
		return nil, errNotMocked
	}

	return m.ListMetricDefinitionsFunc(origins)
}

// GetMetricDefinition implements ObserveService.
func (m *MockObserve) GetMetricDefinition(name string) ([]byte, error) {
	if m.GetMetricDefinitionFunc == nil {
		return nil, errNotMocked
	}

	return m.GetMetricDefinitionFunc(name)
}

// DeclareMetricDefinition implements ObserveService.
func (m *MockObserve) DeclareMetricDefinition(body any) ([]byte, error) {
	if m.DeclareMetricDefinitionFunc == nil {
		return nil, errNotMocked
	}

	return m.DeclareMetricDefinitionFunc(body)
}

// SaveMetricDefinition implements ObserveService.
func (m *MockObserve) SaveMetricDefinition(name string, body any) ([]byte, error) {
	if m.SaveMetricDefinitionFunc == nil {
		return nil, errNotMocked
	}

	return m.SaveMetricDefinitionFunc(name, body)
}

// DeleteMetricDefinition implements ObserveService.
func (m *MockObserve) DeleteMetricDefinition(name string) error {
	if m.DeleteMetricDefinitionFunc == nil {
		return errNotMocked
	}

	return m.DeleteMetricDefinitionFunc(name)
}
