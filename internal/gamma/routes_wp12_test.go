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
	"testing"

	"gravitee.io/gctl/internal/client"
)

// Route probes of the wp12-observe areas (observe, approval, esm): every
// service method is called once; routes-used/<area>.txt pins the set.
func init() {
	one := ListOpts{Page: 1, PerPage: 1}

	registerRouteProbe("observe", func(s Service) {
		_, _ = s.ObservabilityCapabilities()
		_, _ = s.SearchLogs(map[string]any{}, one)
		_, _ = s.SearchLogsFirstPage(map[string]any{})
		_, _ = s.SearchEnvLogs(map[string]any{})
		_, _ = s.GetLog(probeID, "api")
		_, _ = s.GetLogMessages(probeID, "api", one)
		_, _ = s.GetDecision(probeID, "api")
		_, _ = s.SearchTraces(map[string]any{}, one)
		_, _ = s.GetTrace(probeID, "api")
		_, _ = s.TraceFilterDefinitions()
		_, _ = s.TraceFilterValues(probeID, one)
		_, _ = s.AnalyticsDefinition("LLM")
		for _, k := range AnalyticsKinds {
			_, _ = s.AnalyticsQuery(k, map[string]any{})
			_, _ = s.V2AnalyticsQuery(k, map[string]any{})
		}
		_, _ = s.FilterDefinitions()
		_, _ = s.FilterValues(probeID, one)
		_, _ = s.FilterValuesByName("A", one)
		_, _ = s.ResolveFilters(map[string]any{})
		_, _ = s.ListDashboards("aim", one)
		_, _ = s.GetDashboard(probeID)
		_, _ = s.CreateDashboard(map[string]any{})
		_, _ = s.UpdateDashboard(probeID, map[string]any{}, 1)
		_ = s.DeleteDashboard(probeID)
		_, _ = s.ListMetricDefinitions(nil)
		_, _ = s.ListMetricDefinitions([]string{"DECLARED"})
		_, _ = s.GetMetricDefinition("custom.x")
		_, _ = s.DeclareMetricDefinition(map[string]any{})
		_, _ = s.SaveMetricDefinition("custom.x", map[string]any{})
		_ = s.DeleteMetricDefinition("custom.x")
	})

	registerRouteProbe("approval", func(s Service) {
		q := ApprovalQuery{Status: []string{"PENDING"}}
		_, _ = s.ListApprovals(q, one)
		_, _ = s.GetApproval(probeID)
		_, _ = s.ExportApprovals(q)
		_, _ = s.DecideApproval(probeID, map[string]any{})
		_, _ = s.EndApproval(probeID)
		_, _ = s.ListApprovalRules("x", one)
		_, _ = s.GetApprovalRule(probeID)
		_, _ = s.ApprovalRuleCapabilities()
		for _, w := range []string{RuleInfoCatalogTools, RuleInfoSavedNotifications} {
			_, _ = s.ListApprovalRuleInfo(w, one)
		}
		_, _ = s.CreateApprovalRule(map[string]any{})
		_, _ = s.UpdateApprovalRule(probeID, map[string]any{})
		_ = s.DeleteApprovalRule(probeID)
		_, _ = s.ListApprovalNotifications(one)
		_, _ = s.GetApprovalNotification(probeID)
		_, _ = s.ApprovalNotificationCapabilities()
		_, _ = s.CreateApprovalNotification(map[string]any{})
		_, _ = s.UpdateApprovalNotification(probeID, map[string]any{})
		_ = s.DeleteApprovalNotification(probeID)
	})

	registerRouteProbe("esm", func(s Service) {
		_, _ = s.ListESMConnections("x", one)
		_, _ = s.GetESMConnection(probeID)
		_, _ = s.ESMConnectionSchema("CLUSTER")
		_, _ = s.ESMConnectionPermissions(probeID)
		_, _ = s.CreateESMConnection(map[string]any{})
		_, _ = s.UpdateESMConnection(probeID, map[string]any{})
		_ = s.DeleteESMConnection(probeID)
		_, _ = s.TestESMConnection(map[string]any{})
		_, _ = s.ListESMMembers(probeID)
		_, _ = s.AddESMMember(probeID, map[string]any{})
		_, _ = s.UpdateESMMember(probeID, probeID, map[string]any{})
		_ = s.RemoveESMMember(probeID, probeID)
		_, _ = s.TransferESMOwnership(probeID, map[string]any{})
		_, _ = s.ListESMGroups(probeID)
		_, _ = s.AddESMGroup(probeID, map[string]any{})
		_, _ = s.UpdateESMGroup(probeID, probeID, map[string]any{})
		_ = s.RemoveESMGroup(probeID, probeID)
		for op := range ESMExplorerOps {
			_, _ = s.ESMExplore(op, map[string]any{})
		}
		_, _ = s.ESMBrowseMessages(map[string]any{}, 10)
		for op := range ESMPagedOps {
			_, _ = s.ESMExplorePage(op, map[string]any{}, one)
		}
	})
}

func TestUpdateDashboardSendsTheVersionAsIfMatch(t *testing.T) {
	c := &etagClient{FakeClient: &client.FakeClient{}}

	if _, err := testService(c).UpdateDashboard("dash-1", map[string]any{"title": "t"}, 7); err != nil {
		t.Fatal(err)
	}

	if c.etag != `"7"` {
		t.Fatalf("If-Match %q, want \"7\"", c.etag)
	}

	// A client without If-Match support cannot update a dashboard: the
	// plain PUT is never sent.
	put := false
	plain := struct{ client.GraviteeClient }{&client.FakeClient{PutFunc: func(string, any) ([]byte, error) {
		put = true

		return []byte(`{}`), nil
	}}}

	if _, err := testService(plain).UpdateDashboard("dash-1", map[string]any{}, 1); err == nil || put {
		t.Fatalf("a client without If-Match must be refused (err %v, plain PUT sent %v)", err, put)
	}
}
