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
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// tokenMetrics are the LLM token and cost metrics of v2 analytics
// (analytics definition --api-type LLM).
var tokenMetrics = []string{
	"LLM_PROMPT_TOKEN_SENT", "LLM_PROMPT_TOKEN_RECEIVED", "LLM_PROMPT_TOTAL_TOKEN", "LLM_PROMPT_TOKEN_TOTAL_COST",
}

// tokenFacets maps --by to the v2 facet dimension.
var tokenFacets = map[string]string{
	"model": "LLM_PROXY_MODEL", "provider": "LLM_PROXY_PROVIDER",
	"application": "APPLICATION", "plan": "PLAN", "api": "API",
}

// tokenBys are the --by values, in help order.
var tokenBys = []string{"model", "provider", "application", "plan", "api"}

// TokensReport is the `observe tokens -o json` document.
type TokensReport struct {
	APIs      []string        `json:"apis"`
	TimeRange TimeRange       `json:"timeRange"`
	Totals    json.RawMessage `json:"totals"`
	By        string          `json:"by,omitempty"`
	Breakdown json.RawMessage `json:"breakdown,omitempty"`
}

func newTokensCmd(f *factory.Factory) *cobra.Command {
	var (
		window aicmd.Window
		apis   []string
		by     string
	)

	cmd := &cobra.Command{
		Use:   "tokens",
		Short: "Show the token usage of an LLM API",
		Long: "Show the tokens sent and received and their cost for LLM proxies in a time window, from the " +
			"management v2 analytics (never the AIM /stats route, which under-counts). --by model, provider, " +
			"application (the consumer: an agent or a team is usually one application), plan or api adds a " +
			"breakdown. Each --api is read first: an unknown id is exit 5 and another API type exit 2 " +
			"(the analytics would answer 0 for both). For another dimension (an MCP tool, a custom metric such as " +
			"an agent or team header recorded with policy-assign-metrics), run 'gctl ai observe analytics " +
			"definition --api-type LLM' for the facet names, then 'gctl ai observe analytics query --type facets " +
			"--metric LLM_PROMPT_TOTAL_TOKEN:SUM --by <FACET> --api <apiId>'.",
		Example: `  gctl ai observe tokens --api <apiId> --since 7d
  gctl ai observe tokens --api <apiId> --by model -o json
  gctl ai observe tokens --api <apiId> --by application --since 30d -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if aicmd.NewPrinter(f).Format() == printer.FormatID {
				return clierr.Usage("-o id is not supported by %q: it has no id", "ai observe tokens").
					WithHint("use -o table, json or yaml")
			}

			facet, ok := tokenFacets[by]
			if by != "" && !ok {
				return clierr.Usage("invalid --by %q", clierr.Sanitize(by)).WithHint("allowed values are " + strings.Join(tokenBys, ", "))
			}

			tr, err := resolveWindow(window)
			if err != nil {
				return err
			}

			return runTokens(f, apis, tr, by, facet)
		},
	}

	aicmd.AddWindowFlags(cmd, &window)
	cmd.Flags().StringSliceVar(&apis, "api", nil, "LLM proxy API ids (required; repeatable)")
	cmd.Flags().StringVar(&by, "by", "", "Break down by "+strings.Join(tokenBys, ", "))
	cmdmeta.FlagEnum(cmd, "by", tokenBys...)
	_ = cmd.MarkFlagRequired("api")

	return postReadLeaf(cmd, cmdmeta.SurfaceManagement)
}

// checkLLMProxies reads each API (GET {V2}/apis/{id}) before the query: the
// v2 analytics answer 0 tokens for an unknown id or a non-LLM API, so a typo
// would read as "no usage". Unknown → exit 5; another API type → exit 2.
func checkLLMProxies(f *factory.Factory, apis []string) error {
	for _, id := range apis {
		data, err := f.AI().APIDefinition(id)
		if leaf.IsNotFound(err) {
			return clierr.NotFound("API %s not found", clierr.Sanitize(id)).
				WithHint("run 'gctl ai llm-proxy list' for the LLM proxy ids")
		}

		if err != nil {
			return err
		}

		var api struct {
			Type string `json:"type"`
		}

		if json.Unmarshal(data, &api) != nil || api.Type != gamma.LLMProxy.APIType() {
			return clierr.Usage("API %s is not an LLM proxy (type %s): it has no token usage", clierr.Sanitize(id),
				clierr.Sanitize(api.Type)).
				WithHint("use 'gctl ai observe analytics query' for other APIs")
		}
	}

	return nil
}

func runTokens(f *factory.Factory, apis []string, tr TimeRange, by, facet string) error {
	apis = dedupe(apis)
	if err := checkLLMProxies(f, apis); err != nil {
		return err
	}

	metrics := make([]map[string]any, 0, len(tokenMetrics))
	for _, m := range tokenMetrics {
		metrics = append(metrics, map[string]any{"name": m, "measures": []string{"SUM"}})
	}

	body := map[string]any{"timeRange": tr, "metrics": metrics, "filters": apiFilter(apis)}

	totals, err := f.AI().V2AnalyticsQuery(gamma.AnalyticsMeasures, body)
	if err != nil {
		return err
	}

	report := TokensReport{APIs: apis, TimeRange: tr, Totals: metricsOf(totals)}

	if facet != "" {
		body["by"] = []string{facet}

		breakdown, err := f.AI().V2AnalyticsQuery(gamma.AnalyticsFacets, body)
		if err != nil {
			return err
		}

		report.By, report.Breakdown = by, metricsOf(breakdown)
	}

	p := aicmd.NewPrinter(f)
	if p.Format() == printer.FormatJSON || p.Format() == printer.FormatYAML {
		return p.Value(report)
	}

	return printTokensTable(f, report)
}

// metricsOf keeps the "metrics" array of an analytics answer.
func metricsOf(data []byte) json.RawMessage {
	var doc struct {
		Metrics json.RawMessage `json:"metrics"`
	}

	if json.Unmarshal(data, &doc) != nil || doc.Metrics == nil {
		return json.RawMessage("[]")
	}

	return doc.Metrics
}

func printTokensTable(f *factory.Factory, r TokensReport) error {
	if f.Quiet {
		return nil
	}

	var b strings.Builder

	fmt.Fprintf(&b, "WINDOW  %s .. %s\n", aicmd.Cell(r.TimeRange.From), aicmd.Cell(r.TimeRange.To))

	var totals []map[string]any

	_ = json.Unmarshal(r.Totals, &totals)

	for _, m := range totals {
		fmt.Fprintf(&b, "%-28s %s %s\n", aicmd.Cell(leaf.Summary(m["name"])), aicmd.Cell(measuresCell(m)),
			aicmd.Cell(leaf.Summary(m["unit"])))
	}

	if r.By != "" {
		var bd []map[string]any

		_ = json.Unmarshal(r.Breakdown, &bd)

		for _, m := range bd {
			buckets, _ := m["buckets"].([]any)
			for _, x := range buckets {
				bk, _ := x.(map[string]any)
				fmt.Fprintf(&b, "%-28s %s=%s %s\n", aicmd.Cell(leaf.Summary(m["name"])), aicmd.Cell(r.By),
					aicmd.Cell(leaf.Summary(bk["key"])), aicmd.Cell(measuresCell(bk)))
			}
		}
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}
