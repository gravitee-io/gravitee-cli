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

type auditOptions struct {
	factory *factory.Factory
	events  []string
	from    int64
	to      int64
	page    int
	perPage int
	all     bool
	types   bool
}

func newAuditCmd(f *factory.Factory) *cobra.Command {
	opts := &auditOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "audit <apiId>",
		Short: "Show the audit log of an API (who changed what), newest first",
		Long: `Show the audit log of any API (V2 or V4, AI APIs included): the event
(API_UPDATED, PLAN_CREATED, ...), who did it and when, from the management v2
audit of the API. Each entry's patch (a JSON patch of the definition) is printed
redacted, like a document: endpoint credentials never appear. --event filters
by event type; --types lists the event types instead.

Same data as 'gctl ai deployable audit <apiId>' for an AI API, on any API.`,
		Example: `  gctl apim api audit /my/api
  gctl apim api audit 8a7b3c4d-1234-5678-abcd-ef0123456789 --event API_UPDATED --all -o json
  gctl apim api audit /my/api --types`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return opts.run(args[0])
		},
	}

	cmd.Flags().StringSliceVar(&opts.events, "event", nil, "Only entries of this event type (repeatable), e.g. API_UPDATED")
	cmd.Flags().Int64Var(&opts.from, "from", 0, "Only entries at or after this time (epoch milliseconds)")
	cmd.Flags().Int64Var(&opts.to, "to", 0, "Only entries at or before this time (epoch milliseconds)")
	cmd.Flags().IntVar(&opts.page, "page", 1, "Page number")
	cmd.Flags().IntVar(&opts.perPage, "per-page", 10, "Results per page")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Fetch all pages")
	cmd.Flags().BoolVar(&opts.types, "types", false, "List the audit event types of the API instead")
	cmdmeta.UntrustedOutputFields(cmd, "user.displayName", "reference.name", "patch")

	return readLeaf(cmd)
}

func (o *auditOptions) run(arg string) error {
	f := o.factory

	if err := cmdutil.RequireContext(f); err != nil {
		return err
	}

	if err := cmdutil.ValidatePagination(o.page, o.perPage); err != nil {
		return err
	}

	apiID, err := resolveValidID(f, arg)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if o.types {
		data, lerr := f.APIM().ListAPIAuditEvents(apiID)
		if lerr != nil {
			return lerr
		}

		return p.PrintDetail(data)
	}

	params := func(page int) apim.ListAuditsParams {
		return apim.ListAuditsParams{Events: o.events, From: o.from, To: o.to, Page: page, PerPage: o.perPage}
	}

	if o.all {
		all, ferr := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
			return f.APIM().ListAPIAudits(apiID, params(page))
		})
		if ferr != nil {
			return ferr
		}

		if f.OutputFormat != printer.FormatTable {
			return p.PrintDetail(all)
		}

		return p.PrintList(all, auditColumns())
	}

	resp, err := f.APIM().ListAPIAudits(apiID, params(o.page))
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(resp)
	}

	if err := p.PrintList(resp.Data, auditColumns()); err != nil {
		return err
	}

	pg := resp.Pagination
	cmdutil.PrintPaginationHint(p, pg.Page, pg.PerPage, pg.PageCount, pg.TotalCount, pg.PageItemsCount, false)

	return nil
}

func auditColumns() []printer.Column {
	return cmdutil.SafeColumns(auditColumnsRaw())
}

func auditColumnsRaw() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Event", Value: func(i any) string { return cmdutil.StringField(i, "event") }},
		{Name: "User", Value: func(i any) string {
			if m, ok := i.(map[string]any); ok {
				return cmdutil.StringField(m["user"], "displayName")
			}

			return ""
		}},
		{Name: "Created", Value: func(i any) string { return cmdutil.TimestampField(i, "createdAt") }},
	}
}
