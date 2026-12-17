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

package catalog

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// syncRecordColumns are the table columns of a run's agent records.
var syncRecordColumns = []aicmd.Column{
	leafkit.Col("agent", "agentName"), leafkit.Col("result", "result"), leafkit.Col("reason", "reason"),
	leafkit.Col("provider-agent-id", "providerAgentId"), leafkit.Col("catalog-agent-id", "catalogAgentId"),
	leafkit.Col("id", "id"),
}

// printSyncRunText prints a sync run for the table output: one sanitised
// "key: value" line per scalar field of the run and per field of its
// nested objects (counters.created, progress.total ...), sorted, then the
// page of agent records as a table with a record paging hint on stderr.
// The generic get text summarised counters and records as "{n field(s)}",
// which hid every record (r2 s7). json, yaml and -o id are not affected.
func printSyncRunText(f *factory.Factory, data []byte) error {
	if f.Quiet {
		return nil
	}

	run := leafkit.Decode(data)
	out := f.IOStreams.Out

	if _, err := out.Write([]byte(syncRunLines(run))); err != nil {
		return err
	}

	recs, ok := run["records"].(map[string]any)
	if !ok {
		return nil
	}

	list, _ := recs["data"].([]any)
	items := make([]json.RawMessage, 0, len(list))

	for _, rec := range list {
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}

		items = append(items, raw)
	}

	if _, err := out.Write([]byte("\n")); err != nil {
		return err
	}

	if len(items) == 0 {
		if _, err := out.Write([]byte("No agent records.\n")); err != nil {
			return err
		}
	} else if err := aicmd.PrintList(f, aicmd.NewListEnvelope(items, 1, len(items), 0, false), syncRecordColumns); err != nil {
		return err
	}

	if hint := recordPagingHint(recs, len(items)); hint != "" {
		aicmd.NewPrinter(f).Hint("%s", hint)
	}

	return nil
}

// syncRunLines renders the run without its records, nested objects
// flattened one level.
func syncRunLines(run map[string]any) string {
	type line struct{ key, value string }

	lines := make([]line, 0, len(run)+8)

	for k, v := range run {
		if k == "records" {
			continue
		}

		sub, ok := v.(map[string]any)
		if !ok {
			lines = append(lines, line{k, scalarText(v)})

			continue
		}

		for sk, sv := range sub {
			lines = append(lines, line{k + "." + sk, scalarText(sv)})
		}
	}

	sort.Slice(lines, func(i, j int) bool { return lines[i].key < lines[j].key })

	var b strings.Builder

	for _, l := range lines {
		fmt.Fprintf(&b, "%s: %s\n", aicmd.Cell(l.key), aicmd.Cell(l.value))
	}

	return b.String()
}

// scalarText is a value's text; deeper objects and arrays are summarised.
func scalarText(v any) string {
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

// recordPagingHint tells which records the page shows and how to read the
// next ones; the server answers a page past the last with no records and
// 200 (live r2 s7), which the hint names.
func recordPagingHint(recs map[string]any, shown int) string {
	pg, _ := recs["pagination"].(map[string]any)
	page, total, perPage := intOf(pg["page"]), intOf(pg["totalCount"]), intOf(pg["perPage"])

	if total <= 0 || page <= 0 || perPage <= 0 {
		return ""
	}

	if shown == 0 {
		return fmt.Sprintf("Page %d is past the last page of records: the run has %d record(s), %d per page.", page, total, perPage)
	}

	first := (page-1)*perPage + 1
	last := first + shown - 1
	hint := fmt.Sprintf("Showing records %d-%d of %d.", first, last, total)

	if last < total {
		hint += fmt.Sprintf(" Read the next ones with --page %d.", page+1)
	}

	return hint
}

func intOf(v any) int {
	switch t := v.(type) {
	case json.Number:
		n, _ := strconv.Atoi(t.String())

		return n
	case float64:
		return int(t)
	default:
		return 0
	}
}
