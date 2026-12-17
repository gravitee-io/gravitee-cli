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
	"net/http"
	"regexp"
	"slices"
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

// apiTypes are the analytics API kinds (singular, not *_PROXY).
var apiTypes = []string{"LLM", "MCP", "A2A", "EDGE", "HTTP_PROXY", "MESSAGE", "NATIVE", "AUTHZ"}

func newAnalyticsDefinitionCmd(f *factory.Factory) *cobra.Command {
	var apiType string

	cmd := &cobra.Command{
		Use:   "definition",
		Short: "Show the analytics definition of an API type",
		Long: "Show the metric families, measures, facets and dimensions available for one API type. The table " +
			"has one row per metric (its unit, the measures it supports and its origin) and then one row per " +
			"dimension; -o json or -o yaml print the whole definition, with each metric's facets and filters.",
		Example: `  gctl ai observe analytics definition --api-type LLM
  gctl ai observe analytics definition --api-type MCP -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if !contains(apiTypes, apiType) {
				return clierr.Usage("invalid --api-type %q", clierr.Sanitize(apiType)).
					WithHint("allowed values are " + strings.Join(apiTypes, ", "))
			}

			data, err := f.AI().AnalyticsDefinition(apiType)
			if err != nil {
				return err
			}

			return printDefinition(f, data)
		},
	}

	cmd.Flags().StringVar(&apiType, "api-type", "", "API type: "+strings.Join(apiTypes, ", "))
	cmdmeta.FlagEnum(cmd, "api-type", apiTypes...)
	_ = cmd.MarkFlagRequired("api-type")

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

// queryFlags build an analytics query from flags.
type queryFlags struct {
	window   aicmd.Window
	file     string
	kind     string
	metrics  []string
	by       []string
	filters  []string
	apis     []string
	interval string
	limit    int
}

// metricSpecs turns NAME[:MEASURE[,MEASURE]] into {name, measures}.
func metricSpecs(raw []string) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(raw))

	for _, m := range raw {
		name, measures, _ := strings.Cut(m, ":")
		if !filterNameRE.MatchString(name) {
			return nil, clierr.Usage("invalid --metric %q: use NAME or NAME:MEASURE[,MEASURE]", clierr.Sanitize(m))
		}

		spec := map[string]any{"name": name, "measures": []string{"COUNT"}}
		if measures != "" {
			spec["measures"] = strings.Split(measures, ",")
		}

		out = append(out, spec)
	}

	return out, nil
}

// body returns the query body: the -f file (its timeRange filled from the
// window flags when absent) or one built from the flags.
func (q *queryFlags) body(f *factory.Factory) (map[string]any, error) {
	tr, err := resolveWindow(q.window)
	if err != nil {
		return nil, err
	}

	if q.file != "" {
		body, rerr := leaf.ReadBody(f, q.file)
		if rerr != nil {
			return nil, rerr
		}

		if _, ok := body["timeRange"]; !ok {
			body["timeRange"] = tr
		}

		return body, nil
	}

	if len(q.metrics) == 0 {
		return nil, clierr.Usage("pass -f <query file> or at least one --metric").
			WithHint("for example --metric HTTP_REQUESTS:COUNT; see 'observe analytics definition'")
	}

	metrics, err := metricSpecs(q.metrics)
	if err != nil {
		return nil, err
	}

	filters, err := ParseFilters(q.filters)
	if err != nil {
		return nil, err
	}

	body := map[string]any{"timeRange": tr, "metrics": metrics}
	if filters = append(apiFilter(q.apis), filters...); len(filters) > 0 {
		body["filters"] = filters
	}

	return q.shape(body)
}

func (q *queryFlags) shape(body map[string]any) (map[string]any, error) {
	switch q.kind {
	case gamma.AnalyticsFacets:
		if len(q.by) == 0 {
			return nil, clierr.Usage("a facets query needs --by <dimension>")
		}

		body["by"] = q.by
	case gamma.AnalyticsTimeSeries:
		d, err := parseInterval(q.interval)
		if err != nil {
			return nil, err
		}

		body["interval"] = d

		if len(q.by) > 0 {
			body["by"] = q.by
		}
	}

	if q.limit > 0 && q.kind != gamma.AnalyticsMeasures {
		body["limit"] = q.limit
	}

	return body, nil
}

func parseInterval(s string) (int64, error) {
	w := aicmd.Window{Since: s}

	from, to, err := w.Resolve(now())
	if err != nil {
		return 0, clierr.Usage("invalid --interval %q: use a duration such as 1h or 1d", clierr.Sanitize(s))
	}

	return to - from, nil
}

func newAnalyticsQueryCmd(f *factory.Factory) *cobra.Command {
	q := &queryFlags{}

	cmd := &cobra.Command{
		Use:   "query",
		Short: "Run an analytics query",
		Long: "Run a measures, facets or time-series analytics query (a read). Give the whole query with -f, or " +
			"build it with --metric, --by, --interval, --api and --filter; the window flags fill timeRange. " +
			"The table has one row per metric of a measures query, and one row per metric and bucket of a facets " +
			"or time-series query (nested buckets read 'outer / inner'); -o json keeps the bucket keys.\n\n" +
			"Each metric supports only some measures: 'observe analytics definition' lists them. When the server " +
			"refuses a measure (exit 7), the hint names the measures the metric supports.\n\n" +
			"Gateway latency and backend time are separate metrics: HTTP_GATEWAY_LATENCY is the time the gateway " +
			"adds, HTTP_ENDPOINT_RESPONSE_TIME the time the backend takes as the gateway sees it, and " +
			"HTTP_GATEWAY_RESPONSE_TIME their total. They are in whole milliseconds (1 ms resolution, so a fast hop " +
			"reads 0 or 1) and offer AVG, MIN, MAX, P90, P95 and P99, but no P50. The gateway overhead of a load " +
			"test is HTTP_GATEWAY_LATENCY over the test window (last example), not a client-side difference from " +
			"a direct-call baseline, which mixes in network and client noise.",
		Example: `  gctl ai observe analytics query --type measures --metric HTTP_REQUESTS:COUNT --api <apiId> --since 24h
  gctl ai observe analytics query --type facets --metric HTTP_REQUESTS --by HTTP_STATUS_CODE_GROUP
  gctl ai observe analytics query --type time-series -f query.json -o json

  # Gateway latency vs backend response time for one API (no P50 for these metrics)
  gctl ai observe analytics query --type measures --api <apiId> --since 1h \
    --metric HTTP_GATEWAY_LATENCY:AVG,P90,P99,MAX \
    --metric HTTP_ENDPOINT_RESPONSE_TIME:AVG,P90,P99,MAX

  # Gateway overhead during a 15-minute load test: the gateway's own p95 and p99
  gctl ai observe analytics query --type measures --api <apiId> --since 15m \
    --metric HTTP_GATEWAY_LATENCY:P95,P99,MAX --metric HTTP_ENDPOINT_RESPONSE_TIME:P95,P99`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if !contains(gamma.AnalyticsKinds, q.kind) {
				return clierr.Usage("invalid --type %q", clierr.Sanitize(q.kind)).
					WithHint("allowed values are measures, facets, time-series")
			}

			body, err := q.body(f)
			if err != nil {
				return err
			}

			data, err := f.AI().AnalyticsQuery(q.kind, body)
			if err != nil {
				return measureHint(f, body, err)
			}

			return printMetrics(f, data)
		},
	}

	addQueryFlags(cmd, q)

	return postReadLeaf(cmd, cmdmeta.SurfaceGamma)
}

func addQueryFlags(cmd *cobra.Command, q *queryFlags) {
	aicmd.AddWindowFlags(cmd, &q.window)
	cmd.Flags().StringVar(&q.kind, "type", gamma.AnalyticsMeasures, "Query type: measures, facets, time-series")
	cmdmeta.FlagEnum(cmd, "type", gamma.AnalyticsKinds...)
	leaf.FileFlag(cmd, &q.file, "Query body file (JSON or YAML, - for stdin); overrides the query flags")
	cmd.Flags().StringArrayVar(&q.metrics, "metric", nil, "Metric NAME or NAME:MEASURE[,MEASURE] (repeatable)")
	cmd.Flags().StringSliceVar(&q.by, "by", nil, "Facet dimensions (facets, time-series)")
	cmd.Flags().StringSliceVar(&q.apis, "api", nil, "Only these API ids")
	cmd.Flags().StringArrayVar(&q.filters, "filter", nil, "Filter NAME=VALUE, NAME=V1,V2, NAME>=N or NAME<=N (repeatable)")
	cmd.Flags().StringVar(&q.interval, "interval", "1h", "Bucket width of a time-series query")
	cmd.Flags().IntVar(&q.limit, "limit", 0, "Most buckets per facet (facets, time-series)")
}

// printMetrics prints an analytics answer: the document for json and yaml.
// In table mode a measures answer has one row per metric; a facets or
// time-series answer has one row per metric and bucket.
func printMetrics(f *factory.Factory, data []byte) error {
	p := aicmd.NewPrinter(f)
	if p.Format() != printer.FormatTable {
		return leaf.PrintObject(f, data)
	}

	metricCol := aicmd.Column{Name: "metric", Value: func(m map[string]any) string {
		if n := leaf.Summary(m["name"]); n != "" {
			return n
		}

		return leaf.Summary(m["metric"])
	}}

	var answer struct {
		Metrics []map[string]any `json:"metrics"`
	}

	if json.Unmarshal(data, &answer) == nil && slices.ContainsFunc(answer.Metrics, hasBuckets) {
		doc, err := json.Marshal(map[string]any{"rows": bucketRows(answer.Metrics, metricCol.Value)})
		if err != nil {
			return err
		}

		return leaf.PrintItems(f, doc, "rows", []aicmd.Column{
			leaf.Col("metric", "metric"), leaf.Col("unit", "unit"), leaf.Col("bucket", "bucket"), leaf.Col("value", "value"),
		})
	}

	return leaf.PrintItems(f, data, "metrics", []aicmd.Column{metricCol, leaf.Col("unit", "unit"), {Name: "value", Value: measuresCell}})
}

func hasBuckets(m map[string]any) bool {
	_, ok := m["buckets"]
	return ok
}

// bucketRows flattens the buckets of each metric into rows {metric, unit,
// bucket, value}: a bucket is named by its name (else its key), a nested
// bucket by its path 'outer / inner'. A metric with no bucket gets one row.
func bucketRows(metrics []map[string]any, metricName func(map[string]any) string) []map[string]any {
	rows := []map[string]any{}

	for _, m := range metrics {
		name, unit := metricName(m), leaf.Summary(m["unit"])
		before := len(rows)

		var walk func(prefix []string, buckets []any)
		walk = func(prefix []string, buckets []any) {
			for _, x := range buckets {
				b, _ := x.(map[string]any)
				if b == nil {
					continue
				}

				label := leaf.Summary(b["name"])
				if label == "" {
					label = leaf.Summary(b["key"])
				}

				path := append(slices.Clone(prefix), label)
				if inner, ok := b["buckets"].([]any); ok {
					walk(path, inner)

					continue
				}

				rows = append(rows, map[string]any{"metric": name, "unit": unit, "bucket": strings.Join(path, " / "), "value": measuresCell(b)})
			}
		}

		buckets, _ := m["buckets"].([]any)
		walk(nil, buckets)

		if len(rows) == before {
			rows = append(rows, map[string]any{"metric": name, "unit": unit, "bucket": "(no buckets)", "value": measuresCell(m)})
		}
	}

	return rows
}

// measuresCell renders the measures of a metric or bucket as NAME=VALUE
// pairs; a measure without a value (no data in the window) reads NAME=-.
func measuresCell(m map[string]any) string {
	if _, ok := m["measures"]; !ok {
		if b, ok := m["buckets"].([]any); ok {
			return leaf.Summary(len(b)) + " buckets"
		}
	}

	ms, _ := m["measures"].([]any)
	parts := make([]string, 0, len(ms))

	for _, x := range ms {
		e, _ := x.(map[string]any)

		value := leaf.Summary(e["value"])
		if value == "" {
			value = "-"
		}

		parts = append(parts, leaf.Summary(e["name"])+"="+value)
	}

	return strings.Join(parts, " ")
}

// printDefinition prints an analytics definition: the document for json and
// yaml; in table mode one row per metric (unit, measures, origin) and then
// one row per dimension.
func printDefinition(f *factory.Factory, data []byte) error {
	if aicmd.NewPrinter(f).Format() != printer.FormatTable {
		return leaf.PrintObject(f, data)
	}

	var def struct {
		Families []struct {
			Metrics []map[string]any `json:"metrics"`
		} `json:"families"`
		Dimensions []map[string]any `json:"dimensions"`
		Truncated  bool             `json:"truncated"`
	}

	if err := json.Unmarshal(data, &def); err != nil {
		return leaf.PrintObject(f, data)
	}

	rows := []map[string]any{}

	for _, fam := range def.Families {
		for _, m := range fam.Metrics {
			rows = append(rows, map[string]any{"type": "metric", "name": m["name"], "label": m["label"], "unit": m["unit"],
				"measures": m["measures"], "origin": m["origin"]})
		}
	}

	for _, d := range def.Dimensions {
		rows = append(rows, map[string]any{"type": "dimension", "name": d["name"], "label": d["label"], "origin": d["origin"]})
	}

	doc, err := json.Marshal(map[string]any{"rows": rows, "truncated": def.Truncated})
	if err != nil {
		return err
	}

	return leaf.PrintItems(f, doc, "rows", []aicmd.Column{
		leaf.Col("type", "type"), leaf.Col("name", "name"), leaf.Col("label", "label"), leaf.Col("unit", "unit"),
		leaf.Col("measures", "measures"), leaf.Col("origin", "origin"),
	})
}

// measureNameRE is the shape of a measure name (AVG, P99, PERCENTAGE …);
// server values of any other shape are left out of a hint.
var measureNameRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}$`)

// requestedMeasures returns the metrics of a query body in order with the
// measures each asks for (names of another shape are skipped).
func requestedMeasures(body map[string]any) ([]string, map[string][]string) {
	metrics, _ := body["metrics"].([]any)
	if raw, ok := body["metrics"].([]map[string]any); ok {
		for _, m := range raw {
			metrics = append(metrics, m)
		}
	}

	order, want := []string{}, map[string][]string{}

	for _, x := range metrics {
		m, _ := x.(map[string]any)
		name, _ := m["name"].(string)

		if !filterNameRE.MatchString(name) {
			continue
		}

		measures := stringList(m["measures"])

		if _, seen := want[name]; !seen {
			order = append(order, name)
		}

		for _, s := range measures {
			if measureNameRE.MatchString(s) && !slices.Contains(want[name], s) {
				want[name] = append(want[name], s)
			}
		}
	}

	return order, want
}

// stringList returns the strings of a []string or []any value.
func stringList(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		out := make([]string, 0, len(l))

		for _, e := range l {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}

		return out
	}

	return nil
}

// supportedMeasures reads the analytics definitions (HTTP_PROXY first, then
// the other API types) until each named metric is found, and returns the
// measures each supports. It stops at the first failed read.
func supportedMeasures(f *factory.Factory, names []string) map[string][]string {
	out := map[string][]string{}
	types := append([]string{"HTTP_PROXY"}, slices.DeleteFunc(slices.Clone(apiTypes), func(s string) bool { return s == "HTTP_PROXY" })...)

	for _, t := range types {
		data, err := f.AI().AnalyticsDefinition(t)
		if err != nil {
			return out
		}

		var def struct {
			Families []struct {
				Metrics []struct {
					Name     string   `json:"name"`
					Measures []string `json:"measures"`
				} `json:"metrics"`
			} `json:"families"`
		}

		if json.Unmarshal(data, &def) != nil {
			return out
		}

		for _, fam := range def.Families {
			for _, m := range fam.Metrics {
				if _, done := out[m.Name]; done || !slices.Contains(names, m.Name) {
					continue
				}

				out[m.Name] = slices.DeleteFunc(slices.Clone(m.Measures), func(s string) bool { return !measureNameRE.MatchString(s) })
			}
		}

		if len(out) == len(names) {
			break
		}
	}

	return out
}

// measureHint adds, to a 400 without a technical code (the server's answer
// to a measure a metric does not support), a hint naming the measures each
// refused metric supports, read from the analytics definitions. Any other
// error is returned as is.
func measureHint(f *factory.Factory, body map[string]any, err error) error {
	ce := clierr.Classify(err)
	if ce.HTTPStatus != http.StatusBadRequest || ce.TechnicalCode != "" {
		return err
	}

	order, want := requestedMeasures(body)
	if len(order) == 0 {
		return ce
	}

	supported := supportedMeasures(f, order)
	parts := []string{}

	for _, name := range order {
		has, known := supported[name]
		if !known {
			continue
		}

		missing := slices.DeleteFunc(slices.Clone(want[name]), func(s string) bool { return slices.Contains(has, s) })
		if len(missing) > 0 {
			parts = append(parts, name+" supports "+strings.Join(has, ", ")+" (not "+strings.Join(missing, ", ")+")")
		}
	}

	if len(parts) == 0 {
		return ce
	}

	return ce.WithHint(strings.Join(parts, "; ") + "; 'gctl ai observe analytics definition --api-type <type>' lists every metric")
}
