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
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// runEnvelopeUpdate replaces an API from an export envelope. The PUT
// _import/definition also replaces the plans, pages and metadata the file
// carries, the same call promote makes to an existing target, so it is
// dangerous: gctl reads the API's export, lists what changes (API
// fields, plans removed or with another security type, pages, metadata)
// and needs a confirmation (SEC-06).
func runEnvelopeUpdate(f *factory.Factory, c *cobra.Command, apiID string, body []byte, doc map[string]any, opts aicmd.ConfirmOpts) error {
	exported, err := f.APIM().ExportAPI(apiID, nil)
	if err != nil {
		return err
	}

	// The API's own export is compared with the file: the same shape, so an
	// unchanged export lists no field (the GET object differs from the
	// export's "api" in listeners and responseTemplates, live 4.14.3).
	var curEnvelope map[string]any
	if jerr := json.Unmarshal(exported, &curEnvelope); jerr != nil {
		return fmt.Errorf("failed to parse the export of the API: %w", jerr)
	}

	current, _ := curEnvelope["api"].(map[string]any)

	next, _ := doc["api"].(map[string]any)

	paths := listenerPaths(next)
	if len(paths) > 0 {
		free, reason, verr := f.APIM().VerifyAPIPaths(apiID, paths)
		if verr != nil {
			return verr
		}

		if !free {
			return pathTakenErr(strings.Join(paths, ", "), reason)
		}
	}

	notes := []string{
		"input: export-envelope",
		"changed API fields: " + orNone(changedFields(current, next)),
	}
	notes = append(notes, envelopeDiff(curEnvelope, doc)...)
	notes = append(notes,
		"context paths free: true",
		"the plans, pages and metadata in the file replace the API's; the API runs the change only after 'gctl apim api deploy "+apiID+"'",
	)

	w := &aiop.Write{F: f, Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous, Notes: notes}
	w.Items = []aicmd.PlanItem{{
		Action: "update", Method: http.MethodPut, Path: apiCollectionPath(f) + "/" + apiID + "/_import/definition",
		Kind: "API", ID: apiID, Description: "replace the definition, plans, pages and metadata of " + quotedName(current),
		BeforeDigest: aicmd.BeforeDigest(exported), BodyDigest: aicmd.BodyDigest(json.RawMessage(body)),
	}}

	return w.Run(func() (aicmd.Action, error) {
		out, uerr := f.APIM().UpdateAPIFromImport(apiID, body)
		if uerr != nil {
			return aicmd.Action{}, definitionError(uerr)
		}

		m, _ := aiop.Decode(out)

		return aicmd.Action{ID: apiID, Status: "updated", Fields: map[string]any{
			"name": aiop.Str(m, "name"), "state": aiop.Str(m, "state"),
		}}, nil
	})
}

func quotedName(api map[string]any) string {
	name, _ := api["name"].(string)

	return fmt.Sprintf("%q", aicmd.Cell(name))
}

// envelopeDiff lists, as plan notes, how the plans, pages and metadata of
// the file differ from the API's current export. Server and file strings
// are sanitised (SEC-10).
func envelopeDiff(current, next map[string]any) []string {
	var notes []string

	notes = append(notes, planDiff(current["plans"], next["plans"])...)
	notes = append(notes, keyedDiff("pages", current["pages"], next["pages"], "id", "name")...)
	notes = append(notes, keyedDiff("metadata", current["metadata"], next["metadata"], "key", "name")...)

	return notes
}

// planDiff names the plans removed, added, changed and those whose security
// type changes (a widening the plan must show).
func planDiff(cur, next any) []string {
	before := keyed(cur, "id", "name")
	after := keyed(next, "id", "name")

	var removed, added, changed, security []string

	for k, p := range before {
		np, kept := after[k]
		if !kept {
			removed = append(removed, planLabel(p))

			continue
		}

		if st, nt := securityType(p), securityType(np); st != nt {
			security = append(security, fmt.Sprintf("%s %s -> %s", aicmd.Cell(str(np, "name")), aicmd.Cell(st), aicmd.Cell(nt)))
		} else if !jsonEqual(planShapes([]any{p}), planShapes([]any{np})) {
			changed = append(changed, planLabel(np))
		}
	}

	for k, p := range after {
		if _, had := before[k]; !had {
			added = append(added, planLabel(p))
		}
	}

	return listNotes(map[string][]string{
		"plans removed: ":               removed,
		"plans with another security: ": security,
		"plans changed: ":               changed,
		"plans added: ":                 added,
	}, "plans removed: ", "plans with another security: ", "plans changed: ", "plans added: ")
}

// keyedDiff counts the items of a list (pages, metadata) removed, added and
// changed, matched by the first key present.
func keyedDiff(what string, cur, next any, keys ...string) []string {
	before := keyed(cur, keys...)
	after := keyed(next, keys...)

	var removed, added, changed []string

	for k, item := range before {
		n, kept := after[k]

		switch {
		case !kept:
			removed = append(removed, aicmd.Cell(label(item, keys...)))
		case !jsonEqual(item, n):
			changed = append(changed, aicmd.Cell(label(n, keys...)))
		}
	}

	for k, item := range after {
		if _, had := before[k]; !had {
			added = append(added, aicmd.Cell(label(item, keys...)))
		}
	}

	return listNotes(map[string][]string{
		what + " removed: ": removed, what + " changed: ": changed, what + " added: ": added,
	}, what+" removed: ", what+" changed: ", what+" added: ")
}

func listNotes(lists map[string][]string, order ...string) []string {
	var out []string

	for _, prefix := range order {
		if items := lists[prefix]; len(items) > 0 {
			sort.Strings(items)
			out = append(out, prefix+strings.Join(items, ", "))
		}
	}

	return out
}

func keyed(v any, keys ...string) map[string]map[string]any {
	items, _ := v.([]any)
	out := make(map[string]map[string]any, len(items))

	for i, it := range items {
		m, isMap := it.(map[string]any)
		if !isMap {
			continue
		}

		k := label(m, keys...)
		if k == "" {
			k = fmt.Sprintf("#%d", i)
		}

		out[k] = m
	}

	return out
}

func label(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := str(m, k); s != "" {
			return s
		}
	}

	return ""
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)

	return s
}

func securityType(plan map[string]any) string {
	sec, _ := plan["security"].(map[string]any)

	return str(sec, "type")
}

func planLabel(p map[string]any) string {
	return fmt.Sprintf("%s (%s)", aicmd.Cell(str(p, "name")), aicmd.Cell(securityType(p)))
}
