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

package instance

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type listOptions struct {
	factory        *factory.Factory
	includeStopped bool
	page           int
	perPage        int
	all            bool
	staleAfter     time.Duration
}

// instanceNow is a seam for tests.
var instanceNow = time.Now

func newListCmd(f *factory.Factory) *cobra.Command {
	opts := &listOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List gateway instances",
		Long: `List the gateway instances that report to the management API.

The HEARTBEAT column reads "stale" for a STARTED instance whose last heartbeat
is older than --stale-after (a gateway sends one every 5 s by default): it may
have stopped without deregistering, and the deployments it reports cannot be
trusted; "ok" otherwise, "-" for a stopped instance. gctl also prints a hint on
stderr when a STARTED instance is stale. -o json/yaml adds heartbeatAgeSeconds
(when the instance has a heartbeat) and stale (the same rule) to each item; the
server's fields, last_heartbeat_at included, are kept as sent. A gateway picks a deployment up on its
next sync (every 5 s by default): 'gctl apim api deploy --wait-gateways' waits
for the gateways that deploy an API.
` + apim.OutageHelp,
		Example: `  gctl apim instance list
  gctl apim instance list --include-stopped --all -o json
  gctl apim instance list --stale-after 1m`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.ValidatePagination(opts.page, opts.perPage); err != nil {
				return err
			}

			if opts.staleAfter <= 0 {
				return clierr.Usage("--stale-after must be positive")
			}

			return opts.run()
		},
	}

	cmd.Flags().BoolVar(&opts.includeStopped, "include-stopped", false, "Also list stopped and unknown instances")
	cmd.Flags().IntVar(&opts.page, "page", 1, "Page number")
	cmd.Flags().IntVar(&opts.perPage, "per-page", 10, "Results per page")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Fetch all pages")
	cmd.Flags().DurationVar(&opts.staleAfter, "stale-after", apim.DefaultStaleAfter, "Heartbeat age after which a STARTED instance reads stale")

	return readLeaf(cmd)
}

func (o *listOptions) params(page int) apim.ListInstancesParams {
	return apim.ListInstancesParams{IncludeStopped: o.includeStopped, Page: page, PerPage: o.perPage}
}

func (o *listOptions) run() error {
	f := o.factory

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if o.all {
		return o.fetchAll(p)
	}

	resp, err := f.APIM().ListInstances(o.params(o.page))
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		resp.Data = o.withHeartbeat(resp.Data)

		return p.PrintDetail(resp)
	}

	if err := p.PrintList(resp.Data, o.columns()); err != nil {
		return err
	}

	o.staleHint(p, resp.Data)

	pg := resp.Pagination
	cmdutil.PrintPaginationHint(p, pg.Page, pg.PerPage, pg.PageCount, pg.TotalCount, pg.PageItemsCount, false)

	return nil
}

func (o *listOptions) fetchAll(p *printer.Printer) error {
	f := o.factory

	all, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListInstances(o.params(page))
	})
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(o.withHeartbeat(all))
	}

	if err := p.PrintList(all, o.columns()); err != nil {
		return err
	}

	o.staleHint(p, all)

	if len(all) > 0 {
		p.PrintHint("Showing %d results.", len(all))
	}

	return nil
}

func (o *listOptions) columns() []printer.Column {
	now := instanceNow()

	return append(instanceColumns(), printer.Column{Name: "Heartbeat", Value: func(i any) string {
		return heartbeatState(i, now, o.staleAfter)
	}})
}

// heartbeatState is "stale" for a STARTED instance whose heartbeat is older
// than staleAfter (or missing), "ok" for another STARTED one, "-" else.
// withHeartbeat adds heartbeatAgeSeconds (when the instance has a
// heartbeat) and stale (a STARTED instance whose heartbeat is older than
// --stale-after, or missing) to each structured item, so a script needs no
// epoch arithmetic (FB-44). The server's own fields are kept as they are.
func (o *listOptions) withHeartbeat(items []json.RawMessage) []json.RawMessage {
	now := instanceNow()
	out := make([]json.RawMessage, 0, len(items))

	for _, raw := range items {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			out = append(out, raw)

			continue
		}

		if age, ok := apim.HeartbeatAge(m, now); ok {
			m["heartbeatAgeSeconds"] = int64(age / time.Second)
		}

		m["stale"] = heartbeatState(m, now, o.staleAfter) == "stale"

		data, err := json.Marshal(m)
		if err != nil {
			out = append(out, raw)

			continue
		}

		out = append(out, data)
	}

	return out
}

func heartbeatState(item any, now time.Time, staleAfter time.Duration) string {
	m, _ := item.(map[string]any)
	if cmdutil.StringField(m, "state") != "STARTED" {
		return "-"
	}

	if age, ok := apim.HeartbeatAge(m, now); ok && age <= staleAfter {
		return "ok"
	}

	return "stale"
}

// staleHint names the STARTED instances with a stale heartbeat on stderr.
func (o *listOptions) staleHint(p *printer.Printer, items []json.RawMessage) {
	now := instanceNow()

	var stale []string

	for _, raw := range items {
		var it map[string]any
		if json.Unmarshal(raw, &it) != nil {
			continue
		}

		if heartbeatState(it, now, o.staleAfter) == "stale" {
			stale = append(stale, clierr.Sanitize(cmdutil.StringField(it, "hostname")))
		}
	}

	if len(stale) > 0 {
		p.PrintHint("%s", fmt.Sprintf("Hint: %d STARTED instance(s) sent no heartbeat for over %s (%s): they may have stopped "+
			"without deregistering, so they may not serve the current deployments.", len(stale), o.staleAfter, strings.Join(stale, ", ")))
	}
}

func instanceColumns() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Event", Value: func(i any) string { return cmdutil.StringField(i, "event") }},
		{Name: "Hostname", Value: func(i any) string { return cmdutil.StringField(i, "hostname") }},
		{Name: "State", Value: func(i any) string { return cmdutil.StringField(i, "state") }},
		{Name: "Version", Value: func(i any) string { return shortVersion(cmdutil.StringField(i, "version")) }},
		{Name: "Tags", Value: func(i any) string { return listField(i, "tags") }},
		{Name: "Started", Value: func(i any) string { return cmdutil.TimestampField(i, "started_at") }},
		{Name: "Last Heartbeat", Value: func(i any) string { return cmdutil.TimestampField(i, "last_heartbeat_at") }},
	}
}

// shortVersion keeps "4.14.0" of "4.14.0 (build: 2338405) revision#...".
func shortVersion(v string) string {
	if i := strings.Index(v, " ("); i > 0 {
		return v[:i]
	}

	return v
}

// listField joins a string array field with commas.
func listField(item any, key string) string {
	m, ok := item.(map[string]any)
	if !ok {
		return ""
	}

	arr, ok := m[key].([]any)
	if !ok {
		return ""
	}

	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}

	return strings.Join(out, ",")
}
