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
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const metricsPath = "{GAMMA}/observability/metric-definitions"

// metricFields are the fields of a metric definition record the leaves
// report (SB-OBS-3 read-back keys, less the timestamps).
var metricFields = []string{"name", "rawKey", "valueType", "label", "exposed", "unit"}

// metricWritable are the fields a declare or update may send. The server
// refuses any other property (400 observability.metric_definition.invalid_body,
// spikes WP12 SB-OBS-3b): the raw key and value type derive from the name.
// The PUT is a full replace: a label left out is cleared and exposed falls
// back to true, so an update always sends the merged label/exposed/unit.
var metricWritable = []string{"label", "exposed", "unit"}

// metricReadOnly are the fields of the GET and list shapes a patch may
// repeat; they are never sent.
var metricReadOnly = []string{"name", "rawKey", "valueType", "createdAt", "updatedAt", "origin", "type", "apiTypes", "lastSeen", "namespace"}

// metricOrigins are the origin values of the list filter (spike WP12-C6-1).
var metricOrigins = []string{"BUILT_IN", "DISCOVERED", "DECLARED"}

// checkMetricName refuses, before any call, a name the record routes
// cannot hold: built-in metrics (HTTP_REQUESTS, LLM_PROMPT_TOKEN_SENT …)
// have no record and the server answers 400 invalid_name (WP12-C6-1).
//
// An additional metric's name carries its value type
// (additional-metrics.<type>_…); every record route answers 400
// unknown_type_prefix for another type word (spike WP12-R2S6), so that is
// refused before any call too.
func checkMetricName(name string) error {
	if strings.HasPrefix(name, "custom.") {
		return nil
	}

	rest, ok := strings.CutPrefix(name, "additional-metrics.")
	if !ok {
		return clierr.Usage("%q is not a custom or additional metric: the name starts with custom. or additional-metrics.",
			clierr.Sanitize(name)).WithHint("built-in metrics cannot be changed; run 'gctl ai observe metric list --origin DECLARED'")
	}

	if typ, _, typed := strings.Cut(rest, "_"); !typed || !contains(metricTypes, typ) {
		return clierr.Usage("%q has no known type prefix: an additional metric is named additional-metrics.<type>_<key> "+
			"with <type> one of %s", clierr.Sanitize(name), strings.Join(metricTypes, ", "))
	}

	return nil
}

// metricTypes are the type words of an additional metric name (the server's
// unknown_type_prefix message, spike WP12-R2S6).
var metricTypes = []string{"long", "int", "double", "bool", "keyword", "string", "json"}

// checkMetricTypes refuses a label, unit or exposed of another JSON type
// before any call. The server coerces them (label 5 is stored "5", exposed
// "false" is stored false, spike WP12-R2S6), so the write would succeed and
// its read-back would not match the file.
func checkMetricTypes(body map[string]any) error {
	for _, k := range []string{"label", "unit"} {
		if v, ok := body[k]; ok && v != nil {
			if _, isText := v.(string); !isText {
				return clierr.Usage("%s must be a string", k)
			}
		}
	}

	if v, ok := body["exposed"]; ok && v != nil {
		if _, isBool := v.(bool); !isBool {
			return clierr.Usage("exposed must be true or false")
		}
	}

	return nil
}

// metricState is a definition's label, exposed and unit as the server
// stores them (spike WP12-R2S6): a blank or null label and an empty or null
// unit are not stored, exposed left out or null is true. Two files that
// differ only there declare the same record, and a PUT of the state clears
// what it leaves out (the PUT is a full replace).
func metricState(m map[string]any) map[string]any {
	out := map[string]any{"exposed": true}

	if v, ok := m["label"].(string); ok && strings.TrimSpace(v) != "" {
		out["label"] = v
	}

	if v, ok := m["exposed"].(bool); ok {
		out["exposed"] = v
	}

	if v, ok := m["unit"].(string); ok && v != "" {
		out["unit"] = v
	}

	return out
}

// metricDiff names the fields of two states that differ, a field present in
// only one included.
func metricDiff(a, b map[string]any) []string {
	var diff []string

	for _, k := range metricWritable {
		if !leaf.Same(a[k], b[k]) {
			diff = append(diff, k)
		}
	}

	return diff
}

// checkMetricUnit refuses a unit on a custom.* metric before any call (the
// server answers 400 unit_not_allowed, SB-OBS-3b). An empty or null unit
// is no unit: it is never sent.
func checkMetricUnit(name string, body map[string]any) error {
	if unit, _ := body["unit"].(string); unit != "" && strings.HasPrefix(name, "custom.") {
		return clierr.Usage("a unit only applies to an additional metric (additional-metrics.<type>_…), not to %q",
			clierr.Sanitize(name))
	}

	return nil
}

// notDeclared adds the declare hint to a 404 of a record read: a discovered
// metric is listed but has no record until it is declared.
func notDeclared(err error) error {
	if leaf.IsNotFound(err) {
		return clierr.Classify(err).WithHint("a discovered metric has no definition until it is declared: use 'gctl ai observe metric declare'")
	}

	return err
}

var metricColumns = []aicmd.Column{
	leaf.Col("name", "name"),
	leaf.Col("label", "label"),
	leaf.Col("origin", "origin"),
	leaf.Col("value type", "valueType"),
	leaf.Col("exposed", "exposed"),
}

func newMetricListCmd(f *factory.Factory) *cobra.Command {
	var origins []string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List custom metrics",
		Long: "List the metric definitions: built-in, discovered and declared custom and additional metrics. " +
			"--origin keeps the given origins (repeatable or comma-separated). The server answers the whole list " +
			"in one document; when it reports it truncated, so does the output. JSON and YAML keep the server's " +
			"refreshedAt (when it last refreshed the discovered metrics).",
		Example: `  gctl ai observe metric list -o json
  gctl ai observe metric list --origin DECLARED,DISCOVERED`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			wanted := make([]string, 0, len(origins))

			for _, o := range origins {
				o = strings.ToUpper(strings.TrimSpace(o))
				if !contains(metricOrigins, o) {
					return clierr.Usage("invalid --origin %q", clierr.Sanitize(o)).
						WithHint("allowed values are BUILT_IN, DISCOVERED, DECLARED")
				}

				if !contains(wanted, o) {
					wanted = append(wanted, o)
				}
			}

			data, err := f.AI().ListMetricDefinitions(wanted)
			if err != nil {
				return err
			}

			return printMetricList(f, data)
		},
	}

	cmd.Flags().StringSliceVar(&origins, "origin", nil, "Only these origins: BUILT_IN, DISCOVERED, DECLARED")
	cmdmeta.FlagEnum(cmd, "origin", metricOrigins...)

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

// metricList is the list answer: {data, refreshedAt, truncated}.
type metricList struct {
	RefreshedAt string            `json:"refreshedAt"`
	Data        []json.RawMessage `json:"data"`
	Truncated   bool              `json:"truncated"`
}

// metricListEnvelope is the house list envelope plus the server's
// refreshedAt, so the JSON agrees with the raw answer.
type metricListEnvelope struct {
	RefreshedAt string `json:"refreshedAt,omitempty"`
	aicmd.ListEnvelope
}

// printMetricList prints the table as before; JSON and YAML keep refreshedAt.
func printMetricList(f *factory.Factory, data []byte) error {
	p := aicmd.NewPrinter(f)

	var ans metricList
	if json.Unmarshal(data, &ans) != nil || ans.Data == nil || (p.Format() != printer.FormatJSON && p.Format() != printer.FormatYAML) {
		return leaf.PrintItems(f, data, "data", metricColumns)
	}

	if ans.Truncated {
		p.Warn("output truncated at %d items; narrow the query", len(ans.Data))
	}

	return p.Value(metricListEnvelope{
		ListEnvelope: aicmd.NewListEnvelope(ans.Data, 1, len(ans.Data), len(ans.Data), ans.Truncated),
		RefreshedAt:  ans.RefreshedAt,
	})
}

func newMetricGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <name>",
		Short:   "Show a custom metric",
		Long:    "Show one metric definition record by its name (custom.* or additional-metrics.*).",
		Example: `  gctl ai observe metric get custom.actor -o json`,
		Args:    aicmd.ExactArgs("name"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := checkMetricName(args[0]); err != nil {
				return err
			}

			data, err := f.AI().GetMetricDefinition(args[0])
			if err != nil {
				return notDeclared(err)
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newMetricDeclareCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "declare",
		Short: "Declare a custom metric",
		Long: "Declare a custom or additional metric from a file ({name, label?, exposed?, unit?}). The name starts " +
			"with custom. or additional-metrics.<type>_ (the server derives the raw key and value type from it; " +
			"a unit only applies to an additional metric; <type> is long, int, double, bool, keyword, string or json). " +
			"Fields left out take the server's defaults (no label, exposed true, no unit). When the name is already " +
			"declared with the same values, defaults included, nothing is sent (status exists); with other values, " +
			"exit 6 naming the fields (use metric update).",
		Example: `  gctl ai observe metric declare -f metric.json --dry-run
  gctl ai observe metric declare -f metric.yaml -o json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			name, body, err := declareFile(f, file)
			if err != nil {
				return err
			}

			// The file's state, the server's defaults applied: the body
			// sent, the state a re-run compares and the read-back checks.
			want := metricState(body)
			send := leaf.Merge(map[string]any{"name": name}, want)

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: send,
				Items: []aicmd.PlanItem{leaf.Item("declare", http.MethodPost, metricsPath, "metric", name, send, nil)},
				Do: func() (aicmd.Action, error) {
					if _, derr := f.AI().DeclareMetricDefinition(send); derr != nil {
						return aicmd.Action{}, derr
					}

					return metricReadBack(f, name, want, "declared")
				},
			}

			// A second declare of a name is a 400 duplicate on the server
			// (SB-OBS-3b): read first, so a re-run with the same file is
			// "exists" with no POST and other values are a conflict.
			existing, err := f.AI().GetMetricDefinition(name)

			switch {
			case leaf.IsNotFound(err):
				return leaf.Run(f, m)
			case err != nil:
				return err
			}

			if diff := metricDiff(metricState(leaf.Observed(existing, metricWritable...)), want); len(diff) > 0 {
				return clierr.Conflict("the metric %s is already declared with other values: %s", clierr.Sanitize(name), strings.Join(diff, ", ")).
					WithDetails(map[string]any{"name": name, "differs": diff}).
					WithHint("use 'gctl ai observe metric update " + clierr.Sanitize(name) + " -f <file>' to change it")
			}

			return leaf.Exists(f, m, aicmd.Action{ID: name, Fields: leaf.Observed(existing, metricFields...)})
		},
	}

	leaf.FileFlag(cmd, &file, "Metric definition file (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

// declareFile reads a declare file and refuses, before any call, what the
// server would refuse or silently change: a key other than name, label,
// exposed and unit, a missing or unknown name, another JSON type, and a
// unit on a custom metric.
func declareFile(f *factory.Factory, file string) (string, map[string]any, error) {
	body, err := leaf.ReadBody(f, file)
	if err != nil {
		return "", nil, err
	}

	if err = leaf.RefuseUnknown(body, append([]string{"name"}, metricWritable...), nil); err != nil {
		return "", nil, err
	}

	name, _ := body["name"].(string)
	if name == "" {
		return "", nil, clierr.Usage("the metric file needs a name")
	}

	if err = checkMetricName(name); err != nil {
		return "", nil, err
	}

	if err = checkMetricTypes(body); err != nil {
		return "", nil, err
	}

	if err = checkMetricUnit(name, body); err != nil {
		return "", nil, err
	}

	return name, body, nil
}

// metricReadBack reads the record after a write: its name and its state
// (label, exposed, unit, a field left out included) must be want.
func metricReadBack(f *factory.Factory, name string, want map[string]any, status string) (aicmd.Action, error) {
	back, err := f.AI().GetMetricDefinition(name)
	if err != nil {
		return aicmd.Action{}, err
	}

	observed := leaf.Observed(back, metricFields...)
	if observed["name"] != name {
		return aicmd.Action{}, readBackDiffers([]string{"name"})
	}

	if diff := metricDiff(metricState(observed), want); len(diff) > 0 {
		return aicmd.Action{}, readBackDiffers(diff)
	}

	return aicmd.Action{ID: name, Status: status, Fields: observed}, nil
}

func newMetricUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <name>",
		Short: "Update a custom metric",
		Long: "Update a metric definition: the file's label, exposed and unit replace the current ones (GET, merge, " +
			"PUT; the PUT carries the merged state, since the server clears a label or unit left out). A blank or " +
			"null label and an empty or null unit clear the field. Nothing is sent when the merge changes nothing. Only declared custom.* and additional-metrics.* names have a definition; a " +
			"unit only applies to an additional metric (both refused before any call).",
		Example: `  gctl ai observe metric update custom.actor -f patch.json --dry-run`,
		Args:    aicmd.ExactArgs("name"),
		RunE: func(c *cobra.Command, args []string) error {
			name := args[0]

			patch, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			if err = checkMetricName(name); err != nil {
				return err
			}

			if err = leaf.RefuseUnknown(patch, metricWritable, metricReadOnly); err != nil {
				return err
			}

			if err = checkMetricTypes(patch); err != nil {
				return err
			}

			if err = checkMetricUnit(name, patch); err != nil {
				return err
			}

			before, err := f.AI().GetMetricDefinition(name)
			if err != nil {
				return notDeclared(err)
			}

			// States, the server's defaults applied: a blank or null label
			// and an empty or null unit in the patch clear the field, and
			// the PUT (a full replace) carries what is kept.
			current := metricState(leaf.Observed(before, metricWritable...))
			desired := metricState(leaf.Merge(current, leaf.Pick(patch, metricWritable...)))

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: desired,
				Items: []aicmd.PlanItem{leaf.Item("update", http.MethodPut, metricsPath+"/record?name="+name, "metric", name, desired, before)},
				Do: func() (aicmd.Action, error) {
					if _, err := f.AI().SaveMetricDefinition(name, desired); err != nil {
						return aicmd.Action{}, err
					}

					return metricReadBack(f, name, desired, "updated")
				},
			}

			if len(metricDiff(current, desired)) == 0 {
				return leaf.Unchanged(f, m, aicmd.Action{ID: name, Fields: leaf.Observed(before, metricFields...)})
			}

			return leaf.Run(f, m)
		},
	}

	leaf.FileFlag(cmd, &file, "Fields to change (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.Idempotent(cmd, true)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

func newMetricDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "delete <name>",
		Short:   "Delete a custom metric",
		Long:    "Delete one declared metric definition. Dangerous: it needs the confirm token of its plan.",
		Example: `  gctl ai observe metric delete custom.actor --dry-run`,
		Args:    aicmd.ExactArgs("name"),
		RunE: func(c *cobra.Command, args []string) error {
			name := args[0]
			if err := checkMetricName(name); err != nil {
				return err
			}

			before, err := f.AI().GetMetricDefinition(name)
			if err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous,
				Items: []aicmd.PlanItem{leaf.Item("delete", http.MethodDelete, metricsPath+"/record?name="+name, "metric", name, nil, before)},
				Do: func() (aicmd.Action, error) {
					if err := f.AI().DeleteMetricDefinition(name); err != nil {
						return aicmd.Action{}, err
					}

					return leaf.ConfirmGone(func() ([]byte, error) { return f.AI().GetMetricDefinition(name) }, "metric definition", name)
				},
			})
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}
