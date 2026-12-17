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

package agent

import (
	"encoding/json"
	"slices"
	"sort"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// filterFlag pairs a key of the _filterValues answer with the agent list
// flag that takes its values ("" = no list flag).
type filterFlag struct{ key, flag string }

// filterFlags are the known filters, in table order.
var filterFlags = []filterFlag{
	{"sources", "--source"},
	{"catalogStates", "--catalog-state"},
	{"riskClassifications", "--risk"},
	{"sponsors", ""},
}

const filterValuesLong = "List the values the agents of the environment hold, per filter of 'gctl ai agent list'. " +
	"The server draws them from the agents that exist now (live, aim 6.0.0): a source appears once one of its " +
	"agents exists and goes away with its last agent, and a catalog state only while an agent is in it. " +
	"json and yaml print the server document; the table prints one row per value (FILTER, FLAG: the agent " +
	"list flag that takes it, VALUE, ID: what --source takes for a source). The document has no id: -o id " +
	"prints nothing and warns."

func newFilterValuesCmd(f *factory.Factory) *cobra.Command {
	s := spec("filter-values", "List the values agents can be filtered by", nil, cmdmeta.TierRead)
	s.Long = filterValuesLong
	s.Example = "gctl ai agent filter-values\n" +
		"gctl ai agent filter-values -o json"

	fetch := func(svc gamma.Service, _ []string) ([]byte, error) {
		return svc.AgentFilterValues()
	}

	cmd := leafkit.Get(f, s, "", fetch)
	doc := cmd.RunE

	cmd.RunE = func(c *cobra.Command, args []string) error {
		if aicmd.NewPrinter(f).Format() != printer.FormatTable {
			return doc(c, args)
		}

		data, err := fetch(leafkit.Service(f), args)
		if err != nil {
			return err
		}

		rows := filterRows(leafkit.Decode(data))

		return aicmd.PrintList(f, aicmd.NewListEnvelope(rows, 1, len(rows), len(rows), false), []aicmd.Column{
			leafkit.Col("filter", "filter"), leafkit.Col("flag", "flag"), leafkit.Col("value", "value"), leafkit.Col("id", "id"),
		})
	}

	return cmd
}

// filterRows turns the (redacted) _filterValues document into one row per
// value: the known filters first, in filterFlags order, then any other
// array the server adds, by key. A value is a string or an {id, name}
// object; anything else is skipped (json and yaml still carry it).
func filterRows(m map[string]any) []json.RawMessage {
	keys := make([]string, 0, len(m))

	for k := range m {
		if !slices.ContainsFunc(filterFlags, func(ff filterFlag) bool { return ff.key == k }) {
			keys = append(keys, k)
		}
	}

	sort.Strings(keys)

	order := make([]filterFlag, 0, len(filterFlags)+len(keys))
	order = append(order, filterFlags...)

	for _, k := range keys {
		order = append(order, filterFlag{k, ""})
	}

	rows := []json.RawMessage{}

	for _, ff := range order {
		values, _ := m[ff.key].([]any)

		for _, v := range values {
			row := map[string]string{"filter": ff.key, "flag": ff.flag}

			switch t := v.(type) {
			case string:
				row["value"] = t
			case map[string]any:
				row["value"], row["id"] = leafkit.Str(t, "name"), leafkit.Str(t, "id")
			default:
				continue
			}

			b, _ := json.Marshal(row)
			rows = append(rows, b)
		}
	}

	return rows
}
