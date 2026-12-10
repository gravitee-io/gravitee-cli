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

package audit

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type listOptions struct {
	factory  *factory.Factory
	domainID *string
	typeFlag string
	status   string
	from     string
	to       string
	since    string
	user     string
	client   string
	page     int
	perPage  int
	all      bool

	fromMillis string
	toMillis   string
}

func newListCmd(f *factory.Factory, domainID *string) *cobra.Command {
	opts := &listOptions{factory: f, domainID: domainID}

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List domain audits",
		Long: `List the audit events of a domain, newest first.

--user and --client filter the events in gctl, so gctl reads every page in the
time range. Set --since or --from to keep the range small.`,
		Example: `  gctl am audit list --domain my-domain
  gctl am audit list --domain my-domain --type USER_LOGIN --status SUCCESS
  gctl am audit list --domain my-domain --type MFA_CHALLENGE --since 6h --client my-client
  gctl am audit list --domain my-domain --since 2d --user jdoe
  gctl am audit list --domain my-domain --from 2026-12-01 --to 2026-12-02T12:00:00Z
  gctl am audit list --domain my-domain --all`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.ValidatePagination(opts.page, opts.perPage); err != nil {
				return err
			}

			if (opts.user != "" || opts.client != "") && (cmd.Flags().Changed("page") || cmd.Flags().Changed("per-page")) {
				return fmt.Errorf("--page and --per-page do not apply with --user or --client, which read every event in the range")
			}

			if err := opts.resolveRange(time.Now()); err != nil {
				return err
			}

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&opts.typeFlag, "type", "", "Filter by audit type, such as USER_LOGIN or MFA_CHALLENGE")
	cmd.Flags().StringVar(&opts.status, "status", "", "Filter by status: SUCCESS or FAILURE")
	cmd.Flags().StringVar(&opts.from, "from", "", "Only events at or after this time: a date, an RFC 3339 time or epoch milliseconds")
	cmd.Flags().StringVar(&opts.to, "to", "", "Only events at or before this time: a date, an RFC 3339 time or epoch milliseconds")
	cmd.Flags().StringVar(&opts.since, "since", "", "Only events newer than this, such as 30m, 6h or 7d")
	cmd.Flags().StringVar(&opts.user, "user", "", "Only events where this user ID or username is the actor or the target")
	cmd.Flags().StringVar(&opts.client, "client", "", "Only events from this application, by client ID, application ID or name")
	cmd.Flags().IntVar(&opts.page, "page", 1, "Page number")
	cmd.Flags().IntVar(&opts.perPage, "per-page", 10, "Results per page")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Fetch all pages")
	cmd.MarkFlagsMutuallyExclusive("since", "from")

	return cmd
}

func (o *listOptions) resolveRange(now time.Time) error {
	if o.since != "" {
		d, err := parseSince(o.since)
		if err != nil {
			return err
		}
		o.fromMillis = strconv.FormatInt(now.Add(-d).UnixMilli(), 10)
	}

	if o.from != "" {
		ms, err := parseTime("--from", o.from, false)
		if err != nil {
			return err
		}
		o.fromMillis = ms
	}

	if o.to != "" {
		ms, err := parseTime("--to", o.to, true)
		if err != nil {
			return err
		}
		o.toMillis = ms
	}

	return nil
}

func parseSince(value string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.Atoi(days)
		if err == nil && n > 0 {
			return time.Duration(n) * 24 * time.Hour, nil
		}
	} else if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return d, nil
	}

	return 0, fmt.Errorf("invalid --since %q: use a duration such as 30m, 6h or 7d", value)
}

func parseTime(flag, value string, endOfDay bool) (string, error) {
	if _, err := strconv.ParseInt(value, 10, 64); err == nil {
		return value, nil
	}

	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return strconv.FormatInt(t.UnixMilli(), 10), nil
		}
	}

	if t, err := time.ParseInLocation("2006-01-02", value, time.Local); err == nil {
		if endOfDay {
			t = t.AddDate(0, 0, 1).Add(-time.Millisecond)
		}
		return strconv.FormatInt(t.UnixMilli(), 10), nil
	}

	return "", fmt.Errorf("invalid %s %q: use a date (2026-12-01), an RFC 3339 time (2026-12-01T09:00:00Z) or epoch milliseconds", flag, value)
}

func (o *listOptions) run() error {
	f := o.factory
	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if o.user != "" || o.client != "" {
		return o.fetchFiltered(f, p)
	}

	if o.all {
		return o.fetchAll(f, p)
	}

	return o.fetchPage(f, p, o.page)
}

func (o *listOptions) params(page int) am.ListAuditsParams {
	return am.ListAuditsParams{
		Type:    o.typeFlag,
		Status:  strings.ToUpper(o.status),
		From:    o.fromMillis,
		To:      o.toMillis,
		Page:    page,
		PerPage: o.perPage,
	}
}

func (o *listOptions) fetchPage(f *factory.Factory, p *printer.Printer, page int) error {
	resp, err := f.AM().ListAudits(*o.domainID, o.params(page-1)) // Convert 1-based CLI page to 0-based API page
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		raw, _ := json.Marshal(resp)
		return p.PrintDetail(json.RawMessage(raw))
	}

	if err := p.PrintList(resp.Data, Columns()); err != nil {
		return err
	}

	if resp.TotalCount > len(resp.Data) {
		hint := " Use --all to fetch all results."
		if o.all {
			hint = ""
		}

		p.PrintHint("Showing %d of %d.%s", len(resp.Data), resp.TotalCount, hint)
	} else if resp.TotalCount > 0 {
		p.PrintHint("Showing %d results.", len(resp.Data))
	}

	return nil
}

func (o *listOptions) fetchAll(f *factory.Factory, p *printer.Printer) error {
	allData, err := am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
		return f.AM().ListAudits(*o.domainID, o.params(page))
	}, o.perPage)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(allData)
	}

	if err := p.PrintList(allData, Columns()); err != nil {
		return err
	}

	if len(allData) > 0 {
		p.PrintHint("Showing %d results.", len(allData))
	}

	return nil
}

// fetchFiltered reads every page in the range and keeps the events that match
// --user and --client, because AM has no filter for an application or a user ID.
func (o *listOptions) fetchFiltered(f *factory.Factory, p *printer.Printer) error {
	svc := f.AM()
	all, err := am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
		params := o.params(page)
		params.PerPage = 100
		return svc.ListAudits(*o.domainID, params)
	}, 100)
	if err != nil {
		return err
	}

	matched := make([]json.RawMessage, 0)
	for _, raw := range all {
		var event auditEvent
		if err := json.Unmarshal(raw, &event); err != nil {
			return fmt.Errorf("failed to parse audit: %w", err)
		}
		if event.matches(o.user, o.client) {
			matched = append(matched, raw)
		}
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(matched)
	}

	if err := p.PrintList(matched, Columns()); err != nil {
		return err
	}

	if len(matched) > 0 {
		p.PrintHint("Showing %d of %d events in the range.", len(matched), len(all))
	}
	if len(all) >= am.MaxItems {
		fmt.Fprintf(f.IOStreams.Err, "Warning: stopped after %d events, so older matches are missing. Narrow the range with --since or --from.\n", am.MaxItems)
	}

	return nil
}

type auditEntity struct {
	ID            string `json:"id"`
	AlternativeID string `json:"alternativeId"`
	DisplayName   string `json:"displayName"`
}

type auditEvent struct {
	AccessPoint auditEntity `json:"accessPoint"`
	Actor       auditEntity `json:"actor"`
	Target      auditEntity `json:"target"`
}

func (e auditEvent) matches(user, client string) bool {
	if user != "" && !e.Actor.is(user) && !e.Target.is(user) {
		return false
	}

	return client == "" || e.AccessPoint.is(client) || e.AccessPoint.DisplayName == client
}

func (e auditEntity) is(value string) bool {
	return e.ID == value || e.AlternativeID == value
}

func Columns() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Type", Value: func(i any) string { return cmdutil.StringField(i, "type") }},
		{Name: "Status", Value: func(i any) string {
			m, _ := i.(map[string]any)
			return cmdutil.StringField(m["outcome"], "status")
		}},
		{Name: "Actor", Value: func(i any) string {
			m, ok := i.(map[string]any)
			if !ok {
				return ""
			}

			actor, ok := m["actor"].(map[string]any)
			if !ok {
				return ""
			}

			if v, ok := actor["displayName"].(string); ok {
				return v
			}

			return ""
		}},
		{Name: "Target", Value: func(i any) string {
			m, ok := i.(map[string]any)
			if !ok {
				return ""
			}

			target, ok := m["target"].(map[string]any)
			if !ok {
				return ""
			}

			if v, ok := target["displayName"].(string); ok {
				return v
			}

			return ""
		}},
		{Name: "Timestamp", Value: func(i any) string {
			m, _ := i.(map[string]any)
			if ms, ok := m["timestamp"].(float64); ok {
				return time.UnixMilli(int64(ms)).Local().Format(time.RFC3339)
			}
			return cmdutil.StringField(i, "timestamp")
		}},
	}
}
