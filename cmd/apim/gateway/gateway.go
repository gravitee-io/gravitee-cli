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

// Package gateway holds gctl apim gateway: the running gateways and the
// sharding tags they deploy.
package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// NewGatewayCmd creates the gateway command (read only: gctl and gctl-ro).
func NewGatewayCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "gateway",
		Aliases: []string{"gateways"},
		Short:   "List the running gateways and the sharding tags they deploy",
		Long:    "List the running gateways and the sharding tags they deploy.\n" + apim.OutageHelp,
		Args:    cobra.NoArgs,
		RunE:    func(c *cobra.Command, _ []string) error { return c.Help() },
	}

	cmdutil.AddOutputFlags(cmd, f)
	cmd.AddCommand(newListCmd(f))

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var apiID string

	cmd := &cobra.Command{
		Use:   "list [--api <apiId>]",
		Short: "List the running gateways with their sharding tags",
		Long: `List the gateways that are running (STARTED) and report to the management API,
with the sharding tags each one deploys. A gateway without tags deploys every
API; a tagged gateway deploys an API that shares one of its tags and has none of
its excluded (!tag) ones.

--api <apiId> adds a DEPLOYS column: whether that gateway would deploy the API,
from the API's tags ('gctl apim api set-tags'). 'gctl apim api deploy' prints a
warning when no running gateway would. 'gctl apim instance list' also lists
stopped instances.

gctl notes on stderr (and in -o json: unknownTags, heartbeatStale):
  - a tag a gateway reports that the organization does not define ('gctl apim
    tag list'): no API can carry it until it is created ('gctl apim tag
    create'), so that gateway deploys nothing tagged that way;
  - a gateway whose last heartbeat is older than 30 s: it may have stopped
    without deregistering.
'gctl apim api deploy --wait-gateways' waits until the gateways that deploy an
API have synced.
` + apim.OutageHelp,
		Example: `  gctl apim gateway list
  gctl apim gateway list --api /my/api -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runList(f, apiID)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "Show whether each gateway deploys this API (id or context path)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func runList(f *factory.Factory, apiID string) error {
	instances, err := apim.RunningInstances(f.APIM())
	if err != nil {
		return err
	}

	var apiTags []string

	if apiID != "" {
		data, gerr := f.APIM().GetAPI(apiID)
		if gerr != nil {
			return gerr
		}

		var api struct {
			Tags []string `json:"tags"`
		}

		if jerr := json.Unmarshal(data, &api); jerr != nil {
			return jerr
		}

		apiTags = api.Tags
	}

	rows, notes := buildRows(f, instances, apiID, apiTags)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(rows)
	}

	cols := cmdutil.SafeColumns([]printer.Column{
		{Name: "Hostname", Value: func(i any) string { return cmdutil.StringField(i, "hostname") }},
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Version", Value: func(i any) string { return shortVersion(cmdutil.StringField(i, "version")) }},
		{Name: "Tags", Value: tagsColumn},
		{Name: "Last Heartbeat", Value: func(i any) string { return cmdutil.TimestampField(i, "lastHeartbeatAt") }},
	})

	if apiID != "" {
		cols = append(cols, printer.Column{Name: "Deploys", Value: func(i any) string {
			if m, ok := i.(map[string]any); ok && m["deploysApi"] == true {
				return "yes"
			}

			return "no"
		}})
	}

	if len(rows) == 0 {
		p.PrintMessage("No running gateway reports to this environment.")

		return nil
	}

	if err := p.PrintList(rows, cols); err != nil {
		return err
	}

	for _, n := range notes {
		p.PrintHint("Note: %s", n)
	}

	return nil
}

// buildRows turns the running instances into list rows (with deploysApi
// when apiID is set) and the stderr notes about them.
func buildRows(f *factory.Factory, instances []map[string]any, apiID string, apiTags []string) ([]any, []string) {
	rows := make([]any, 0, len(instances))
	unknown := unknownTags(f, instances)
	now := gatewayNow()

	var notes []string

	for _, inst := range instances {
		tags := stringList(inst["tags"])
		row := map[string]any{
			"id": inst["id"], "event": inst["event"], "hostname": inst["hostname"], "ip": inst["ip"],
			"port": inst["port"], "state": inst["state"], "version": inst["version"], "tags": tags,
			"tenant": inst["tenant"], "lastHeartbeatAt": inst["last_heartbeat_at"],
		}

		notes = append(notes, rowNotes(row, inst, unknown, now)...)

		if apiID != "" {
			row["deploysApi"] = apim.GatewayServes(tags, apiTags)
		}

		rows = append(rows, row)
	}

	return rows, notes
}

// gatewayNow is a seam for tests.
var gatewayNow = time.Now

// unknownTags is, per gateway hostname (or id), the tags it reports that
// the organization does not define. Best effort: nil when the tag list
// cannot be read.
func unknownTags(f *factory.Factory, instances []map[string]any) map[string][]string {
	keys, err := apim.OrgTagKeys(f.APIM())
	if err != nil {
		return nil
	}

	return apim.UnknownGatewayTags(instances, keys)
}

// rowNotes adds unknownTags and heartbeatStale to a row and returns the
// stderr notes for them. Server strings are sanitised (SEC-10).
func rowNotes(row, inst map[string]any, unknown map[string][]string, now time.Time) []string {
	name := cmdutil.StringField(inst, "hostname")
	if name == "" {
		name = cmdutil.StringField(inst, "id")
	}

	var notes []string

	if u := unknown[name]; len(u) > 0 {
		row["unknownTags"] = u
		notes = append(notes, fmt.Sprintf("gateway %s reports sharding tag(s) [%s] that the organization does not define: "+
			"no API can carry them until they are created ('gctl apim tag create <key>')",
			clierr.Sanitize(name), clierr.Sanitize(strings.Join(u, ","))))
	}

	if age, ok := apim.HeartbeatAge(inst, now); !ok || age > apim.DefaultStaleAfter {
		row["heartbeatStale"] = true
		notes = append(notes, fmt.Sprintf("gateway %s sent no heartbeat for over %s: it may have stopped without deregistering",
			clierr.Sanitize(name), apim.DefaultStaleAfter))
	}

	return notes
}

func tagsColumn(i any) string {
	m, _ := i.(map[string]any)

	tags, isStrings := m["tags"].([]string)
	if !isStrings {
		tags = stringList(m["tags"])
	}

	if len(tags) == 0 {
		return "(none: all APIs)"
	}

	return strings.Join(tags, ",")
}

func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))

	for _, it := range items {
		if s, ok := it.(string); ok && s != "" {
			out = append(out, s)
		}
	}

	return out
}

// shortVersion keeps "4.14.0" of "4.14.0 (build: 2338405) revision#...".
func shortVersion(v string) string {
	if i := strings.Index(v, " ("); i > 0 {
		return v[:i]
	}

	return v
}
