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
	"strconv"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// Decision outcomes of the AUTHZ_DECISION filter.
var decisionOutcomes = []string{"PERMIT", "FORBID", "NOT_APPLICABLE"}

var logColumns = []aicmd.Column{
	leaf.Col("time", "timestampEpochMs"),
	leaf.Col("request id", "requestId"),
	leaf.Col("api", "apiName"),
	leaf.Col("method", "method"),
	leaf.Col("status", "status"),
	leaf.Col("uri", "uri"),
	leaf.Col("ms", "gatewayResponseTime"),
}

var decisionColumns = []aicmd.Column{
	leaf.Col("time", "timestampEpochMs"),
	leaf.Col("event id", "authz.eventId"),
	leaf.Col("api", "apiName"),
	leaf.Col("decision", "authz.decision"),
	leaf.Col("subject", "authz.subjectId"),
	leaf.Col("action", "authz.action"),
	leaf.Col("resource", "authz.resourceId"),
}

var traceColumns = []aicmd.Column{
	leaf.Col("trace id", "traceId"),
	leaf.Col("start", "startTimeEpochMs"),
	leaf.Col("operation", "rootOperationName"),
	leaf.Col("status", "status"),
	leaf.Col("spans", "spanCount"),
	leaf.Col("duration ns", "durationNanos"),
}

func readLeaf(cmd *cobra.Command, surface string) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, surface)

	return cmd
}

// postReadLeaf is a read leaf whose request is a POST (a search or an
// analytics query) off the gctl-ro allow-list: gctl-ro would always refuse
// it, so it is not in gctl-ro.
func postReadLeaf(cmd *cobra.Command, surface string) *cobra.Command {
	cmdmeta.ExcludeFromRO(cmd)
	cmd.Long += " Not in gctl-ro: it reads with a POST that the read-only guard does not admit."

	return readLeaf(cmd, surface)
}

func newLogsCmd(f *factory.Factory) *cobra.Command {
	var (
		s      searchFlags
		status []int
	)

	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Search the request logs of an API",
		Long: "Search the runtime request logs (POST observability/logs/search, a read) in a time window, newest " +
			"first. Narrow with --api, --status and --filter; headers and payloads are never in the list. The " +
			"decision records are logs too: --filter RECORD_TYPE=AUTHZ_DECISION or RECORD_TYPE=GUARDRAIL_DECISION " +
			"('gctl ai observe decisions --kind authz|guardrail' reads them with their own columns).",
		Example: `  gctl ai observe logs --api <apiId> --since 1h
  gctl ai observe logs --api <apiId> --status 403 --from 2026-12-01T00:00:00Z --to 2026-12-02T00:00:00Z -o json
  gctl ai observe logs --api <apiId> --since 1h --filter RECORD_TYPE=GUARDRAIL_DECISION -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			// The server takes one condition per filter: two HTTP_STATUS EQ
			// conditions are 400 observability.filter.repeated and IN is not
			// supported for HTTP_STATUS.
			if len(status) > 1 {
				return clierr.Usage("--status takes one code (the server accepts one HTTP_STATUS condition per search)").
					WithHint("for a range use --filter HTTP_STATUS>=400 --filter HTTP_STATUS<=499")
			}

			extra := make([]Filter, 0, len(status))

			for _, st := range status {
				extra = append(extra, Filter{Name: "HTTP_STATUS", Operator: "EQ", Value: strconv.Itoa(st)})
			}

			body, err := s.body(extra...)
			if err != nil {
				return err
			}

			page, err := f.AI().SearchLogs(body, leaf.PageFlags(s.page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, page, logColumns)
		},
	}

	addSearchFlags(cmd, &s, "Only these API ids (repeatable, or comma-separated)")
	cmd.Flags().IntSliceVar(&status, "status", nil, "Only this HTTP status (one code; for a range use --filter HTTP_STATUS>=N and <=N)")

	return postReadLeaf(cmd, cmdmeta.SurfaceGamma)
}

// decisionKinds maps --kind to the RECORD_TYPE of the decision records.
var decisionKinds = map[string]string{"authz": "AUTHZ_DECISION", "guardrail": "GUARDRAIL_DECISION"}

// decisionFilters are the search conditions of 'observe decisions'.
func decisionFilters(kind string, subjects, outcomes []string) ([]Filter, error) {
	recordType, ok := decisionKinds[kind]
	if !ok {
		return nil, clierr.Usage("invalid --kind %q", clierr.Sanitize(kind)).WithHint("allowed values are authz, guardrail")
	}

	if kind != "authz" && (len(subjects) > 0 || len(outcomes) > 0) {
		return nil, clierr.Usage("--subject and --outcome filter authorization decisions: use them with --kind authz")
	}

	extra := []Filter{{Name: "RECORD_TYPE", Operator: "EQ", Value: recordType}}

	if len(subjects) > 0 {
		extra = append(extra, Filter{Name: "AUTHZ_SUBJECT_ID", Operator: "IN", Value: subjects})
	}

	for _, o := range outcomes {
		if !contains(decisionOutcomes, o) {
			return nil, clierr.Usage("invalid --outcome %q", clierr.Sanitize(o)).
				WithHint("allowed values are PERMIT, FORBID, NOT_APPLICABLE")
		}
	}

	if len(outcomes) > 0 {
		extra = append(extra, Filter{Name: "AUTHZ_DECISION", Operator: "IN", Value: outcomes})
	}

	return extra, nil
}

func newDecisionsCmd(f *factory.Factory) *cobra.Command {
	var (
		s        searchFlags
		subjects []string
		outcomes []string
		kind     string
	)

	cmd := &cobra.Command{
		Use:   "decisions",
		Short: "Search the authorization or guardrail decisions of an API",
		Long: "Search the decision records in a time window. --kind authz (the default) reads the GAPL " +
			"authorization decisions (RECORD_TYPE=AUTHZ_DECISION): FORBID is an explicit deny, NOT_APPLICABLE the " +
			"default deny (no policy matched); both refuse the call. --kind guardrail reads the guardrail decisions " +
			"(RECORD_TYPE=GUARDRAIL_DECISION) of an LLM proxy; --subject and --outcome are authz-only. The same " +
			"records are in 'gctl ai observe logs --filter RECORD_TYPE=<type>'.",
		Example: `  gctl ai observe decisions --api <apiId> --since 24h --outcome FORBID,NOT_APPLICABLE
  gctl ai observe decisions --api <apiId> --subject <subjectId> -o json
  gctl ai observe decisions --kind guardrail --api <apiId> --since 1h -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			extra, err := decisionFilters(kind, subjects, outcomes)
			if err != nil {
				return err
			}

			body, err := s.body(extra...)
			if err != nil {
				return err
			}

			page, err := f.AI().SearchLogs(body, leaf.PageFlags(s.page))
			if err != nil {
				return err
			}

			if kind == "guardrail" {
				return leaf.PrintPage(f, page, logColumns)
			}

			return leaf.PrintPage(f, page, decisionColumns)
		},
	}

	addSearchFlags(cmd, &s, "Only these API ids (repeatable, or comma-separated)")
	cmd.Flags().StringVar(&kind, "kind", "authz", "Decision records: authz or guardrail")
	cmdmeta.FlagEnum(cmd, "kind", "authz", "guardrail")
	cmd.Flags().StringSliceVar(&subjects, "subject", nil, "Only these subject ids (repeatable; --kind authz)")
	cmd.Flags().StringSliceVar(&outcomes, "outcome", nil, "Only these outcomes: PERMIT, FORBID, NOT_APPLICABLE (--kind authz)")
	cmdmeta.FlagEnum(cmd, "outcome", decisionOutcomes...)

	return postReadLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newTraceSearchCmd(f *factory.Factory) *cobra.Command {
	var (
		s   searchFlags
		api string
	)

	cmd := &cobra.Command{
		Use:   "search",
		Short: "Search the traces of an API",
		Long: "Search the OpenTelemetry traces of one API (POST observability/traces/search, a read) in a time window. " +
			"Trace filters take one NAME=VALUE each (EQ only; see 'observe trace filters'). The server finds at most " +
			"200 traces per search: a total of 200 may hide more, so narrow the window.",
		Example: `  gctl ai observe trace search --api <apiId> --since 1h
  gctl ai observe trace search --api <apiId> --filter HTTP_METHOD=POST --filter HTTP_STATUS_CODE=500 -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := checkTraceFilters(s.filters); err != nil {
				return err
			}

			body, err := s.body()
			if err != nil {
				return err
			}

			body["apiId"] = api

			page, err := f.AI().SearchTraces(body, leaf.PageFlags(s.page))
			if err != nil {
				return err
			}

			if page.TotalCount >= traceSearchCap {
				aicmd.NewPrinter(f).Warn("the server finds at most %d traces per search: there may be more; narrow --from/--to or add a --filter",
					traceSearchCap)
			}

			return leaf.PrintPage(f, page, traceColumns)
		},
	}

	aicmd.AddWindowFlags(cmd, &s.window)
	aicmd.AddPageFlags(cmd, &s.page)
	cmd.Flags().StringVar(&api, "api", "", "The API id (required: traces are scoped to one API)")
	cmd.Flags().StringArrayVar(&s.filters, "filter", nil,
		"Filter NAME=VALUE (one per name); repeatable (see 'observe trace filters')")
	_ = cmd.MarkFlagRequired("api")

	return postReadLeaf(cmd, cmdmeta.SurfaceGamma)
}

// traceSearchCap is the most traces one 4.14.3 search finds: its
// pagination.totalCount stops at 200.
const traceSearchCap = 200

// checkTraceFilters refuses, before any call, what the trace search cannot
// do: every trace filter is EQ only (IN, GTE, LTE are 400
// tracing.filter.unsupported_operator), and a second condition on a name is
// silently dropped by the server (the last one wins), so it is refused.
func checkTraceFilters(raw []string) error {
	seen := map[string]bool{}

	for _, s := range raw {
		fl, err := ParseFilter(s)
		if err != nil {
			return err
		}

		if fl.Operator != "EQ" {
			return clierr.Usage("invalid --filter %q: trace filters take one NAME=VALUE (EQ only)", clierr.Sanitize(s)).
				WithHint("run one search per value; 'gctl ai observe trace filters' lists the names and their operators")
		}

		if seen[fl.Name] {
			return clierr.Usage("--filter %s is given twice: a trace search takes one value per filter",
				clierr.Sanitize(fl.Name)).WithHint("run one search per value")
		}

		seen[fl.Name] = true
	}

	return nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}
