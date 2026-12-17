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

package apikey

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type listOptions struct {
	factory      *factory.Factory
	apiID        string
	subscription string
	page         int
	perPage      int
	all          bool
}

func newListCmd(f *factory.Factory) *cobra.Command {
	opts := &listOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "list --api <apiId> --subscription <subId>",
		Short: "List API keys for a subscription",
		Long: `List the API keys of a subscription. The key itself is masked in every output
format (gctl and gctl-ro alike); write one to a new 0600 file with
'gctl ai subscription key reveal --api <apiId> <subId> -f <file>' (any v4 API).
The ID column is the key id that revoke and reactivate take.`,
		Example: `  gctl apim api-key list --api 8a7b3c4d --subscription aaaa1111
  gctl apim api-key list --api 8a7b3c4d --subscription aaaa1111 --all`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run()
		},
	}

	cmdutil.AddAPIFlag(cmd, &opts.apiID)
	cmd.Flags().StringVar(&opts.subscription, "subscription", "", "Subscription ID (required)")
	cmd.Flags().IntVar(&opts.page, "page", 1, "Page number")
	cmd.Flags().IntVar(&opts.perPage, "per-page", 10, "Results per page")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Fetch all pages")

	_ = cmd.MarkFlagRequired("subscription")
	cmdmeta.SecretOutputFields(cmd, "data[].key")

	return cmd
}

func (o *listOptions) run() error {
	f := o.factory
	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if o.all {
		return o.fetchAll(f, p)
	}

	return o.fetchPage(f, p, o.page)
}

func (o *listOptions) fetchPage(f *factory.Factory, p *printer.Printer, page int) error {
	resp, err := f.APIM().ListAPIKeys(o.apiID, o.subscription, page, o.perPage)
	if err != nil {
		return err
	}

	data, found := maskKeys(resp.Data)
	masked := *resp
	masked.Data = data

	defer noteMasked(f.IOStreams.Err, found, o.apiID, o.subscription)

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(masked)
	}

	if err := p.PrintList(masked.Data, apiKeyColumns()); err != nil {
		return err
	}

	pg := resp.Pagination
	cmdutil.PrintPaginationHint(p, pg.Page, pg.PerPage, pg.PageCount, pg.TotalCount, pg.PageItemsCount, o.all)

	return nil
}

func (o *listOptions) fetchAll(f *factory.Factory, p *printer.Printer) error {
	allData, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListAPIKeys(o.apiID, o.subscription, page, o.perPage)
	})
	if err != nil {
		return err
	}

	allData, found := maskKeys(allData)
	defer noteMasked(f.IOStreams.Err, found, o.apiID, o.subscription)

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(allData)
	}

	if err := p.PrintList(allData, apiKeyColumns()); err != nil {
		return err
	}

	if len(allData) > 0 {
		p.PrintHint("Showing %d results.", len(allData))
	}

	return nil
}

func apiKeyColumns() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Key", Value: func(i any) string { return cmdutil.StringField(i, "key") }},
		{Name: "Revoked", Value: func(i any) string { return boolField(i, "revoked") }},
		{Name: "Expired", Value: func(i any) string { return boolField(i, "expired") }},
		{Name: "Created", Value: func(i any) string { return cmdutil.TimestampField(i, "createdAt") }},
		{Name: "Expire At", Value: func(i any) string {
			s := cmdutil.StringField(i, "expireAt")
			if s == "" {
				return "-"
			}

			return s
		}},
	}
}
