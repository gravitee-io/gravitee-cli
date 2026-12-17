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

// Package leaf holds the helpers shared by the wp12-observe groups
// (`gctl ai observe`, `gctl ai approval`, `gctl ai esm`): printing redacted
// documents, reading -f bodies and secrets, and running write and dangerous
// leaves through the confirmation model (SEC-05). It only builds on
// internal/aicmd and never touches the client.
package leaf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// Decode parses redacted JSON keeping numbers exact.
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("failed to parse the server response: %w", err)
	}

	return v, nil
}

// PrintObject prints one redacted server document: as is for json and
// yaml, its "id" for -o id, and one "key: value" line per top-level field
// for table (nested values are summarised).
func PrintObject(f *factory.Factory, data []byte) error {
	doc, err := Decode(data)
	if err != nil {
		return err
	}

	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(doc)
	case printer.FormatID:
		return printID(f, doc)
	}

	if f.Quiet {
		return nil
	}

	_, err = f.IOStreams.Out.Write([]byte(objectLines(doc)))

	return err
}

func printID(f *factory.Factory, doc any) error {
	m, _ := doc.(map[string]any)
	id, _ := m["id"].(string)

	if id == "" {
		aicmd.NewPrinter(f).Warn("the document has no id")

		return nil
	}

	if client.ValidatePrintableID(id) != nil {
		aicmd.NewPrinter(f).Warn("the id is unsafe to print")

		return nil
	}

	if f.Quiet {
		return nil
	}

	_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

	return err
}

// objectLines renders a document as sorted "key: value" lines.
func objectLines(doc any) string {
	m, ok := doc.(map[string]any)
	if !ok {
		return aicmd.Cell(Summary(doc)) + "\n"
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	var b strings.Builder

	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\n", aicmd.Cell(k), aicmd.Cell(Summary(m[k])))
	}

	return b.String()
}

// Summary renders a value for one table cell: scalars as is, objects and
// arrays by size.
func Summary(v any) string {
	switch n := v.(type) {
	case nil:
		return ""
	case string:
		return n
	case json.Number, bool, float64:
		return fmt.Sprint(n)
	case map[string]any:
		return fmt.Sprintf("{%d keys}", len(n))
	case []any:
		scalars := make([]string, 0, len(n))

		for _, e := range n {
			switch e.(type) {
			case map[string]any, []any:
				return fmt.Sprintf("[%d items]", len(n))
			}

			scalars = append(scalars, Summary(e))
		}

		return strings.Join(scalars, ",")
	default:
		return fmt.Sprint(n)
	}
}

// Col is a table column reading one top-level (or dotted) field.
func Col(name, path string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string { return Summary(Dig(item, path)) }}
}

// Dig reads a dotted path ("authz.decision") from a decoded object.
func Dig(v any, path string) any {
	cur := v

	for _, k := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}

		cur = m[k]
	}

	return cur
}

// PrintPage prints a gamma page as the house list envelope.
func PrintPage(f *factory.Factory, page gamma.Page, columns []aicmd.Column) error {
	env := aicmd.NewListEnvelope(page.Items, page.Page, page.PerPage, page.TotalCount, page.Truncated)

	return aicmd.PrintList(f, env, columns)
}

// PrintItems prints a document that is a bare array, or an object whose
// itemsKey holds an array (e.g. "data"), as the house list envelope. The
// server's pagination is kept when the document has one (a first page of
// a longer list is never reported as the whole list); otherwise the items
// are one complete page. A document that says "truncated": true (the
// metric-definitions list) is printed as a truncated list. Other documents
// are printed as objects.
func PrintItems(f *factory.Factory, data []byte, itemsKey string, columns []aicmd.Column) error {
	var (
		raw []json.RawMessage
		obj struct {
			Truncated  bool `json:"truncated"`
			Pagination *struct {
				Page       int `json:"page"`
				PerPage    int `json:"perPage"`
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}
	)

	if err := json.Unmarshal(data, &raw); err != nil {
		var doc map[string]json.RawMessage
		if json.Unmarshal(data, &doc) != nil || itemsKey == "" || json.Unmarshal(doc[itemsKey], &raw) != nil {
			return PrintObject(f, data)
		}

		_ = json.Unmarshal(data, &obj)
	}

	if raw == nil {
		raw = []json.RawMessage{}
	}

	page := gamma.Page{Items: raw, Page: 1, PerPage: len(raw), TotalCount: len(raw), Truncated: obj.Truncated}

	if p := obj.Pagination; p != nil && p.TotalCount >= len(raw) {
		page.Page, page.PerPage, page.TotalCount = max(p.Page, 1), max(p.PerPage, len(raw)), p.TotalCount
	}

	return PrintPage(f, page, columns)
}

// PageFlags converts the house paging flags into service list options.
func PageFlags(o aicmd.PageOpts) gamma.ListOpts {
	return gamma.ListOpts{Page: o.Page, PerPage: o.PerPage, All: o.All}
}

// FindByName returns the id of the first listed item whose name is exactly
// name (a server-side text search may also return near matches).
func FindByName(p gamma.Page, name string) (string, bool) {
	for _, raw := range p.Items {
		var it struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &it) == nil && it.Name == name {
			return it.ID, true
		}
	}

	return "", false
}
