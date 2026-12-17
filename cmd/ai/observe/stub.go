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

// Package observe holds `gctl ai observe` (wp12-observe): request logs,
// GAPL authorization decisions, traces, analytics queries, LLM token usage,
// filters, dashboards and custom metric definitions.
package observe

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewObserveCmd builds the group. Every 07 §16.1 leaf is built (`dashboard
// update` sends If-Match through client.IfMatchClient, SB-OBS-2).
func NewObserveCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("observe", "Search logs, traces, decisions and analytics; manage dashboards and metrics")
	aicmd.ROHelp(cmd, "Search logs, traces, decisions and analytics", "")

	cmd.AddCommand(
		newCapabilitiesCmd(f),
		newLogsCmd(f),
		newDecisionsCmd(f),
		newDecisionCmd(f),
		newTokensCmd(f),
		subgroup("log", "Show request logs", "", newLogGetCmd(f), newLogMessagesCmd(f)),
		subgroup("trace", "Search and show traces", "", newTraceSearchCmd(f), newTraceGetCmd(f), newTraceFiltersCmd(f)),
		subgroup("analytics", "Query analytics", "", newAnalyticsDefinitionCmd(f), newAnalyticsQueryCmd(f)),
		subgroup("filter", "Browse and resolve observability filters", "",
			newFilterListCmd(f), newFilterValuesCmd(f), newFilterResolveCmd(f)),
		subgroup("dashboard", "Manage dashboards", "Browse dashboards",
			newDashboardListCmd(f), newDashboardGetCmd(f), newDashboardCreateCmd(f), newDashboardUpdateCmd(f),
			newDashboardDeleteCmd(f)),
		subgroup("metric", "Manage custom metrics", "Browse custom metrics",
			newMetricListCmd(f), newMetricGetCmd(f), newMetricDeclareCmd(f), newMetricUpdateCmd(f), newMetricDeleteCmd(f)),
	)

	return cmd
}

// subgroup builds an intermediate group with its read-only help.
func subgroup(name, short, roShort string, leaves ...*cobra.Command) *cobra.Command {
	g := aicmd.GroupCmd(name, short)
	if roShort != "" {
		aicmd.ROHelp(g, roShort, "")
	}

	g.AddCommand(leaves...)

	return g
}
