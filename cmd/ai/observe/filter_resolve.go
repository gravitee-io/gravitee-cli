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

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// resolveEntry is one entry of a filters/resolve body.
type resolveEntry struct {
	FilterName string   `json:"filterName"`
	IDs        []string `json:"ids"`
}

var resolveColumns = []aicmd.Column{leaf.Col("filter", "filter"), leaf.Col("id", "id"), leaf.Col("label", "label")}

// resolveEntries checks a filters/resolve body before it is sent: only
// "entries", each with a filterName and a list of ids (the server answers
// 400 to other keys such as "values", spike SB-OBS-1).
func resolveEntries(body map[string]any) ([]resolveEntry, error) {
	if err := leaf.RefuseUnknown(body, []string{"entries"}, nil); err != nil {
		return nil, err
	}

	list, ok := body["entries"].([]any)
	if !ok || len(list) == 0 {
		return nil, clierr.Usage(`the body needs "entries": a list of {"filterName", "ids"}`)
	}

	out := make([]resolveEntry, 0, len(list))

	for i, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, clierr.Usage("entries[%d] is not an object", i)
		}

		if err := leaf.RefuseUnknown(m, []string{"filterName", "ids"}, nil); err != nil {
			return nil, err
		}

		data, _ := json.Marshal(m)

		var e resolveEntry
		if json.Unmarshal(data, &e) != nil || e.FilterName == "" || len(e.IDs) == 0 {
			return nil, clierr.Usage("entries[%d] needs a filterName and a non-empty list of ids (texts)", i)
		}

		out = append(out, e)
	}

	return out, nil
}

// printResolved prints the server's answer (JSON, YAML) or one table row
// per id sent; ids without a label are counted in a stderr warning.
func printResolved(f *factory.Factory, sent []resolveEntry, data []byte) error {
	var ans struct {
		Entries []struct {
			FilterName string         `json:"filterName"`
			Labels     map[string]any `json:"labels"`
		} `json:"entries"`
	}

	if json.Unmarshal(data, &ans) != nil {
		return leaf.PrintObject(f, data)
	}

	labels := map[string]map[string]any{}
	for _, e := range ans.Entries {
		labels[e.FilterName] = e.Labels
	}

	var (
		rows              []json.RawMessage
		total, unresolved int
	)

	for _, e := range sent {
		for _, id := range e.IDs {
			total++

			label, ok := labels[e.FilterName][id]
			if !ok {
				unresolved++
				label = "-"
			}

			row, _ := json.Marshal(map[string]any{"filter": e.FilterName, "id": id, "label": label})
			rows = append(rows, row)
		}
	}

	p := aicmd.NewPrinter(f)

	if unresolved > 0 {
		p.Warn("%d of %d ids have no label: the server leaves out an unknown id or filter name "+
			"('gctl ai observe filter list' shows the filters)", unresolved, total)
	}

	if p.Format() == printer.FormatJSON || p.Format() == printer.FormatYAML {
		return leaf.PrintObject(f, data)
	}

	return leaf.PrintPage(f, gamma.Page{Items: rows, Page: 1, PerPage: len(rows), TotalCount: len(rows)}, resolveColumns)
}
