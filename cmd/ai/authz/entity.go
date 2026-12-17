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
	"regexp"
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

var entityKinds = []string{"PRINCIPAL", "RESOURCE"}

// entityTypeRE is the server's entityType pattern (authz spec v3.1.1).
var entityTypeRE = regexp.MustCompile(`^[_a-zA-Z][_a-zA-Z0-9]*(?:::[_a-zA-Z][_a-zA-Z0-9]*)*$`)

// maxBulkIDs is the server's limit for bulk delete and bulk set-active.
const maxBulkIDs = 100

func newEntityGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("entity", "Manage authorization entities", "entities")
	aicmd.ROHelp(cmd, "Browse authorization entities", "")

	bulk := aicmd.GroupCmd("bulk", "Change authorization entities in bulk")
	bulk.AddCommand(newEntityBulkUpsertCmd(f), newEntityBulkDeleteCmd(f), newEntityBulkSetActiveCmd(f))

	cmd.AddCommand(
		newEntityListCmd(f), newEntityGetCmd(f), newEntityAddCmd(f), newEntityUpdateCmd(f), newEntityDeleteCmd(f),
		newEntityFacetsCmd(f), newEntityImportCmd(f), bulk,
	)

	return cmd
}

var entityColumns = []aicmd.Column{
	col("entity-id", "entityId"), col("type", "entityType"), col("kind", "kind"), col("display-name", "displayName"),
	col("source", "source"), col("active", "active"),
}

func newEntityListCmd(f *factory.Factory) *cobra.Command {
	var (
		po                        aicmd.PageOpts
		typ, kind, prefix, parent string
		activeF                   string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List authorization entities",
		Long: "List authorization entities (principals and resources). Every filter runs on the server. -o id " +
			"prints entityIds, which is what the other entity commands take.",
		Example: `  gctl ai authz entity list --type AgentIdentity
  gctl ai authz entity list --kind RESOURCE --prefix mcp. --all -o json
  gctl ai authz entity list --parent 'MCPServer::"mcp.github"' -o id`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			opts, err := pageOpts(po)
			if err != nil {
				return err
			}

			filter := gamma.AuthzEntityFilter{EntityType: typ, EntityIDPrefix: prefix}

			if filter.Kind, err = enumFlag("kind", kind, entityKinds...); err != nil {
				return err
			}

			if parent != "" {
				ref, ierr := parseRef("parent", parent)
				if ierr != nil {
					return ierr
				}

				filter.ParentEntityID, filter.ParentEntityType = ref.EntityID, ref.EntityType
			}

			if activeF != "" {
				b, ierr := strconv.ParseBool(activeF)
				if ierr != nil {
					return clierr.Usage("invalid --active %q: want true or false", clierr.Sanitize(activeF))
				}

				filter.Active = &b
			}

			page, err := f.AI().ListAuthzEntities(opts, filter)
			if err != nil {
				return err
			}

			return printPage(f, page, "entityId", entityColumns)
		},
	}

	aicmd.AddPageFlags(cmd, &po)
	cmd.Flags().StringVar(&typ, "type", "", "Only entities of this entityType (for example MCPTool, Group, AgentIdentity)")
	cmd.Flags().StringVar(&kind, "kind", "", "Only PRINCIPAL or RESOURCE entities")
	cmd.Flags().StringVar(&prefix, "prefix", "", "Only entityIds that start with this prefix")
	cmd.Flags().StringVar(&parent, "parent", "", `Only children of this entity: Type::"id"`)
	cmd.Flags().StringVar(&activeF, "active", "", "Only active (true) or inactive (false) entities")
	cmdmeta.FlagEnum(cmd, "kind", entityKinds...)

	return read(cmd)
}

func newEntityGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <entityId>",
		Short: "Show an authorization entity",
		Long:  "Show an authorization entity by its entityId (not its internal id).",
		Example: `  gctl ai authz entity get mcp.github -o json
  gctl ai authz entity get 'github.list_issues' -o yaml`,
		Args: aicmd.ExactArgs("entityId"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetAuthzEntity(args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "entityId")
		},
	}

	return read(cmd)
}

// entityFlags are the flags of add and update.
type entityFlags struct {
	file         string
	entityID     string
	typ          string
	kind         string
	parents      []string
	attrs        []string
	removeAttrs  []string
	targets      []string
	active       string
	clearParents bool
}

// parseAttrs reads --attr k=v pairs. A secret-keyed attribute is refused on
// the command line (07 P1b-5): it goes in a -f file.
func parseAttrs(pairs []string) (map[string]any, error) {
	out := map[string]any{}

	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, clierr.Usage("invalid --attr %q: want key=value", clierr.Sanitize(p))
		}

		if redact.IsSecretKey(k) {
			return nil, clierr.Usage("--attr %q names a secret: pass secret attributes in a -f file, never as a flag", clierr.Sanitize(k))
		}

		if err := rejectMasked(v, "--attr "+strconv.Quote(clierr.Sanitize(k))); err != nil {
			return nil, err
		}

		out[k] = v
	}

	return out, nil
}

func parseParents(refs []string) ([]gamma.AuthzEntityRef, error) {
	out := make([]gamma.AuthzEntityRef, 0, len(refs))

	for _, r := range refs {
		ref, err := parseRef("parent", r)
		if err != nil {
			return nil, err
		}

		out = append(out, ref)
	}

	return out, nil
}

func parseActive(v string) (*bool, error) {
	if v == "" {
		return nil, nil
	}

	b, err := strconv.ParseBool(v)
	if err != nil {
		return nil, clierr.Usage("invalid --active %q: want true or false", clierr.Sanitize(v))
	}

	return &b, nil
}

func newEntityAddCmd(f *factory.Factory) *cobra.Command {
	var (
		in   entityFlags
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add an authorization entity",
		Long: "Add an authorization entity. The server would REPLACE an entity with the same entityId, so add reads " +
			"it first and exits 6 when it exists (use 'entity update'). Any --parent makes the command dangerous: a " +
			"parent link grants what the parent is granted. Secret-keyed attributes go in a -f file, never in --attr.",
		Example: `  gctl ai authz entity add --entity-id github.list_issues --type MCPTool --kind RESOURCE
  gctl ai authz entity add --entity-id github.list_issues --type MCPTool --kind RESOURCE --parent 'MCPServer::"mcp.github"' --dry-run -o json
  gctl ai authz entity add -f entity.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runEntityAdd(f, cmd, in, opts)
		},
	}

	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body: entityId, entityType, kind, attributes, parents, targets, active, source")
	cmd.Flags().StringVar(&in.entityID, "entity-id", "", "The entityId (the key every entity command takes)")
	cmd.Flags().StringVar(&in.typ, "type", "", "The entityType, for example MCPTool or Group")
	cmd.Flags().StringVar(&in.kind, "kind", "", "PRINCIPAL or RESOURCE")
	cmd.Flags().StringArrayVar(&in.parents, "parent", nil, `Parent entity, Type::"id" (repeatable; dangerous)`)
	cmd.Flags().StringArrayVar(&in.attrs, "attr", nil, "Attribute key=value (repeatable; string values; no secrets)")
	cmd.Flags().StringSliceVar(&in.targets, "target", nil, "Target PDP scope (repeatable)")
	cmd.Flags().StringVar(&in.active, "active", "", "Create the entity active (true, the default) or inactive (false)")
	cmdmeta.FlagEnum(cmd, "kind", entityKinds...)

	return write(cmd, &opts, cmdmeta.TierDangerous)
}

func runEntityAdd(f *factory.Factory, cmd *cobra.Command, in entityFlags, opts aicmd.ConfirmOpts) error {
	body := map[string]any{}

	if in.file != "" {
		m, err := readJSONObject(f, in.file)
		if err != nil {
			return err
		}

		body = m
	}

	for flag, key := range map[string]string{"entity-id": "entityId", "type": "entityType"} {
		if cmd.Flags().Changed(flag) {
			body[key] = map[string]string{"entity-id": in.entityID, "type": in.typ}[flag]
		}
	}

	if cmd.Flags().Changed("kind") {
		body["kind"] = in.kind
	}

	if err := applyEntityFlags(body, in, true); err != nil {
		return err
	}

	entityID, _ := body["entityId"].(string)
	entityType, _ := body["entityType"].(string)
	kind, _ := body["kind"].(string)

	k, err := enumFlag("kind", kind, entityKinds...)
	if err != nil {
		return err
	}

	body["kind"] = k

	switch {
	case entityID == "" || entityType == "" || k == "":
		return clierr.Usage("an entity needs an entityId, an entityType and a kind").
			WithHint("pass --entity-id, --type and --kind, or -f <entity.json>")
	case client.ValidateID(entityID) != nil:
		return clierr.Usage("invalid entityId %q", clierr.Sanitize(entityID))
	case !entityTypeRE.MatchString(entityType):
		return clierr.Usage("invalid entityType %q", clierr.Sanitize(entityType))
	}

	if _, err := f.AI().GetAuthzEntity(entityID); err == nil {
		return clierr.Conflict("entity %q already exists; add never overwrites it", clierr.Sanitize(entityID)).
			WithHint("change it with 'gctl ai authz entity update " + hintID(entityID, "<entityId>") + "'")
	} else if !isNotFound(err) {
		return err
	}

	raw, _ := json.Marshal(body)
	parents, _ := body["parents"].([]any)

	plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{
		Action: "create", Method: http.MethodPost, Path: planPath("entities"), Kind: "AuthzEntity", ID: entityID,
		Description: entityType + " " + k, BodyDigest: aicmd.BodyDigest(json.RawMessage(raw)),
	})

	if len(parents) > 0 {
		plan.Tier = cmdmeta.TierDangerous
		plan.Note(fmt.Sprintf("the entity gets %d parent(s): it is granted whatever its parents are granted", len(parents)))
	}

	if ok, err := aicmd.Confirm(f, opts, plan); !ok {
		return err
	}

	if _, err := f.AI().UpsertAuthzEntity(raw); err != nil {
		return err
	}

	return entityReadBack(f, entityID, "created", body)
}

// applyEntityFlags applies --attr, --parent, --target and --active to a
// body (add) on top of what -f gave.
func applyEntityFlags(body map[string]any, in entityFlags, add bool) error {
	attrs, err := parseAttrs(in.attrs)
	if err != nil {
		return err
	}

	if len(attrs) > 0 {
		cur, _ := body["attributes"].(map[string]any)
		if cur == nil {
			cur = map[string]any{}
		}

		for k, v := range attrs {
			cur[k] = v
		}

		body["attributes"] = cur
	}

	if len(in.parents) > 0 {
		parents, ierr := parseParents(in.parents)
		if ierr != nil {
			return ierr
		}

		body["parents"] = toAny(parents)
	}

	if len(in.targets) > 0 {
		body["targets"] = toAny(in.targets)
	}

	active, err := parseActive(in.active)
	if err != nil {
		return err
	}

	if active != nil {
		body["active"] = *active
	}

	if add {
		if _, ok := body["parents"]; !ok {
			body["parents"] = []any{}
		}

		if _, ok := body["active"]; !ok {
			body["active"] = true
		}
	}

	return nil
}

// toAny round-trips v through JSON so it compares like a decoded document.
func toAny(v any) any {
	data, _ := json.Marshal(v)

	return mustDecode(data)
}

// entityReadBack reads the entity after a write and checks type, kind,
// parents and active against the intended body.
func entityReadBack(f *factory.Factory, entityID, status string, want map[string]any) error {
	raw, err := f.AI().GetAuthzEntity(entityID)
	if err != nil {
		return err
	}

	obs := object(raw)

	for _, k := range []string{"entityType", "kind"} {
		if w, ok := want[k].(string); ok && w != str(obs, k) {
			return readBackMismatch("entity "+k, w, str(obs, k))
		}
	}

	if w, ok := want["parents"]; ok && !sameRefs(w, obs["parents"]) {
		return readBackMismatch("entity parents", fmt.Sprint(refList(w)), fmt.Sprint(refList(obs["parents"])))
	}

	if w, ok := want["active"].(bool); ok {
		if got, _ := obs["active"].(bool); got != w {
			return readBackMismatch("entity active", strconv.FormatBool(w), strconv.FormatBool(got))
		}
	}

	parents, _ := obs["parents"].([]any)

	return aicmd.PrintAction(f, aicmd.Action{ID: entityID, Status: status, Target: targetPtr(f), Fields: map[string]any{
		"entityType": str(obs, "entityType"), "kind": str(obs, "kind"), "parents": refList(parents), "active": obs["active"],
	}})
}

// refList renders parent refs as sorted Type::"id" strings.
func refList(v any) []string {
	l, _ := v.([]any)

	out := make([]string, 0, len(l))

	for _, x := range l {
		m, _ := x.(map[string]any)
		out = append(out, fmt.Sprintf("%s::%q", str(m, "entityType"), str(m, "entityId")))
	}

	sort.Strings(out)

	return out
}

func sameRefs(a, b any) bool {
	return strings.Join(refList(toAny(a)), "\n") == strings.Join(refList(toAny(b)), "\n")
}

func newEntityUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		in   entityFlags
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <entityId>",
		Short: "Update an authorization entity",
		Long: "Change the attributes, parents, targets or active flag of an entity (read, merge, then PUT; the " +
			"merge runs on the stored values, and an input value that still holds the redaction mask is refused, so a " +
			"masked secret is never written back). --attr merges one " +
			"attribute, --remove-attr drops one, -f replaces the fields it names. A change of parents or of the " +
			"active flag is dangerous, as is a change of a PRINCIPAL's attributes or targets. Nothing is sent when the result equals the stored entity.",
		Example: `  gctl ai authz entity update github.list_issues --attr team=platform
  gctl ai authz entity update github.list_issues --parent 'MCPServer::"mcp.github"' --dry-run -o json
  gctl ai authz entity update github.list_issues --active=false --confirm <token>`,
		Args: aicmd.ExactArgs("entityId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEntityUpdate(f, cmd, args[0], in, opts)
		},
	}

	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body: any of attributes, parents, targets, active (each replaces)")
	cmd.Flags().StringArrayVar(&in.attrs, "attr", nil, "Set one attribute key=value (repeatable; no secrets)")
	cmd.Flags().StringArrayVar(&in.removeAttrs, "remove-attr", nil, "Remove one attribute (repeatable)")
	cmd.Flags().StringArrayVar(&in.parents, "parent", nil, `Replace the parents with these, Type::"id" (repeatable; dangerous)`)
	cmd.Flags().BoolVar(&in.clearParents, "clear-parents", false, "Remove every parent (dangerous)")
	cmd.Flags().StringSliceVar(&in.targets, "target", nil, "Replace the target PDP scopes (repeatable)")
	cmd.Flags().StringVar(&in.active, "active", "", "Activate (true) or deactivate (false) the entity (dangerous)")

	return write(cmd, &opts, cmdmeta.TierDangerous)
}

func runEntityUpdate(f *factory.Factory, cmd *cobra.Command, entityID string, in entityFlags, opts aicmd.ConfirmOpts) error {
	patch, err := entityPatch(f, in)
	if err != nil {
		return err
	}

	before, err := f.AI().GetAuthzEntity(entityID)
	if err != nil {
		return err
	}

	cur := object(before)
	plan := newPlan(f, cmd, cmdmeta.TierWrite)
	changed := entityChanges(cur, patch)

	principal := str(cur, "kind") == "PRINCIPAL"

	for _, c := range changed {
		// On a principal, attributes and targets grant like parents do
		// (attribute-based policies match them), review SR-WP2-12.
		if c == "parents" || c == "active" || (principal && (c == "attributes" || c == "targets")) {
			plan.Tier = cmdmeta.TierDangerous
		}
	}

	if plan.Tier == cmdmeta.TierDangerous {
		plan.Note("the parents, the active flag, or a principal's attributes or targets change: this changes what the entity is granted")
	}

	if len(changed) > 0 {
		plan.Add(aicmd.PlanItem{Action: "update", Method: http.MethodPut, Path: planPath("entities", "="+entityID), Kind: "AuthzEntity",
			ID: entityID, Description: "change " + strings.Join(changed, ", "), BeforeDigest: aicmd.BeforeDigest(before),
			BodyDigest: aicmd.BodyDigest(patchDigestable(patch))})
	}

	if len(changed) == 0 && !opts.DryRun {
		parents, _ := cur["parents"].([]any)

		return aicmd.PrintAction(f, aicmd.Action{ID: entityID, Status: "unchanged", Target: targetPtr(f), Fields: map[string]any{
			"entityType": str(cur, "entityType"), "kind": str(cur, "kind"), "parents": refList(parents), "active": cur["active"],
		}})
	}

	if ok, err := aicmd.Confirm(f, opts, plan); !ok {
		return err
	}

	if _, err := f.AI().UpdateAuthzEntity(entityID, patch); err != nil {
		return err
	}

	want := map[string]any{}
	if patch.Parents != nil {
		want["parents"] = toAny(*patch.Parents)
	}

	if patch.Active != nil {
		want["active"] = *patch.Active
	}

	return entityReadBack(f, entityID, "updated", want)
}

// entityPatch builds the service patch from -f and the flags.
func entityPatch(f *factory.Factory, in entityFlags) (gamma.AuthzEntityPatch, error) {
	var patch gamma.AuthzEntityPatch

	if in.file != "" {
		m, err := readJSONObject(f, in.file)
		if err != nil {
			return patch, err
		}

		if err := patchFromFile(&patch, m); err != nil {
			return patch, err
		}
	}

	attrs, err := parseAttrs(in.attrs)
	if err != nil {
		return patch, err
	}

	if len(attrs) > 0 {
		patch.SetAttributes = attrs
	}

	patch.RemoveAttributes = in.removeAttrs

	if len(in.parents) > 0 {
		parents, err := parseParents(in.parents)
		if err != nil {
			return patch, err
		}

		patch.Parents = &parents
	}

	if in.clearParents {
		patch.Parents = &[]gamma.AuthzEntityRef{}
	}

	if len(in.targets) > 0 {
		t := in.targets
		patch.Targets = &t
	}

	if a, err := parseActive(in.active); err != nil {
		return patch, err
	} else if a != nil {
		patch.Active = a
	}

	return patch, nil
}

func patchFromFile(patch *gamma.AuthzEntityPatch, m map[string]any) error {
	for k := range m {
		switch k {
		case "attributes", "parents", "targets", "active":
		case "entityId", "entityType", "kind":
			return clierr.Usage("-f: %s is fixed at creation and cannot be updated", k)
		default:
			return clierr.Usage("-f: unknown field %q (allowed: attributes, parents, targets, active)", clierr.Sanitize(k))
		}
	}

	if a, ok := m["attributes"].(map[string]any); ok {
		patch.Attributes = a
	}

	if v, ok := m["parents"]; ok {
		var refs []gamma.AuthzEntityRef

		data, _ := json.Marshal(v)
		if err := json.Unmarshal(data, &refs); err != nil {
			return clierr.Usage("-f: parents must be a list of {entityType, entityId}")
		}

		patch.Parents = &refs
	}

	if v, ok := stringList(m["targets"]); ok {
		patch.Targets = &v
	}

	if v, ok := m["active"].(bool); ok {
		patch.Active = &v
	}

	return nil
}

// entityChanges lists the fields the patch changes against the (redacted)
// stored entity. A masked attribute compares as changed, which only costs
// an extra PUT.
func entityChanges(cur map[string]any, p gamma.AuthzEntityPatch) []string {
	var changed []string

	attrs, _ := cur["attributes"].(map[string]any)
	next := map[string]any{}

	for k, v := range attrs {
		next[k] = v
	}

	if p.Attributes != nil {
		next, _ = toAny(p.Attributes).(map[string]any)
		if next == nil {
			next = map[string]any{}
		}
	}

	for k, v := range p.SetAttributes {
		next[k] = v
	}

	for _, k := range p.RemoveAttributes {
		delete(next, k)
	}

	if !sameJSON(toAny(next), toAny(attrs)) && (len(next) != 0 || len(attrs) != 0) {
		changed = append(changed, "attributes")
	}

	if p.Parents != nil && !sameRefs(toAny(*p.Parents), cur["parents"]) {
		changed = append(changed, "parents")
	}

	if p.Targets != nil {
		curT, _ := stringList(cur["targets"])
		if !sameSet(*p.Targets, curT) {
			changed = append(changed, "targets")
		}
	}

	if p.Active != nil {
		if a, _ := cur["active"].(bool); a != *p.Active {
			changed = append(changed, "active")
		}
	}

	return changed
}

// patchDigestable is the patch as a JSON-able value, for the body digest.
func patchDigestable(p gamma.AuthzEntityPatch) map[string]any {
	return map[string]any{
		"attributes": p.Attributes, "set": p.SetAttributes, "remove": p.RemoveAttributes,
		"parents": p.Parents, "targets": p.Targets, "active": p.Active,
	}
}

func newEntityDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <entityId>",
		Short: "Delete an authorization entity",
		Long: "Delete an authorization entity. The server CASCADES: each child whose only parent is this entity is " +
			"deleted with it. The plan shows the children counts. A missing entity exits 5.",
		Example: `  gctl ai authz entity delete github.list_issues --dry-run -o json
  gctl ai authz entity delete github.list_issues --confirm <token>`,
		Args: aicmd.ExactArgs("entityId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			entityID := args[0]

			before, err := f.AI().GetAuthzEntity(entityID)
			if err != nil {
				return err
			}

			cur := object(before)
			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{
				Action: "delete", Method: http.MethodDelete, Path: planPath("entities", "="+entityID), Kind: "AuthzEntity", ID: entityID,
				Description: str(cur, "entityType") + " " + str(cur, "kind"), BeforeDigest: aicmd.BeforeDigest(before),
			})

			if err := noteChildren(f, plan, []string{entityID}); err != nil {
				return err
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if err := f.AI().DeleteAuthzEntity(entityID); err != nil {
				return err
			}

			return expectGone(f, entityID, func() error { _, err := f.AI().GetAuthzEntity(entityID); return err },
				map[string]any{"entityType": str(cur, "entityType")})
		},
	}

	return dangerous(cmd, &opts)
}

// noteChildren adds the cascade warning built from _children-counts.
func noteChildren(f *factory.Factory, plan *aicmd.Plan, ids []string) error {
	raw, err := f.AI().AuthzEntityChildrenCounts(ids)
	if err != nil {
		return err
	}

	data, _ := object(raw)["data"].([]any)

	for _, d := range data {
		m, _ := d.(map[string]any)
		children, _ := m["children"].([]any)

		var parts []string

		for _, c := range children {
			cm, _ := c.(map[string]any)
			parts = append(parts, fmt.Sprintf("%s x%v", str(cm, "entityType"), cm["count"]))
		}

		if len(parts) > 0 {
			plan.Note(fmt.Sprintf("%s has children (%s): each child with no other parent is deleted with it (cascade)",
				str(m, "entityId"), strings.Join(parts, ", ")))
		}
	}

	return nil
}

func newEntityFacetsCmd(f *factory.Factory) *cobra.Command {
	var children []string

	cmd := &cobra.Command{
		Use:   "facets",
		Short: "Show the facets of authorization entities",
		Long: "Show the entity types and sources present in the environment. --children <entityId> (repeatable) " +
			"shows how many children each of those entities has, by type.",
		Example: `  gctl ai authz entity facets
  gctl ai authz entity facets --children mcp.github -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if len(children) > 0 {
				raw, err := f.AI().AuthzEntityChildrenCounts(children)
				if err != nil {
					return err
				}

				return printDoc(f, raw, "")
			}

			raw, err := f.AI().AuthzEntityFacets()
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	cmd.Flags().StringArrayVar(&children, "children", nil, "Show the children counts of this entityId (repeatable)")

	return read(cmd)
}
