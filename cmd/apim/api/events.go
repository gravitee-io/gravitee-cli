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

package api

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// eventListOptions drives events and deployments: both list the events of
// one API (management v2 GET .../apis/{apiId}/events), newest first.
type eventListOptions struct {
	factory *factory.Factory
	apiID   string
	types   []string
	from    int64
	to      int64
	page    int
	perPage int
	all     bool
	columns []printer.Column
	// hint is printed on stderr after a non-empty table.
	hint func(apiID string) string
}

func newEventsCmd(f *factory.Factory) *cobra.Command {
	opts := &eventListOptions{factory: f, columns: eventColumns()}

	cmd := &cobra.Command{
		Use:   "events <apiId>",
		Short: "List the events of an API (deployments, starts, stops), newest first",
		Long: `List the events of an API, newest first: PUBLISH_API (a deployment), START_API,
STOP_API and the other API event types, with who triggered them and when.

The payload of an event (a full API definition, which can hold secrets) is never
printed, in any output format. 'gctl apim api deployments' lists only the
PUBLISH_API events, with their deployment number and label.`,
		Example: `  gctl apim api events /my/api
  gctl apim api events 8a7b3c4d-1234-5678-abcd-ef0123456789 --type START_API --type STOP_API -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return opts.run(args[0])
		},
	}

	cmd.Flags().StringSliceVar(&opts.types, "type", nil, "Only events of this type (repeatable), e.g. PUBLISH_API, START_API, STOP_API")
	cmd.Flags().Int64Var(&opts.from, "from", 0, "Only events created at or after this time (epoch milliseconds)")
	cmd.Flags().Int64Var(&opts.to, "to", 0, "Only events created at or before this time (epoch milliseconds)")
	addEventPageFlags(cmd, opts)

	return readLeaf(cmd)
}

func newDeploymentsCmd(f *factory.Factory) *cobra.Command {
	opts := &eventListOptions{
		factory: f,
		types:   []string{apim.EventTypePublishAPI},
		columns: deploymentColumns(),
		hint: func(apiID string) string {
			return "Roll back to a deployment: gctl apim api rollback " + apiID + " --to <ID> --dry-run"
		},
	}

	cmd := &cobra.Command{
		Use:   "deployments <apiId>",
		Short: "List the deployments of an API, newest first",
		Long: `List the deployments of an API (its PUBLISH_API events), newest first: the
deployment number, the label given with 'gctl apim api deploy --label', who
deployed and when. The ID column is the event id that
'gctl apim api rollback <apiId> --to <ID>' restores.

The payload of a deployment (the deployed API definition, which can hold
secrets) is never printed. To see the definition itself, use
'gctl apim api export'.`,
		Example: `  gctl apim api deployments /my/api
  gctl apim api deployments 8a7b3c4d-1234-5678-abcd-ef0123456789 --all -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return opts.run(args[0])
		},
	}

	addEventPageFlags(cmd, opts)

	return readLeaf(cmd)
}

func addEventPageFlags(cmd *cobra.Command, opts *eventListOptions) {
	cmd.Flags().IntVar(&opts.page, "page", 1, "Page number")
	cmd.Flags().IntVar(&opts.perPage, "per-page", 10, "Results per page")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Fetch all pages")
}

func (o *eventListOptions) run(arg string) error {
	f := o.factory

	if err := cmdutil.RequireContext(f); err != nil {
		return err
	}

	if err := cmdutil.ValidatePagination(o.page, o.perPage); err != nil {
		return err
	}

	apiID, err := f.APIM().ResolveAPI(arg)
	if err != nil {
		return err
	}

	o.apiID = apiID

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if o.all {
		return o.fetchAll(p)
	}

	return o.fetchPage(p)
}

func (o *eventListOptions) params(page int) apim.ListEventsParams {
	return apim.ListEventsParams{Types: o.types, From: o.from, To: o.to, Page: page, PerPage: o.perPage}
}

func (o *eventListOptions) fetchPage(p *printer.Printer) error {
	resp, err := o.factory.APIM().ListAPIEvents(o.apiID, o.params(o.page))
	if err != nil {
		return err
	}

	if o.factory.OutputFormat != printer.FormatTable {
		return p.PrintDetail(resp)
	}

	if err := p.PrintList(resp.Data, o.columns); err != nil {
		return err
	}

	pg := resp.Pagination
	cmdutil.PrintPaginationHint(p, pg.Page, pg.PerPage, pg.PageCount, pg.TotalCount, pg.PageItemsCount, false)
	o.printHint(p, len(resp.Data))

	return nil
}

func (o *eventListOptions) fetchAll(p *printer.Printer) error {
	all, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return o.factory.APIM().ListAPIEvents(o.apiID, o.params(page))
	})
	if err != nil {
		return err
	}

	if o.factory.OutputFormat != printer.FormatTable {
		return p.PrintDetail(all)
	}

	if err := p.PrintList(all, o.columns); err != nil {
		return err
	}

	if len(all) > 0 {
		p.PrintHint("Showing %d results.", len(all))
	}

	o.printHint(p, len(all))

	return nil
}

func (o *eventListOptions) printHint(p *printer.Printer, shown int) {
	if o.hint != nil && shown > 0 {
		p.PrintHint("%s", o.hint(o.apiID))
	}
}

func eventColumns() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Type", Value: func(i any) string { return cmdutil.StringField(i, "type") }},
		{Name: "Deployment", Value: func(i any) string { return eventProperty(i, "DEPLOYMENT_NUMBER") }},
		{Name: "Label", Value: func(i any) string { return eventProperty(i, "DEPLOYMENT_LABEL") }},
		{Name: "User", Value: eventUser},
		{Name: "Created", Value: func(i any) string { return cmdutil.TimestampField(i, "createdAt") }},
	}
}

func deploymentColumns() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Number", Value: func(i any) string { return eventProperty(i, "DEPLOYMENT_NUMBER") }},
		{Name: "Label", Value: func(i any) string { return eventProperty(i, "DEPLOYMENT_LABEL") }},
		{Name: "User", Value: eventUser},
		{Name: "Created", Value: func(i any) string { return cmdutil.TimestampField(i, "createdAt") }},
	}
}

// eventProperty reads properties.<key> of an event.
func eventProperty(item any, key string) string {
	m, ok := item.(map[string]any)
	if !ok {
		return ""
	}

	return cmdutil.StringField(m["properties"], key)
}

// eventUser is the initiator's display name, else the USER property (an id).
func eventUser(item any) string {
	if m, ok := item.(map[string]any); ok {
		if name := cmdutil.StringField(m["initiator"], "displayName"); name != "" {
			return name
		}
	}

	return eventProperty(item, "USER")
}

// readLeaf annotates a read leaf for 'gctl commands --json'.
func readLeaf(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}
