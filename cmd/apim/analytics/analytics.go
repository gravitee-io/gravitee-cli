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

package analytics

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

// analyticsLong points at the gateway latency split of the ai analytics.
const analyticsLong = "Get the analytics of one API (management API v2, GET apis/{apiId}/analytics).\n\n" +
	"To split the time the gateway adds from the time the backend takes, query the gateway metrics with " +
	"'gctl ai observe analytics query' (second example): HTTP_GATEWAY_LATENCY is the gateway's own time, " +
	"HTTP_ENDPOINT_RESPONSE_TIME the backend's as the gateway sees it, HTTP_GATEWAY_RESPONSE_TIME their " +
	"total. They are whole milliseconds (1 ms resolution) and offer AVG, MIN, MAX, P90, P95 and P99, but no P50.\n\n" +
	"Gateway overhead of a load test: query HTTP_GATEWAY_LATENCY over the test window (third example) rather than " +
	"subtracting a direct-call baseline from the client's timings, which mixes in network and client noise. Per " +
	"request, 'gctl apim log get' shows gatewayLatency and endpointResponseTime."

const analyticsExample = `  gctl apim analytics --api /my/api --type COUNT --from 1711497600000 --to 1711584000000

  # Gateway latency vs backend response time (no P50; 1 ms resolution)
  gctl ai observe analytics query --type measures --api <apiId> --since 1h \
    --metric HTTP_GATEWAY_LATENCY:AVG,P90,P99,MAX --metric HTTP_ENDPOINT_RESPONSE_TIME:AVG,P90,P99,MAX

  # Gateway overhead during a 15-minute load test: the gateway's own p95 and p99
  gctl ai observe analytics query --type measures --api <apiId> --since 15m \
    --metric HTTP_GATEWAY_LATENCY:P95,P99,MAX --metric HTTP_ENDPOINT_RESPONSE_TIME:P95,P99`

// NewAnalyticsCmd creates the analytics command.
func NewAnalyticsCmd(f *factory.Factory) *cobra.Command {
	var (
		apiID        string
		aggregations string
		field        string
		analytType   string
		ranges       string
		order        string
		query        string
		terms        []string
		from         int64
		to           int64
		interval     int64
		size         int
	)

	cmd := &cobra.Command{
		Use:     "analytics --api <apiId>",
		Short:   "Get API analytics",
		Long:    analyticsLong,
		Example: analyticsExample,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			resolvedID, err := f.APIM().ResolveAPI(apiID)
			if err != nil {
				return err
			}

			data, err := f.APIM().GetAPIAnalytics(resolvedID, apim.AnalyticsParams{
				Terms:        terms,
				Field:        field,
				Type:         analytType,
				Ranges:       ranges,
				Aggregations: aggregations,
				Order:        order,
				Query:        query,
				From:         from,
				To:           to,
				Interval:     interval,
				Size:         size,
			})
			if err != nil {
				return err
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			return p.PrintDetail(data)
		},
	}

	cmdutil.AddOutputFlags(cmd, f)
	cmdutil.AddAPIFlag(cmd, &apiID)
	cmd.Flags().Int64Var(&from, "from", 0, "Start timestamp (epoch millis, required)")
	cmd.Flags().Int64Var(&to, "to", 0, "End timestamp (epoch millis, required)")
	cmd.Flags().Int64Var(&interval, "interval", 0, "Interval in milliseconds")
	cmd.Flags().StringVar(&field, "field", "", "Aggregation field")
	cmd.Flags().StringVar(&analytType, "type", "", "Analytics type: STATS, COUNT, HISTOGRAM, GROUP_BY")
	cmd.Flags().IntVar(&size, "size", 0, "Result set size")
	cmd.Flags().StringVar(&ranges, "ranges", "", "Aggregation ranges (e.g. 100:199;200:299)")
	cmd.Flags().StringVar(&aggregations, "aggregations", "", "Aggregations (e.g. avg:response-time)")
	cmd.Flags().StringVar(&order, "order", "", "Sort order")
	cmd.Flags().StringVar(&query, "query", "", "Custom search query")
	cmd.Flags().StringArrayVar(&terms, "terms", nil, "Filters (e.g. plan-id:xyz)")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")

	return cmd
}
