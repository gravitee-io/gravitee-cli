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

package aicmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// Paging limits for list commands.
const (
	DefaultPerPage = 10
	MaxPerPage     = 1000
	// FetchAllCap is the most items --all collects before setting truncated.
	FetchAllCap = 10000
)

// Pagination is the normalised, 1-based pagination of every ai list.
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"perPage"`
	TotalCount int `json:"totalCount"`
	PageCount  int `json:"pageCount"`
}

// ListEnvelope is the one list shape, with or without --all:
// {"data":[…],"pagination":{…},"truncated":bool}. Items are raw, already
// redacted server objects.
type ListEnvelope struct {
	Data       []json.RawMessage `json:"data"`
	Pagination Pagination        `json:"pagination"`
	Truncated  bool              `json:"truncated"`
	// MoreHint replaces "add --all for every item, or --page" in the
	// stderr note of a page shorter than its total, for a list that has
	// no paging (a server-capped search).
	MoreHint string `json:"-"`
}

// NewListEnvelope builds an envelope; data is never null and pageCount is
// derived from total and perPage.
func NewListEnvelope(items []json.RawMessage, page, perPage, total int, truncated bool) ListEnvelope {
	if items == nil {
		items = []json.RawMessage{}
	}

	pageCount := 0
	if perPage > 0 && total > 0 {
		pageCount = (total + perPage - 1) / perPage
	}

	return ListEnvelope{
		Data:       items,
		Pagination: Pagination{Page: page, PerPage: perPage, TotalCount: total, PageCount: pageCount},
		Truncated:  truncated,
	}
}

// PageOpts are the paging flags of a list leaf.
type PageOpts struct {
	Page    int
	PerPage int
	All     bool
}

// AddPageFlags registers --page (1-based), --per-page and --all.
func AddPageFlags(cmd *cobra.Command, opts *PageOpts) {
	cmd.Flags().IntVar(&opts.Page, "page", 1, "Page number (1-based)")
	cmd.Flags().IntVar(&opts.PerPage, "per-page", DefaultPerPage, "Items per page")
	cmd.Flags().BoolVar(&opts.All, "all", false, "Fetch every page (same JSON envelope as a single page)")
}

// Validate rejects a page below 1 or a page size outside 1..MaxPerPage.
func (o PageOpts) Validate() error {
	if o.Page < 1 {
		return clierr.Usage("--page must be 1 or more (pages are 1-based), got %d", o.Page)
	}

	if o.PerPage < 1 || o.PerPage > MaxPerPage {
		return clierr.Usage("--per-page must be between 1 and %d, got %d", MaxPerPage, o.PerPage)
	}

	return nil
}

// Column is one table column; Value receives a decoded item.
type Column struct {
	Value func(item map[string]any) string
	Name  string
}

// Field returns a top-level scalar of an item as a string.
func Field(item map[string]any, key string) string {
	switch v := item[key].(type) {
	case string:
		return v
	case bool, float64, json.Number:
		return fmt.Sprint(v)
	default:
		return ""
	}
}

// PrintList prints a list envelope: the envelope for json/yaml, one validated
// id per line for -o id, otherwise a sanitised table plus a paging hint. A
// truncated list always adds exactly one stderr warning line.
func PrintList(f *factory.Factory, env ListEnvelope, columns []Column) error {
	p := NewPrinter(f)

	if env.Truncated {
		p.Warn("output truncated at %d items; narrow the query", len(env.Data))
	} else if n := len(env.Data); env.Pagination.TotalCount > n && env.Pagination.PageCount > 1 {
		// One page of a longer list must not look complete.
		if env.MoreHint != "" {
			p.Hint("showing %d of %d; %s", n, env.Pagination.TotalCount, env.MoreHint)
		} else {
			p.Hint("showing %d of %d (page %d of %d); add --all for every item, or --page", n,
				env.Pagination.TotalCount, env.Pagination.Page, env.Pagination.PageCount)
		}
	}

	switch p.format {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(env)
	case printer.FormatID:
		return printIDs(p, env.Data)
	default:
		return printTable(p, env, columns)
	}
}

func decodeItems(data []json.RawMessage) []map[string]any {
	items := make([]map[string]any, 0, len(data))

	for _, raw := range data {
		var m map[string]any

		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()

		if err := dec.Decode(&m); err != nil {
			m = map[string]any{}
		}

		items = append(items, m)
	}

	return items
}

// printIDs prints only ids that pass client.ValidatePrintableID, so piping into xargs
// is safe; others are counted in one stderr warning.
func printIDs(p *Printer, data []json.RawMessage) error {
	if p.quiet {
		return nil
	}

	var b strings.Builder

	skipped := 0

	for _, item := range decodeItems(data) {
		id := Field(item, "id")
		if id == "" {
			continue
		}

		if client.ValidatePrintableID(id) != nil {
			skipped++

			continue
		}

		b.WriteString(id + "\n")
	}

	if skipped > 0 {
		p.Warn("%d item(s) with an unsafe id were not printed", skipped)
	}

	_, err := p.out.Write([]byte(b.String()))

	return err
}

func printTable(p *Printer, env ListEnvelope, columns []Column) error {
	if p.quiet {
		return nil
	}

	items := decodeItems(env.Data)
	if len(items) == 0 {
		_, err := p.out.Write([]byte("No results found.\n"))

		return err
	}

	rows := make([][]string, 0, len(items)+1)

	if !p.noHeaders {
		header := make([]string, len(columns))
		for i, c := range columns {
			header[i] = strings.ToUpper(c.Name)
		}

		rows = append(rows, header)
	}

	for _, item := range items {
		row := make([]string, len(columns))
		for i, c := range columns {
			row[i] = Cell(c.Value(item))
		}

		rows = append(rows, row)
	}

	if _, err := p.out.Write([]byte(renderRows(rows))); err != nil {
		return err
	}

	printPagingHint(p, env, len(items))

	return nil
}

func renderRows(rows [][]string) string {
	widths := map[int]int{}

	for _, row := range rows {
		for i, cell := range row {
			if n := len([]rune(cell)); n > widths[i] {
				widths[i] = n
			}
		}
	}

	var b strings.Builder

	for _, row := range rows {
		for i, cell := range row {
			if i > 0 {
				b.WriteString("  ")
			}

			if i < len(row)-1 {
				cell += strings.Repeat(" ", widths[i]-len([]rune(cell)))
			}

			b.WriteString(cell)
		}

		b.WriteString("\n")
	}

	return b.String()
}

func printPagingHint(p *Printer, env ListEnvelope, shown int) {
	pg := env.Pagination
	if env.Truncated || pg.TotalCount == 0 || pg.PerPage == 0 {
		return
	}

	start := (pg.Page-1)*pg.PerPage + 1
	if pg.PageCount <= 1 || shown == pg.TotalCount {
		start = 1
	}

	hint := ""
	if shown < pg.TotalCount {
		hint = " Use --all to fetch all results."
	}

	p.Hint("Showing %d-%d of %d.%s", start, start+shown-1, pg.TotalCount, hint)
}
