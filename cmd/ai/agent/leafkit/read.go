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

package leafkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// FetchOne reads one redacted document.
type FetchOne func(svc gamma.Service, args []string) ([]byte, error)

// Get builds a read leaf printing one redacted server object: the raw
// object for json and yaml (01 §5.4), "key: value" lines of its scalar
// fields for table, and its id for -o id. An empty answer (HTTP 204) prints
// {} and the empty note on stderr.
func Get(f *factory.Factory, spec Spec, empty string, fetch FetchOne) *cobra.Command {
	return GetWith(f, spec, empty, nil, fetch)
}

// GetWith is Get with the leaf's own flags.
func GetWith(f *factory.Factory, spec Spec, empty string, flags func(cmd *cobra.Command), fetch FetchOne) *cobra.Command {
	cmd := newLeaf(spec)

	if flags != nil {
		flags(cmd)
	}

	cmd.RunE = func(_ *cobra.Command, args []string) error {
		data, err := fetch(Service(f), args)
		if err != nil {
			return err
		}

		return PrintDoc(f, data, empty)
	}

	return cmd
}

// PrintDoc prints one redacted document in the selected format.
func PrintDoc(f *factory.Factory, data []byte, empty string) error {
	p := aicmd.NewPrinter(f)

	if len(bytes.TrimSpace(data)) == 0 {
		if empty != "" {
			p.Hint("%s", empty)
		}

		data = []byte("{}")
	}

	var doc any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("failed to parse the server response")
	}

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(doc)
	case printer.FormatID:
		if f.Quiet {
			return nil
		}

		m, _ := doc.(map[string]any)

		id := Str(m, "id")
		if id == "" || client.ValidatePrintableID(id) != nil {
			p.Warn("the result has no printable id")

			return nil
		}

		_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

		return err
	default:
		if f.Quiet {
			return nil
		}

		_, err := f.IOStreams.Out.Write([]byte(textOf(doc)))

		return err
	}
}

// textOf renders a document for text mode: one sanitised "key: value" line
// per top-level field, sorted; nested values are summarised.
func textOf(doc any) string {
	var b strings.Builder

	switch t := doc.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}

		sort.Strings(keys)

		for _, k := range keys {
			fmt.Fprintf(&b, "%s: %s\n", aicmd.Cell(k), aicmd.Cell(summary(t[k])))
		}

		if len(keys) == 0 {
			b.WriteString("(empty)\n")
		}
	case []any:
		fmt.Fprintf(&b, "%d item(s)\n", len(t))
	default:
		b.WriteString(aicmd.Cell(summary(t)) + "\n")
	}

	return b.String()
}

func summary(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case map[string]any:
		return fmt.Sprintf("{%d field(s)}", len(t))
	case []any:
		return fmt.Sprintf("[%d item(s)]", len(t))
	default:
		return fmt.Sprint(t)
	}
}

// FetchPage reads one page (or every page) of a list.
type FetchPage func(svc gamma.Service, args []string, opts gamma.ListOpts) (gamma.Page, error)

// ListOpts configures List.
type ListOpts struct {
	Columns []aicmd.Column
	// ColumnsFor, when set, picks the columns at run time (after the flags
	// are parsed); it wins over Columns.
	ColumnsFor func() []aicmd.Column
	// Unpaged lists answer a bare array: no paging flags, one envelope.
	Unpaged bool
	// Flags adds the leaf's own filter flags.
	Flags func(cmd *cobra.Command)
	// Check validates the filter flags before any call.
	Check func() error
	// IDKey names the item field -o id prints when the items carry their
	// id under another key than "id" (json, yaml and table are unchanged).
	IDKey string
}

// List builds a read leaf printing the house list envelope.
func List(f *factory.Factory, spec Spec, lo ListOpts, fetch FetchPage) *cobra.Command {
	cmd := newLeaf(spec)

	var page aicmd.PageOpts
	if !lo.Unpaged {
		aicmd.AddPageFlags(cmd, &page)
	}

	if lo.Flags != nil {
		lo.Flags(cmd)
	}

	cmd.RunE = func(_ *cobra.Command, args []string) error {
		opts := gamma.ListOpts{All: true}

		if !lo.Unpaged {
			if err := page.Validate(); err != nil {
				return err
			}

			opts = gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All}
		}

		if lo.Check != nil {
			if err := lo.Check(); err != nil {
				return err
			}
		}

		pg, err := fetch(Service(f), args, opts)
		if err != nil {
			return err
		}

		columns := lo.Columns
		if lo.ColumnsFor != nil {
			columns = lo.ColumnsFor()
		}

		if aicmd.NewPrinter(f).Format() == printer.FormatID {
			pg.Items = idOutput(f, pg.Items, lo.IDKey)
		}

		return PrintPage(f, pg, columns)
	}

	return cmd
}

// idItems maps each item to {"id": item[key]}, for -o id only (the house
// id printer reads "id"; it still validates every value it prints).
func idItems(items []json.RawMessage, key string) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(items))

	for _, raw := range items {
		b, _ := json.Marshal(map[string]string{"id": Str(Decode(raw), key)})
		out = append(out, b)
	}

	return out
}

// idOutput prepares the items of a -o id list: IDKey maps them (idItems),
// and a list whose items carry no id at all (names or values, model list
// --providers) warns instead of printing nothing, as a document does.
func idOutput(f *factory.Factory, items []json.RawMessage, key string) []json.RawMessage {
	if key != "" {
		items = idItems(items, key)
	}

	if len(items) > 0 && !anyID(items) && !f.Quiet {
		aicmd.NewPrinter(f).Warn("the result has no printable id")
	}

	return items
}

// anyID reports whether one item carries a non-empty "id".
func anyID(items []json.RawMessage) bool {
	for _, raw := range items {
		if Str(Decode(raw), "id") != "" {
			return true
		}
	}

	return false
}

// PrintPage prints a normalised page as the list envelope.
func PrintPage(f *factory.Factory, pg gamma.Page, columns []aicmd.Column) error {
	perPage := pg.PerPage
	if perPage == 0 {
		perPage = len(pg.Items)
	}

	pageNo := pg.Page
	if pageNo == 0 {
		pageNo = 1
	}

	total := pg.TotalCount
	if total < len(pg.Items) {
		total = len(pg.Items)
	}

	items := pg.Items
	if items == nil {
		items = []json.RawMessage{}
	}

	return aicmd.PrintList(f, aicmd.NewListEnvelope(items, pageNo, perPage, total, pg.Truncated), columns)
}

// ValueCol is the single column of a list of plain strings.
func ValueCol(name string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string { return Str(item, "value") }}
}

// WrapStrings turns a page of JSON strings into {"value": …} objects, so
// that a bare string list keeps the list envelope's object items.
func WrapStrings(pg gamma.Page) gamma.Page {
	out := make([]json.RawMessage, 0, len(pg.Items))

	for _, raw := range pg.Items {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			out = append(out, raw)

			continue
		}

		b, _ := json.Marshal(map[string]string{"value": s})
		out = append(out, b)
	}

	pg.Items = out

	return pg
}
