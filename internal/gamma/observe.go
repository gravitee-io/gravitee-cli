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
	"gravitee.io/gctl/internal/redact"
)

// Analytics query kinds of {GAMMA}/observability/analytics and {V2}/analytics.
const (
	AnalyticsMeasures   = "measures"
	AnalyticsFacets     = "facets"
	AnalyticsTimeSeries = "time-series"
)

// AnalyticsKinds are the valid analytics query kinds.
var AnalyticsKinds = []string{AnalyticsMeasures, AnalyticsFacets, AnalyticsTimeSeries}

// ObserveService covers logs, traces, decisions, analytics, dashboards and
// custom metrics: the Gamma core {GAMMA}/observability routes and the
// management v2 analytics queries (owner: wp12-observe).
//
// Search and query routes are POSTs that read (SB-OBS-1, SEC-S2). Body
// shapes are from the 4.14.3 console library and the live spikes
// (spikes.md, WP12 lines).
type ObserveService interface {
	// ObservabilityCapabilities is GET {GAMMA}/observability/capabilities.
	ObservabilityCapabilities() ([]byte, error)
	// SearchLogs is POST {GAMMA}/observability/logs/search?page&perPage.
	SearchLogs(body any, opts ListOpts) (Page, error)
	// SearchLogsFirstPage is POST {GAMMA}/observability/logs/search with no
	// paging query: the server's first page (20 items on 4.14.3). With no
	// query the path is one the gctl-ro POST allow-list admits (ai explain).
	SearchLogsFirstPage(body any) ([]byte, error)
	// SearchEnvLogs is POST {V2}/logs/search with no paging query: the
	// environment-wide v4 connection log search, first page (10 items on
	// 4.14.3). A2A proxy requests are not in it on 4.14.3 (spike B1-1).
	SearchEnvLogs(body any) ([]byte, error)
	// GetLog is GET {GAMMA}/observability/logs/{requestId}?apiId=.
	GetLog(requestID, apiID string) ([]byte, error)
	// GetLogMessages is GET …/logs/{requestId}/messages?apiId=&page&perPage.
	GetLogMessages(requestID, apiID string, opts ListOpts) (Page, error)
	// GetDecision is GET …/logs/decisions/{eventId}?apiId=.
	GetDecision(eventID, apiID string) ([]byte, error)
	// SearchTraces is POST {GAMMA}/observability/traces/search?page&perPage.
	SearchTraces(body any, opts ListOpts) (Page, error)
	// GetTrace is GET …/traces/{traceId}?apiId=.
	GetTrace(traceID, apiID string) ([]byte, error)
	// TraceFilterDefinitions is GET …/traces/filters/definition.
	TraceFilterDefinitions() ([]byte, error)
	// TraceFilterValues is GET …/traces/filters/{name}/values?page&perPage.
	TraceFilterValues(name string, opts ListOpts) (Page, error)
	// AnalyticsDefinition is GET …/analytics/definition?apiType=.
	AnalyticsDefinition(apiType string) ([]byte, error)
	// AnalyticsQuery is POST …/analytics/{measures|facets|time-series}.
	AnalyticsQuery(kind string, body any) ([]byte, error)
	// V2AnalyticsQuery is POST {V2}/analytics/{measures|facets|time-series}.
	V2AnalyticsQuery(kind string, body any) ([]byte, error)
	// FilterDefinitions is GET …/filters/definition.
	FilterDefinitions() ([]byte, error)
	// FilterValues is GET …/filters/{name}/values?page&perPage.
	FilterValues(name string, opts ListOpts) (Page, error)
	// FilterValuesByName is GET …/filters/values?name=…&page&perPage. One
	// name per call: the server answers only the first of several name
	// parameters and ignores the rest (spike WP12-C5-1).
	FilterValuesByName(name string, opts ListOpts) (Page, error)
	// ResolveFilters is POST …/filters/resolve.
	ResolveFilters(body any) ([]byte, error)
	// ListDashboards is GET …/dashboards?module=&page&perPage.
	ListDashboards(module string, opts ListOpts) (Page, error)
	// GetDashboard is GET …/dashboards/{id}.
	GetDashboard(id string) ([]byte, error)
	// CreateDashboard is POST …/dashboards (the body carries the id).
	CreateDashboard(body any) ([]byte, error)
	// UpdateDashboard is PUT …/dashboards/{id} with If-Match: "<version>"
	// (428 without it, 412 on a stale version; SB-OBS-2).
	UpdateDashboard(id string, body any, version int) ([]byte, error)
	// DeleteDashboard is DELETE …/dashboards/{id}.
	DeleteDashboard(id string) error
	// ListMetricDefinitions is GET …/metric-definitions, with one origin
	// query value per origin (BUILT_IN, DISCOVERED, DECLARED; the server
	// ORs repeated values and refuses a comma list, spike WP12-C6-1).
	ListMetricDefinitions(origins []string) ([]byte, error)
	// GetMetricDefinition is GET …/metric-definitions/record?name= (SB-OBS-3).
	GetMetricDefinition(name string) ([]byte, error)
	// DeclareMetricDefinition is POST …/metric-definitions.
	DeclareMetricDefinition(body any) ([]byte, error)
	// SaveMetricDefinition is PUT …/metric-definitions/record?name=.
	SaveMetricDefinition(name string, body any) ([]byte, error)
	// DeleteMetricDefinition is DELETE …/metric-definitions/record?name=.
	DeleteMetricDefinition(name string) error
}

// obs is {GAMMA}/observability.
func (s *service) obs() *client.PathBuilder {
	return s.gamma().Lit("observability")
}

// ObservabilityCapabilities implements ObserveService.
func (s *service) ObservabilityCapabilities() ([]byte, error) {
	return s.get(s.obs().Lit("capabilities").Build())
}

// SearchLogs implements ObserveService.
func (s *service) SearchLogs(body any, opts ListOpts) (Page, error) {
	return s.observePostList(s.obs().Lit("logs", "search"), body, opts)
}

// SearchLogsFirstPage implements ObserveService.
func (s *service) SearchLogsFirstPage(body any) ([]byte, error) {
	path, err := s.obs().Lit("logs", "search").Build()

	return s.post(path, err, body)
}

// SearchEnvLogs implements ObserveService.
func (s *service) SearchEnvLogs(body any) ([]byte, error) {
	path, err := s.v2().Lit("logs", "search").Build()

	return s.post(path, err, body)
}

// GetLog implements ObserveService.
func (s *service) GetLog(requestID, apiID string) ([]byte, error) {
	return s.get(s.obs().Lit("logs").ID(requestID).Query("apiId", apiID).Build())
}

// GetLogMessages implements ObserveService.
func (s *service) GetLogMessages(requestID, apiID string, opts ListOpts) (Page, error) {
	return s.list(s.obs().Lit("logs").ID(requestID).Lit("messages"), AIMPage{}, opts, url.Values{"apiId": {apiID}})
}

// GetDecision implements ObserveService.
func (s *service) GetDecision(eventID, apiID string) ([]byte, error) {
	return s.get(s.obs().Lit("logs", "decisions").ID(eventID).Query("apiId", apiID).Build())
}

// SearchTraces implements ObserveService.
func (s *service) SearchTraces(body any, opts ListOpts) (Page, error) {
	return s.observePostList(s.obs().Lit("traces", "search"), body, opts)
}

// GetTrace implements ObserveService.
func (s *service) GetTrace(traceID, apiID string) ([]byte, error) {
	return s.get(s.obs().Lit("traces").ID(traceID).Query("apiId", apiID).Build())
}

// TraceFilterDefinitions implements ObserveService.
func (s *service) TraceFilterDefinitions() ([]byte, error) {
	return s.get(s.obs().Lit("traces", "filters", "definition").Build())
}

// TraceFilterValues implements ObserveService.
func (s *service) TraceFilterValues(name string, opts ListOpts) (Page, error) {
	return s.list(s.obs().Lit("traces", "filters").ID(name).Lit("values"), AIMPage{}, opts, url.Values{})
}

// AnalyticsDefinition implements ObserveService.
func (s *service) AnalyticsDefinition(apiType string) ([]byte, error) {
	return s.get(s.obs().Lit("analytics", "definition").Query("apiType", apiType).Build())
}

// AnalyticsQuery implements ObserveService. kind must be one of
// AnalyticsKinds; the caller validates it (it is a constant path segment).
func (s *service) AnalyticsQuery(kind string, body any) ([]byte, error) {
	path, err := s.obs().Lit("analytics").ID(kind).Build()

	return s.post(path, err, body)
}

// V2AnalyticsQuery implements ObserveService.
func (s *service) V2AnalyticsQuery(kind string, body any) ([]byte, error) {
	path, err := s.v2().Lit("analytics").ID(kind).Build()

	return s.post(path, err, body)
}

// FilterDefinitions implements ObserveService.
func (s *service) FilterDefinitions() ([]byte, error) {
	return s.get(s.obs().Lit("filters", "definition").Build())
}

// FilterValues implements ObserveService.
func (s *service) FilterValues(name string, opts ListOpts) (Page, error) {
	return s.list(s.obs().Lit("filters").ID(name).Lit("values"), AIMPage{}, opts, url.Values{})
}

// FilterValuesByName implements ObserveService.
func (s *service) FilterValuesByName(name string, opts ListOpts) (Page, error) {
	if err := client.ValidateID(name); err != nil {
		return Page{}, err
	}

	return s.list(s.obs().Lit("filters", "values"), AIMPage{}, opts, url.Values{"name": {name}})
}

// ResolveFilters implements ObserveService.
func (s *service) ResolveFilters(body any) ([]byte, error) {
	path, err := s.obs().Lit("filters", "resolve").Build()

	return s.post(path, err, body)
}

// ListDashboards implements ObserveService.
func (s *service) ListDashboards(module string, opts ListOpts) (Page, error) {
	extra := url.Values{}
	if module != "" {
		extra.Set("module", module)
	}

	return s.list(s.obs().Lit("dashboards"), AIMPage{}, opts, extra)
}

// GetDashboard implements ObserveService.
func (s *service) GetDashboard(id string) ([]byte, error) {
	return s.get(s.obs().Lit("dashboards").ID(id).Build())
}

// CreateDashboard implements ObserveService.
func (s *service) CreateDashboard(body any) ([]byte, error) {
	path, err := s.obs().Lit("dashboards").Build()

	return s.post(path, err, body)
}

// UpdateDashboard implements ObserveService.
func (s *service) UpdateDashboard(id string, body any, version int) ([]byte, error) {
	path, err := s.obs().Lit("dashboards").ID(id).Build()

	return s.putIfMatch(path, err, body, `"`+strconv.Itoa(version)+`"`)
}

// DeleteDashboard implements ObserveService.
func (s *service) DeleteDashboard(id string) error {
	return s.observeDelete(s.obs().Lit("dashboards").ID(id).Build())
}

// ListMetricDefinitions implements ObserveService.
func (s *service) ListMetricDefinitions(origins []string) ([]byte, error) {
	path, err := s.obs().Lit("metric-definitions").Build()
	if err == nil && len(origins) > 0 {
		path += "?" + url.Values{"origin": origins}.Encode()
	}

	return s.get(path, err)
}

// metricRecord is …/metric-definitions/record?name=<name>. The name is a
// query value (url-encoded), never a path segment.
func (s *service) metricRecord(name string) (string, error) {
	if err := client.ValidateID(name); err != nil {
		return "", err
	}

	return s.obs().Lit("metric-definitions", "record").Query("name", name).Build()
}

// GetMetricDefinition implements ObserveService.
func (s *service) GetMetricDefinition(name string) ([]byte, error) {
	return s.get(s.metricRecord(name))
}

// DeclareMetricDefinition implements ObserveService.
func (s *service) DeclareMetricDefinition(body any) ([]byte, error) {
	path, err := s.obs().Lit("metric-definitions").Build()

	return s.post(path, err, body)
}

// SaveMetricDefinition implements ObserveService.
func (s *service) SaveMetricDefinition(name string, body any) ([]byte, error) {
	path, err := s.metricRecord(name)

	return s.observePut(path, err, body)
}

// DeleteMetricDefinition implements ObserveService.
func (s *service) DeleteMetricDefinition(name string) error {
	return s.observeDelete(s.metricRecord(name))
}

// observePut performs a PUT and redacts the response (wp12 areas).
func (s *service) observePut(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	if len(resp) == 0 {
		return resp, nil
	}

	return redact.JSON(resp)
}

// observePost is post that also accepts an empty answer (204 actions).
func (s *service) observePost(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Post(path, body)
	if err != nil {
		return nil, err
	}

	if len(resp) == 0 {
		return resp, nil
	}

	return redact.JSON(resp)
}

// observeDelete performs a DELETE (wp12 areas).
func (s *service) observeDelete(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

// observePostList pages a POST search ({data,pagination}): the paging
// parameters travel in the query, the search in the body.
func (s *service) observePostList(base *client.PathBuilder, body any, opts ListOpts) (Page, error) {
	path, err := base.Build()
	if err != nil {
		return Page{}, err
	}

	fetch := func(q url.Values) ([]byte, error) {
		resp, err := s.client.Post(path+"?"+q.Encode(), body)
		if err != nil {
			return nil, err
		}

		return redact.JSON(resp)
	}

	if opts.All {
		return FetchAll(fetch, AIMPage{}, FetchAllPerPage, FetchAllCap)
	}

	return ListPage(fetch, AIMPage{}, max(opts.Page, 1), max(opts.PerPage, 1))
}
