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

package observe

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

func newCapabilitiesCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "capabilities",
		Short:   "Show the observability capabilities",
		Long:    "Show which observability features the token may use (logs, traces, dashboards read and write).",
		Example: `  gctl ai observe capabilities -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			data, err := f.AI().ObservabilityCapabilities()
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

// apiScoped registers the --api flag that scopes a detail read (the server
// answers 400 observability.log.scope.missing without it, SB-OBS-1).
func apiScoped(cmd *cobra.Command, api *string) {
	cmd.Flags().StringVar(api, "api", "", "The API id the record belongs to (required)")
	_ = cmd.MarkFlagRequired("api")
}

func newLogGetCmd(f *factory.Factory) *cobra.Command {
	var api string

	cmd := &cobra.Command{
		Use:   "get <requestId>",
		Short: "Show a request log",
		Long: "Show one request log with its details. Headers and payloads are redacted: secret-named headers are " +
			"masked and bearer tokens, JWTs and credentials in URLs are replaced in any text.",
		Example: `  gctl ai observe log get <requestId> --api <apiId> -o json`,
		Args:    aicmd.ExactArgs("requestId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetLog(args[0], api)
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	apiScoped(cmd, &api)
	cmdmeta.UntrustedOutputFields(cmd, "request", "response", "uri", "message")

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newLogMessagesCmd(f *factory.Factory) *cobra.Command {
	var (
		api  string
		page aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "messages <requestId>",
		Short: "Show the messages of a request log",
		Long: "List the messages of one request log (message APIs). Payloads are redacted. The server answers an " +
			"unknown request id with an empty list: when the list is empty the log itself is read, and an unknown " +
			"request (for this --api) is exit 5.",
		Example: `  gctl ai observe log messages <requestId> --api <apiId> -o json`,
		Args:    aicmd.ExactArgs("requestId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().GetLogMessages(args[0], api, leaf.PageFlags(page))
			if err != nil {
				return err
			}

			if p.TotalCount == 0 {
				if err := logExists(f, args[0], api); err != nil {
					return err
				}
			}

			return leaf.PrintPage(f, p, []aicmd.Column{
				leaf.Col("id", "id"), leaf.Col("time", "timestamp"), leaf.Col("operation", "operation"),
			})
		},
	}

	apiScoped(cmd, &api)
	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.UntrustedOutputFields(cmd, "payload", "headers")

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

// logExists turns an empty messages answer for an unknown request into exit
// 5: GET …/logs/{requestId}/messages answers 200 with no messages for any
// id, while GET …/logs/{requestId} answers 404 (spike WP12-R2S5). Another
// error of that read keeps the (empty) answer.
func logExists(f *factory.Factory, requestID, api string) error {
	_, err := f.AI().GetLog(requestID, api)
	if !leaf.IsNotFound(err) {
		return nil
	}

	return clierr.Classify(err).WithHint("'gctl ai observe logs --api " + clierr.Sanitize(api) + "' lists the request ids of that API")
}

func newDecisionCmd(f *factory.Factory) *cobra.Command {
	var api string

	cmd := &cobra.Command{
		Use:   "decision <eventId>",
		Short: "Show one authorization decision",
		Long: "Show one GAPL authorization decision record (authz.eventId from 'observe decisions'): subject, " +
			"action, resource, decision, matched rules and reasons.",
		Example: `  gctl ai observe decision <eventId> --api <apiId> -o json`,
		Args:    aicmd.ExactArgs("eventId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetDecision(args[0], api)
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	apiScoped(cmd, &api)
	cmdmeta.UntrustedOutputFields(cmd, "additionalMetrics", "authz.reasons")

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newTraceGetCmd(f *factory.Factory) *cobra.Command {
	var api string

	cmd := &cobra.Command{
		Use:     "get <traceId>",
		Short:   "Show a trace",
		Long:    "Show one trace with its spans, attributes and payload logs (redacted).",
		Example: `  gctl ai observe trace get <traceId> --api <apiId> -o json`,
		Args:    aicmd.ExactArgs("traceId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetTrace(args[0], api)
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	apiScoped(cmd, &api)
	cmdmeta.UntrustedOutputFields(cmd, "spans")

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

// traceNoValueListing is the 400 of …/traces/filters/{name}/values for a
// number or string filter (HTTP_STATUS_CODE, HTTP_ROUTE; spike WP12-C6-1).
const traceNoValueListing = "tracing.filter.value_listing_not_supported"

// traceFilterColumns are the trace filter definition columns: trace filters
// have no apiTypes; an enum filter lists its values and a number filter its
// range (4.14.3 definition keys enumValues, range{min,max}).
var traceFilterColumns = []aicmd.Column{
	leaf.Col("name", "name"),
	leaf.Col("label", "label"),
	leaf.Col("type", "type"),
	leaf.Col("operators", "operators"),
	{Name: "values", Value: traceFilterValuesCell},
}

// traceValueColumns: a trace filter value has no label (4.14.3 item {value}).
var traceValueColumns = []aicmd.Column{leaf.Col("value", "value")}

func traceFilterValuesCell(item map[string]any) string {
	if v, ok := item["enumValues"]; ok {
		return leaf.Summary(v)
	}

	if r, ok := item["range"].(map[string]any); ok {
		return leaf.Summary(r["min"]) + ".." + leaf.Summary(r["max"])
	}

	return ""
}

func newTraceFiltersCmd(f *factory.Factory) *cobra.Command {
	var (
		values string
		page   aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "filters",
		Short: "List the trace filters and their values",
		Long: "List the trace filter definitions (name, type, operators; the table's VALUES column holds an enum " +
			"filter's values or a number filter's range), or with --values the known values of one enum filter " +
			"(number and string filters have no value list: the server answers 400, exit 7). Filter names are " +
			"case-sensitive; an unknown one is exit 5. The definitions are one unpaged document: --page, --per-page " +
			"and --all only apply with --values.",
		Example: `  gctl ai observe trace filters
  gctl ai observe trace filters --values HTTP_METHOD`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if values == "" {
				for _, name := range []string{"page", "per-page", "all"} {
					if c.Flags().Changed(name) {
						return clierr.Usage("--%s only applies with --values: the trace filter definitions are not paged", name)
					}
				}

				data, err := f.AI().TraceFilterDefinitions()
				if err != nil {
					return err
				}

				return leaf.PrintItems(f, data, "data", traceFilterColumns)
			}

			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().TraceFilterValues(values, leaf.PageFlags(page))
			if err != nil {
				return traceValuesError(err)
			}

			return leaf.PrintPage(f, p, traceValueColumns)
		},
	}

	cmd.Flags().StringVar(&values, "values", "", "List the values of this filter instead of the definitions")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

// traceValuesError adds a hint to the two refusals of a value listing: a
// number or string filter (400) and an unknown or wrongly cased name (404).
func traceValuesError(err error) error {
	ce := clierr.Classify(err)

	switch {
	case ce.TechnicalCode == traceNoValueListing:
		return ce.WithHint("only enum trace filters list their values; 'gctl ai observe trace filters' shows each type")
	case ce.Code == clierr.CodeNotFound:
		return ce.WithHint("trace filter names are case-sensitive; 'gctl ai observe trace filters' lists them")
	}

	return err
}
