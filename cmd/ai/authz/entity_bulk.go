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

package authz

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// entityList reads a -f file holding entities: a JSON array, an object with
// an "entities" array, or one entity. Each item must be an object.
func entityList(f *factory.Factory, path string) ([]map[string]any, error) {
	raw, err := readJSON(f, path)
	if err != nil {
		return nil, err
	}

	v := mustDecode(raw)
	if m, ok := v.(map[string]any); ok {
		if l, ok := m["entities"].([]any); ok {
			v = l
		} else {
			v = []any{m}
		}
	}

	l, ok := v.([]any)
	if !ok || len(l) == 0 {
		return nil, clierr.Usage("-f %q holds no entities", clierr.Sanitize(path))
	}

	out := make([]map[string]any, 0, len(l))

	for i, item := range l {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, clierr.Usage("-f: entity %d is not a JSON object", i+1)
		}

		out = append(out, m)
	}

	return out, nil
}

// idList reads entityIds from --entity-id flags and/or a -f file (a JSON
// array of strings, or an object with "entityIds").
func idList(f *factory.Factory, file string, flags []string) ([]string, error) {
	ids := append([]string(nil), flags...)

	if file != "" {
		raw, err := readJSON(f, file)
		if err != nil {
			return nil, err
		}

		v := mustDecode(raw)
		if m, ok := v.(map[string]any); ok {
			v = m["entityIds"]
		}

		l, ok := stringList(v)
		if !ok {
			return nil, clierr.Usage("-f %q must hold a JSON array of entityIds or {\"entityIds\": [...]}", clierr.Sanitize(file))
		}

		ids = append(ids, l...)
	}

	seen := map[string]bool{}
	out := ids[:0]

	for _, id := range ids {
		if err := client.ValidateID(id); err != nil {
			return nil, clierr.Usage("invalid entityId %q", clierr.Sanitize(id))
		}

		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}

	switch {
	case len(out) == 0:
		return nil, clierr.Usage("no entityIds: pass --entity-id (repeatable) or -f <ids.json>")
	case len(out) > maxBulkIDs:
		return nil, clierr.Usage("%d entityIds: the server takes at most %d per call", len(out), maxBulkIDs)
	}

	return out, nil
}

// existing reads the stored entities among ids, keyed by entityId.
func existing(f *factory.Factory, ids []string) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}

	for start := 0; start < len(ids); start += maxBulkIDs {
		chunk := ids[start:min(start+maxBulkIDs, len(ids))]

		page, err := f.AI().ListAuthzEntities(gamma.ListOpts{All: true}, gamma.AuthzEntityFilter{EntityIDs: chunk})
		if err != nil {
			return nil, err
		}

		for _, raw := range page.Items {
			m := object(raw)
			out[str(m, "entityId")] = m
		}
	}

	return out, nil
}

func newEntityImportCmd(f *factory.Factory) *cobra.Command {
	var (
		file, defaultKind, format string
		opts                      aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import authorization entities from a file",
		Long: "Import entities from a JSON file (an array, {\"entities\": [...]}, or one entity; the entities API " +
			"format or the raw {uid, attrs, parents} format). The server previews the import first (persists " +
			"nothing) and the plan shows its rows; the import then runs bound to that preview's hash, so a store " +
			"that changed in between is refused (exit 6). Entities that would not change are left alone. The written " +
			"entities are read back (exit 6 if one is missing or differs). Dangerous: an import can replace entities " +
			"and their parents.",
		Example: `  gctl ai authz entity import -f entities.json --dry-run -o json
  gctl ai authz entity import -f entities.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runEntityImport(f, cmd, file, defaultKind, format, opts)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file of entities (required)")
	cmd.Flags().StringVar(&defaultKind, "default-kind", "", "Kind of entities whose kind the file does not give: PRINCIPAL or RESOURCE")
	cmd.Flags().StringVar(&format, "format", "", "File format: AUTO (default), RAW or NATIVE")
	cmdmeta.FlagEnum(cmd, "default-kind", entityKinds...)
	cmdmeta.FlagEnum(cmd, "format", "AUTO", "RAW", "NATIVE")

	return dangerous(cmd, &opts)
}

func runEntityImport(f *factory.Factory, cmd *cobra.Command, file, defaultKind, format string, opts aicmd.ConfirmOpts) error {
	if file == "" {
		return clierr.Usage("-f <entities.json> is required")
	}

	entities, err := entityList(f, file)
	if err != nil {
		return err
	}

	body, err := importBody(entities, defaultKind, format)
	if err != nil {
		return err
	}

	limits, err := f.AI().AuthzEntityImportLimits()
	if err != nil {
		return err
	}

	if limit, ierr := strconv.Atoi(fmt.Sprint(object(limits)["maxEntities"])); ierr == nil && limit > 0 && len(entities) > limit {
		return clierr.Usage("the file holds %d entities; the server imports at most %d per call", len(entities), limit)
	}

	raw, _ := json.Marshal(body)

	previewRaw, err := f.AI().ImportAuthzEntities(raw, true)
	if err != nil {
		return err
	}

	preview := object(previewRaw)
	if blocking, _ := preview["blockingErrors"].([]any); len(blocking) > 0 {
		return clierr.Findings("the import preview has %d blocking error(s); nothing was written", len(blocking)).
			WithDetails(map[string]any{"preview": preview})
	}

	counts, err := importCounts(f, preview, entities)
	if err != nil {
		return err
	}

	hash := str(preview, "planHash")
	body["planHash"] = hash
	raw, _ = json.Marshal(body)

	plan := newPlan(f, cmd, cmdmeta.TierDangerous)
	if counts["NEW"]+counts["REPLACE"] > 0 {
		plan.Add(aicmd.PlanItem{Action: "import", Method: http.MethodPost, Path: planPath("entities", "_import?dryRun=false"),
			Kind: "AuthzEntity", ID: fmt.Sprintf("%d entities", len(entities)), Description: rowSummary(counts),
			BodyDigest: aicmd.BodyDigest(json.RawMessage(raw))})
		plan.Note("bound to the server preview " + shortHash(hash) + ": if the store changes first, the import is refused")
	}

	if len(plan.Items) == 0 && !opts.DryRun {
		return aicmd.PrintAction(f, aicmd.Action{Status: "unchanged", Target: targetPtr(f), Fields: map[string]any{"rows": counts}})
	}

	if proceed, cerr := aicmd.Confirm(f, opts, plan); !proceed {
		return cerr
	}

	return runConfirmedImport(f, raw, preview, entities, counts)
}

// runConfirmedImport runs the import bound to the preview hash, reads the
// written entities back and prints the server counts.
func runConfirmedImport(f *factory.Factory, raw json.RawMessage, preview map[string]any, entities []map[string]any, counts map[string]int) error {
	resRaw, err := f.AI().ImportAuthzEntities(raw, false)
	if err != nil {
		return err
	}

	res := object(resRaw)
	if outcome := str(res, "outcome"); outcome != "IMPORTED" {
		return clierr.Conflict("the import was not run: outcome %s", clierr.Sanitize(outcome)).
			WithHint("the store changed since the preview: run the command again for a fresh plan")
	}

	if err := entitiesReadBack(f, importedEntities(preview, entities)); err != nil {
		return err
	}

	result, _ := res["result"].(map[string]any)

	return aicmd.PrintAction(f, aicmd.Action{Status: "imported", Target: targetPtr(f), Fields: map[string]any{
		"created": result["created"], "replaced": result["replaced"], "failed": result["failed"], "rows": counts,
	}})
}

// Import preview row statuses (authz 3.25.3); UNCHANGED is gctl's own, for
// a REPLACE row whose entity is stored as the file has it.
const (
	rowReplace   = "REPLACE"
	rowUnchanged = "UNCHANGED"
)

// importCounts counts the preview rows by status. The preview marks every
// existing entity REPLACE, also one the import would leave as it is (live
// on authz 3.25.3): those rows are compared with the stored entities and
// counted UNCHANGED, so a rerun of the same file sends nothing.
func importCounts(f *factory.Factory, preview map[string]any, entities []map[string]any) (map[string]int, error) {
	counts := rowCounts(preview)
	if counts[rowReplace] == 0 {
		return counts, nil
	}

	same, err := unchangedReplaceRows(f, preview, entities)
	if err != nil || same == 0 {
		return counts, err
	}

	counts[rowReplace] -= same
	counts[rowUnchanged] += same

	if counts[rowReplace] == 0 {
		delete(counts, rowReplace)
	}

	return counts, nil
}

// unchangedReplaceRows counts the REPLACE rows of an import preview whose
// file entity (entities API format: entityId given) equals the stored one,
// with the type and kind the server resolved. A row in another format, or
// whose entityId differs from the file's, counts as a change.
func unchangedReplaceRows(f *factory.Factory, preview map[string]any, entities []map[string]any) (int, error) {
	want := map[string]map[string]any{}

	rows, _ := preview["rows"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		i, err := strconv.Atoi(fmt.Sprint(row["index"]))

		if str(row, "status") != rowReplace || err != nil || i < 0 || i >= len(entities) {
			continue
		}

		in := entities[i]
		if id := str(in, "entityId"); id == "" || id != str(row, "entityId") {
			continue
		}

		e := make(map[string]any, len(in)+2)
		for k, v := range in {
			e[k] = v
		}

		e["entityType"], e["kind"] = str(row, "entityType"), str(row, "kind")
		want[str(row, "entityId")] = e
	}

	if len(want) == 0 {
		return 0, nil
	}

	stored, err := existing(f, sortedKeys(want))
	if err != nil {
		return 0, err
	}

	same := 0

	for id, e := range want {
		if cur, ok := stored[id]; ok && sameEntity(e, cur) {
			same++
		}
	}

	return same, nil
}

func rowCounts(preview map[string]any) map[string]int {
	counts := map[string]int{}

	rows, _ := preview["rows"].([]any)
	for _, r := range rows {
		m, _ := r.(map[string]any)
		counts[str(m, "status")]++
	}

	return counts
}

func rowSummary(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, k := range sortedKeys(counts) {
		parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
	}

	return strings.Join(parts, ", ")
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}

	return h
}

func newEntityBulkUpsertCmd(f *factory.Factory) *cobra.Command {
	var (
		file string
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "upsert",
		Short: "Create or update authorization entities in bulk",
		Long: "Create or replace entities from a JSON file (an array or {\"entities\": [...]}). The server replaces " +
			"an existing entity in full. Entities already stored with the same type, kind, attributes, parents, " +
			"targets and active flag are skipped; when every entity is unchanged nothing is sent. gctl reads stored " +
			"attributes masked when they look secret (a secret-named key such as password, a keystore, an HMAC " +
			"resolverParameter), so it cannot compare them: an entity carrying one is always planned as a replace " +
			"and re-sent, also when it is unchanged. The confirm token is " +
			"void once an entity it replaces changes (exit 6); the sent entities are read back (exit 6 if one is " +
			"missing or differs). Dangerous.",
		Example: `  gctl ai authz entity bulk upsert -f entities.json --dry-run -o json
  gctl ai authz entity bulk upsert -f entities.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBulkUpsert(f, cmd, file, opts)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file of entities (required)")

	return dangerous(cmd, &opts)
}

func runBulkUpsert(f *factory.Factory, cmd *cobra.Command, file string, opts aicmd.ConfirmOpts) error {
	if file == "" {
		return clierr.Usage("-f <entities.json> is required")
	}

	entities, err := entityList(f, file)
	if err != nil {
		return err
	}

	ids, err := upsertIDs(entities)
	if err != nil {
		return err
	}

	stored, err := existing(f, ids)
	if err != nil {
		return err
	}

	send, created, replac, unchanged := classifyUpserts(entities, stored)

	plan := newPlan(f, cmd, cmdmeta.TierDangerous)
	if len(send) > 0 {
		plan.Add(aicmd.PlanItem{Action: "upsert", Method: http.MethodPost, Path: planPath("entities", "_bulk"), Kind: "AuthzEntity",
			ID: fmt.Sprintf("%d entities", len(send)), Description: fmt.Sprintf("create %d, replace %d", len(created), len(replac)),
			BeforeDigest: storedDigest(stored, replac), BodyDigest: aicmd.BodyDigest(send)})
	}

	if len(replac) > 0 {
		plan.Note("replaced in full (attributes and parents included): " + strings.Join(replac, ", "))
	}

	if len(unchanged) > 0 {
		plan.Note(fmt.Sprintf("%d entities are unchanged and not sent", len(unchanged)))
	}

	if len(send) == 0 && !opts.DryRun {
		return aicmd.PrintAction(f, aicmd.Action{Status: "unchanged", Target: targetPtr(f), Fields: map[string]any{"unchanged": len(unchanged)}})
	}

	if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
		return ierr
	}

	resRaw, err := f.AI().BulkUpsertAuthzEntities(send)
	if err != nil {
		return err
	}

	res := object(resRaw)

	if err := entitiesReadBack(f, sentEntities(entities, stored)); err != nil {
		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{Status: "upserted", Target: targetPtr(f), Fields: map[string]any{
		"created": res["created"], "replaced": res["replaced"], "failed": res["failed"], "unchanged": len(unchanged),
	}})
}

// storedDigest fingerprints the stored entities a bulk write replaces,
// flips or deletes, so a confirm token is void once any of them changes
// (as entity update and delete bind theirs to the entity they read).
func storedDigest(stored map[string]map[string]any, ids []string) string {
	l := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if e, ok := stored[id]; ok {
			l = append(l, e)
		}
	}

	if len(l) == 0 {
		return ""
	}

	sort.Slice(l, func(i, j int) bool { return str(l[i], "entityId") < str(l[j], "entityId") })

	raw, _ := json.Marshal(l)

	return aicmd.BeforeDigest(raw)
}

// sentEntities returns, keyed by entityId, the entities of a bulk upsert
// that were sent (new or changed).
func sentEntities(entities []map[string]any, stored map[string]map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}

	for _, e := range entities {
		id := str(e, "entityId")
		if cur, ok := stored[id]; !ok || !sameEntity(e, cur) {
			out[id] = e
		}
	}

	return out
}

// importedEntities returns, keyed by entityId, what an import wrote: every
// NEW or REPLACE row of the preview. A row whose file entity is in the
// entities API format (its entityId given) carries that entity with the
// type and kind the server resolved, so its content is read back; a row in
// another format carries nil (only its presence is read back).
func importedEntities(preview map[string]any, entities []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}

	rows, _ := preview["rows"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)

		id := str(row, "entityId")
		if st := str(row, "status"); id == "" || (st != "NEW" && st != rowReplace) {
			continue
		}

		out[id] = nil

		i, err := strconv.Atoi(fmt.Sprint(row["index"]))
		if err != nil || i < 0 || i >= len(entities) || str(entities[i], "entityId") != id {
			continue
		}

		e := make(map[string]any, len(entities[i])+2)
		for k, v := range entities[i] {
			e[k] = v
		}

		e["entityType"], e["kind"] = str(row, "entityType"), str(row, "kind")
		out[id] = e
	}

	return out
}

// entitiesReadBack reads the written entities back: each must be stored,
// and one with a known desired content must equal it (exit 6 otherwise).
func entitiesReadBack(f *factory.Factory, want map[string]map[string]any) error {
	if len(want) == 0 {
		return nil
	}

	ids := sortedKeys(want)

	after, err := existing(f, ids)
	if err != nil {
		return err
	}

	if missing := missingIDs(ids, after); len(missing) > 0 {
		return readBackMismatch("entities present", "all", strings.Join(missing, ","))
	}

	var differ []string

	for _, id := range ids {
		if e := want[id]; e != nil && !sameEntity(withStoredMasks(e, after[id]), after[id]) {
			differ = append(differ, id)
		}
	}

	if len(differ) > 0 {
		return readBackMismatch("entities stored as sent", "all", "differ for "+strings.Join(differ, ","))
	}

	return nil
}

// withStoredMasks returns a copy of a written entity whose attribute values
// that read back masked are taken from the stored copy. Attributes are
// redacted at ingress, so a secret-shaped attribute (a password, an HMAC
// resolverParameter) cannot be compared after the write; a write that
// succeeded must not read as a mismatch (exit 6), which would invite a
// repeat of the write. Only the read-back uses it: the unchanged check of
// the plan still compares the file with the stored copy as it is.
func withStoredMasks(want, cur map[string]any) map[string]any {
	wa, ok := want["attributes"].(map[string]any)
	if !ok {
		return want
	}

	out := make(map[string]any, len(want))
	for k, v := range want {
		out[k] = v
	}

	out["attributes"] = adoptMasks(toAny(wa), toAny(cur["attributes"]))

	return out
}

// adoptMasks returns want with every non-empty value that got shows masked
// replaced by got's masked value.
func adoptMasks(want, got any) any {
	if g, ok := got.(string); ok && redact.ContainsMask(g) && want != nil && want != "" {
		return g
	}

	switch w := want.(type) {
	case map[string]any:
		g, _ := got.(map[string]any)

		out := make(map[string]any, len(w))
		for k, v := range w {
			out[k] = adoptMasks(v, g[k])
		}

		return out
	case []any:
		g, _ := got.([]any)
		if len(g) != len(w) {
			return w
		}

		out := make([]any, len(w))
		for i := range w {
			out[i] = adoptMasks(w[i], g[i])
		}

		return out
	default:
		return want
	}
}

// entityKeysNotWritten are keys an entity file may carry that an upsert or
// import never writes: server-managed ids and timestamps, and displayName
// (not a component of the authz 3.25.3 AuthzEntityRequest).
var entityKeysNotWritten = map[string]bool{
	"id": true, "entityId": true, "environmentId": true, "createdAt": true, "updatedAt": true, "displayName": true,
}

// sameEntity compares a desired entity with the stored one on the fields
// an upsert writes. Any other key the file sets (source, for one) must
// equal the stored value too, so a change the server would make is never
// counted as unchanged.
func sameEntity(want, cur map[string]any) bool {
	for k, v := range want {
		switch k {
		case "entityType", "kind", "attributes", "parents", "targets", "active":
		default:
			if !entityKeysNotWritten[k] && !sameJSON(toAny(v), toAny(cur[k])) {
				return false
			}
		}
	}

	for _, k := range []string{"entityType", "kind"} {
		if str(want, k) != str(cur, k) {
			return false
		}
	}

	wa, _ := want["attributes"].(map[string]any)
	ca, _ := cur["attributes"].(map[string]any)

	if (len(wa) != 0 || len(ca) != 0) && !sameJSON(toAny(wa), toAny(ca)) {
		return false
	}

	if !sameRefs(valueOrEmpty(want["parents"]), valueOrEmpty(cur["parents"])) {
		return false
	}

	wt, _ := stringList(valueOrEmpty(want["targets"]))
	ct, _ := stringList(valueOrEmpty(cur["targets"]))

	if !sameSet(wt, ct) {
		return false
	}

	wActive, ok := want["active"].(bool)
	if !ok {
		wActive = true
	}

	cActive, _ := cur["active"].(bool)

	return wActive == cActive
}

func valueOrEmpty(v any) any {
	if v == nil {
		return []any{}
	}

	return v
}

func missingIDs(ids []string, have map[string]map[string]any) []string {
	var out []string

	for _, id := range ids {
		if _, ok := have[id]; !ok {
			out = append(out, id)
		}
	}

	sort.Strings(out)

	return out
}

func newEntityBulkDeleteCmd(f *factory.Factory) *cobra.Command {
	var (
		file string
		ids  []string
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete authorization entities in bulk",
		Long: "Delete up to 100 entities by entityId. Only the entities that exist are sent; when none exists " +
			"nothing is sent. The server cascades to children with no other parent; the plan shows the counts.",
		Example: `  gctl ai authz entity bulk delete --entity-id a --entity-id b --dry-run -o json
  gctl ai authz entity bulk delete -f ids.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBulkDelete(f, cmd, file, ids, opts)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", `JSON file: an array of entityIds or {"entityIds": [...]}`)
	cmd.Flags().StringArrayVar(&ids, "entity-id", nil, "An entityId to delete (repeatable)")

	return dangerous(cmd, &opts)
}

func presentIDs(ids []string, have map[string]map[string]any) []string {
	var out []string

	for _, id := range ids {
		if _, ok := have[id]; ok {
			out = append(out, id)
		}
	}

	return out
}

func newEntityBulkSetActiveCmd(f *factory.Factory) *cobra.Command {
	var (
		file, activeF string
		ids           []string
		opts          aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "set-active",
		Short: "Activate or deactivate authorization entities in bulk",
		Long: "Set the active flag of up to 100 entities. Only entities whose flag differs are sent; when none " +
			"differs nothing is sent. Dangerous: deactivating or reactivating a principal changes what it is granted.",
		Example: `  gctl ai authz entity bulk set-active --active=false --entity-id a --entity-id b --dry-run -o json
  gctl ai authz entity bulk set-active --active=true -f ids.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBulkSetActive(f, cmd, file, activeF, ids, opts)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", `JSON file: an array of entityIds or {"entityIds": [...]}`)
	cmd.Flags().StringArrayVar(&ids, "entity-id", nil, "An entityId to change (repeatable)")
	cmd.Flags().StringVar(&activeF, "active", "", "true to activate, false to deactivate (required)")

	return dangerous(cmd, &opts)
}

func runBulkSetActive(f *factory.Factory, cmd *cobra.Command, file, activeF string, ids []string, opts aicmd.ConfirmOpts) error {
	active, err := parseActive(activeF)
	if err != nil {
		return err
	}

	if active == nil {
		return clierr.Usage("--active=true or --active=false is required")
	}

	list, err := idList(f, file, ids)
	if err != nil {
		return err
	}

	stored, err := existing(f, list)
	if err != nil {
		return err
	}

	change := activeChanges(list, stored, *active)

	plan := newPlan(f, cmd, cmdmeta.TierDangerous)
	if len(change) > 0 {
		plan.Add(aicmd.PlanItem{Action: "set-active", Method: http.MethodPost, Path: planPath("entities", "_bulk-active"), Kind: "AuthzEntity",
			ID: fmt.Sprintf("%d entities", len(change)), Description: "active=" + strconv.FormatBool(*active) + ": " + strings.Join(change, ", "),
			BeforeDigest: storedDigest(stored, change), BodyDigest: aicmd.BodyDigest(map[string]any{"active": *active, "entityIds": change})})
	}

	if missing := len(list) - len(presentIDs(list, stored)); missing > 0 {
		plan.Note(fmt.Sprintf("%d entityIds do not exist and are not sent", missing))
	}

	if len(change) == 0 && !opts.DryRun {
		return aicmd.PrintAction(f, aicmd.Action{Status: "unchanged", Target: targetPtr(f), Fields: map[string]any{"active": *active}})
	}

	if proceed, cerr := aicmd.Confirm(f, opts, plan); !proceed {
		return cerr
	}

	if _, err = f.AI().BulkSetAuthzEntitiesActive(change, *active); err != nil {
		return err
	}

	after, err := existing(f, change)
	if err != nil {
		return err
	}

	if left := activeChanges(change, after, *active); len(left) > 0 {
		return readBackMismatch("entities active", strconv.FormatBool(*active), "unchanged for "+strings.Join(left, ","))
	}

	return aicmd.PrintAction(f, aicmd.Action{Status: "updated", Target: targetPtr(f), Fields: map[string]any{
		"active": *active, "updated": len(change),
	}})
}

// activeChanges lists the ids whose stored active flag differs from want.
// An id missing from stored is not listed.
func activeChanges(ids []string, stored map[string]map[string]any, want bool) []string {
	var out []string

	for _, id := range ids {
		cur, ok := stored[id]
		if !ok {
			continue
		}

		if a, _ := cur["active"].(bool); a != want {
			out = append(out, id)
		}
	}

	return out
}

func runBulkDelete(f *factory.Factory, cmd *cobra.Command, file string, ids []string, opts aicmd.ConfirmOpts) error {
	list, err := idList(f, file, ids)
	if err != nil {
		return err
	}

	stored, err := existing(f, list)
	if err != nil {
		return err
	}

	present := presentIDs(list, stored)
	plan := newPlan(f, cmd, cmdmeta.TierDangerous)

	if len(present) > 0 {
		plan.Add(aicmd.PlanItem{Action: "delete", Method: http.MethodPost, Path: planPath("entities", "_bulk-delete"), Kind: "AuthzEntity",
			ID: fmt.Sprintf("%d entities", len(present)), Description: strings.Join(present, ", "),
			BeforeDigest: storedDigest(stored, present), BodyDigest: aicmd.BodyDigest(present)})

		if ierr := noteChildren(f, plan, present); ierr != nil {
			return ierr
		}
	}

	if missing := len(list) - len(present); missing > 0 {
		plan.Note(fmt.Sprintf("%d entityIds do not exist and are not sent", missing))
	}

	if len(present) == 0 && !opts.DryRun {
		return aicmd.PrintAction(f, aicmd.Action{Status: "unchanged", Target: targetPtr(f), Fields: map[string]any{"notFound": len(list)}})
	}

	if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
		return ierr
	}

	if _, ierr := f.AI().BulkDeleteAuthzEntities(present); ierr != nil {
		return ierr
	}

	after, err := existing(f, present)
	if err != nil {
		return err
	}

	if left := presentIDs(present, after); len(left) > 0 {
		return readBackMismatch("entities left", "none", strings.Join(left, ","))
	}

	return aicmd.PrintAction(f, aicmd.Action{Status: "deleted", Target: targetPtr(f), Fields: map[string]any{
		"deleted": len(present), "notFound": len(list) - len(present),
	}})
}

// upsertIDs validates each entity of a bulk upsert and returns the ids.
func upsertIDs(entities []map[string]any) ([]string, error) {
	ids := make([]string, 0, len(entities))

	for i, e := range entities {
		id := str(e, "entityId")
		if id == "" || client.ValidateID(id) != nil || str(e, "entityType") == "" || str(e, "kind") == "" {
			return nil, clierr.Usage("-f: entity %d needs a valid entityId, an entityType and a kind", i+1)
		}

		ids = append(ids, id)
	}

	return ids, nil
}

// classifyUpserts splits the entities into new, replaced and unchanged, and
// returns the bodies to send (new and replaced only).
func classifyUpserts(entities []map[string]any, stored map[string]map[string]any) (send []json.RawMessage, created, replaced, unchanged []string) {
	for _, e := range entities {
		id := str(e, "entityId")
		cur, ok := stored[id]

		switch {
		case !ok:
			created = append(created, id)
		case sameEntity(e, cur):
			unchanged = append(unchanged, id)

			continue
		default:
			replaced = append(replaced, id)
		}

		raw, _ := json.Marshal(e)
		send = append(send, raw)
	}

	return send, created, replaced, unchanged
}

// importBody builds the import request body from the file and the flags.
func importBody(entities []map[string]any, defaultKind, format string) (map[string]any, error) {
	body := map[string]any{"content": entities}

	k, err := enumFlag("default-kind", defaultKind, entityKinds...)
	if err != nil {
		return nil, err
	}

	if k != "" {
		body["defaultKind"] = k
	}

	fm, err := enumFlag("format", format, "AUTO", "RAW", "NATIVE")
	if err != nil {
		return nil, err
	}

	if fm != "" {
		body["format"] = fm
	}

	return body, nil
}
