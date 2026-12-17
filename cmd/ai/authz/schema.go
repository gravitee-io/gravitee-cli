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
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

func newSchemaGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("schema", "Manage authorization schemas", "schemas")
	aicmd.ROHelp(cmd, "Browse authorization schemas", "")

	base := aicmd.GroupCmd("base", "Manage the base authorization schema")
	aicmd.ROHelp(base, "Show the base authorization schema", "")
	base.AddCommand(newSchemaBaseGetCmd(f), newSchemaBaseSetCmd(f), newSchemaBaseDeleteCmd(f))

	cmd.AddCommand(base, newSchemaValidateCmd(f), newSchemaListCmd(f), newSchemaGetCmd(f), newSchemaCreateCmd(f),
		newSchemaUpdateCmd(f), newSchemaDeleteCmd(f), newSchemaImpactCmd(f), newSchemaDeleteImpactCmd(f))

	return cmd
}

// schemaText reads a schema from a file: a JSON object with "schema", or
// the schema text itself.
func schemaText(f *factory.Factory, path string) (string, error) {
	data, err := readInput(f, path, "-f")
	if err != nil {
		return "", err
	}

	if m, ok := mustDecode(data).(map[string]any); ok {
		if s, ok := m["schema"].(string); ok {
			return s, nil
		}

		return "", clierr.Usage("-f %q is a JSON object without a schema field", clierr.Sanitize(path))
	}

	if strings.TrimSpace(string(data)) == "" {
		return "", clierr.Usage("-f %q is empty", clierr.Sanitize(path))
	}

	return string(data), nil
}

func newSchemaBaseGetCmd(f *factory.Factory) *cobra.Command {
	var parsed bool

	cmd := &cobra.Command{
		Use:     "get",
		Short:   "Show the base authorization schema",
		Long:    "Show the single environment schema (the base schema). --parsed shows the server's parsed view.",
		Example: "  gctl ai authz schema base get\n  gctl ai authz schema base get --parsed -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			get := f.AI().GetAuthzBaseSchema
			if parsed {
				get = f.AI().GetAuthzBaseSchemaParsed
			}

			raw, err := get()
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	cmd.Flags().BoolVar(&parsed, "parsed", false, "Show the parsed schema")

	return read(cmd)
}

func newSchemaBaseSetCmd(f *factory.Factory) *cobra.Command {
	var (
		file string
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "set",
		Short: "Replace the base authorization schema",
		Long: "Replace the environment's base schema (an environment-wide singleton the server marks deprecated; " +
			"named schemas are preferred). The text is validated on the server first; an invalid schema exits 10 " +
			"and nothing is written. Dangerous.",
		Example: `  gctl ai authz schema base set -f schema.txt --dry-run -o json
  gctl ai authz schema base set -f schema.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return clierr.Usage("-f <schema file> is required")
			}

			text, err := schemaText(f, file)
			if err != nil {
				return err
			}

			if ierr := validateSchemaText(f, text); ierr != nil {
				return ierr
			}

			before, err := f.AI().GetAuthzBaseSchema()
			if err != nil {
				return err
			}

			if str(object(before), "schema") == text && !opts.DryRun {
				return aicmd.PrintAction(f, aicmd.Action{Status: "unchanged", Target: targetPtr(f)})
			}

			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "replace", Method: http.MethodPut,
				Path: planPath("schema"), Kind: "AuthzBaseSchema", BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(text)})
			plan.Note("replaces the environment-wide base schema")

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			if _, ierr := f.AI().SetAuthzBaseSchema(text); ierr != nil {
				return ierr
			}

			after, err := f.AI().GetAuthzBaseSchema()
			if err != nil {
				return err
			}

			if str(object(after), "schema") != text {
				return readBackMismatch("base schema", "the new text", "different text")
			}

			return aicmd.PrintAction(f, aicmd.Action{Status: "replaced", Target: targetPtr(f), Fields: map[string]any{"bytes": len(text)}})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", `Schema text, or JSON {"schema": "…"} (required; '-' reads stdin)`)

	return cmdmeta.VerifiedOn(dangerous(cmd, &opts), cmdmeta.VerifiedScratch)
}

// validateSchemaText runs the server validation; invalid → exit 10.
func validateSchemaText(f *factory.Factory, text string) error {
	raw, err := f.AI().ValidateAuthzSchema(text)
	if err != nil {
		return err
	}

	res := object(raw)
	if valid, _ := res["valid"].(bool); !valid {
		return clierr.Findings("the schema is not valid; nothing was written").WithDetails(map[string]any{"validation": res})
	}

	return nil
}

func newSchemaBaseDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete the base authorization schema",
		Long:  "Delete the environment's base schema (an environment-wide singleton). Dangerous.",
		Example: `  gctl ai authz schema base delete --dry-run -o json
  gctl ai authz schema base delete --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			before, err := f.AI().GetAuthzBaseSchema()
			if err != nil {
				return err
			}

			if str(object(before), "schema") == "" && !opts.DryRun {
				return aicmd.PrintAction(f, aicmd.Action{Status: "unchanged", Target: targetPtr(f)})
			}

			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "delete", Method: http.MethodDelete,
				Path: planPath("schema"), Kind: "AuthzBaseSchema", BeforeDigest: aicmd.BeforeDigest(before)})
			plan.Note("deletes the environment-wide base schema")

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			if ierr := f.AI().DeleteAuthzBaseSchema(); ierr != nil {
				return ierr
			}

			after, err := f.AI().GetAuthzBaseSchema()
			if err != nil && !isNotFound(err) {
				return err
			}

			if err == nil && str(object(after), "schema") != "" {
				return readBackMismatch("base schema", "empty", "still set")
			}

			return aicmd.PrintAction(f, aicmd.Action{Status: "deleted", Target: targetPtr(f)})
		},
	}

	return cmdmeta.VerifiedOn(dangerous(cmd, &opts), cmdmeta.VerifiedScratch)
}

func newSchemaValidateCmd(f *factory.Factory) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate an authorization schema",
		Long:  "Ask the server whether a schema text parses. Nothing is stored. Exits 10 when it is not valid.",
		Example: `  gctl ai authz schema validate -f schema.txt
  cat schema.txt | gctl ai authz schema validate -f - -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if file == "" {
				return clierr.Usage("-f <schema file> is required")
			}

			text, err := schemaText(f, file)
			if err != nil {
				return err
			}

			raw, err := f.AI().ValidateAuthzSchema(text)
			if err != nil {
				return err
			}

			if err := printDoc(f, raw, ""); err != nil {
				return err
			}

			if valid, _ := object(raw)["valid"].(bool); !valid {
				return clierr.Findings("the schema is not valid")
			}

			return nil
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", `Schema text, or JSON {"schema": "…"} (required; '-' reads stdin)`)

	return roPost(read(cmd))
}

var schemaColumns = []aicmd.Column{
	col("name", "name"), joinCol("targets", "targets"), col("parses", "parses"), countCol("warnings", "warnings"), col("id", "id"),
}

func newSchemaListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List authorization schemas",
		Long:    "List the named schema documents (one per PDP target; the server returns them all at once).",
		Example: "  gctl ai authz schema list\n  gctl ai authz schema list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			page, err := f.AI().ListAuthzSchemas()
			if err != nil {
				return err
			}

			return printPage(f, page, "id", schemaColumns)
		},
	}

	return read(cmd)
}

// schemaByID finds a schema document in the list (there is no single GET).
func schemaByID(f *factory.Factory, id string) (map[string]any, []byte, error) {
	cur, raw, _, err := schemaInList(f, id)

	return cur, raw, err
}

// schemaInList is schemaByID that also returns the whole list it read.
func schemaInList(f *factory.Factory, id string) (map[string]any, []byte, []json.RawMessage, error) {
	// Schema ids are server UUIDs (SR-WP2-11): refuse another shape before
	// the list read, as the id routes do.
	if err := client.ValidateUUID(id); err != nil {
		return nil, nil, nil, err
	}

	page, err := f.AI().ListAuthzSchemas()
	if err != nil {
		return nil, nil, nil, err
	}

	for _, raw := range page.Items {
		if m := object(raw); str(m, "id") == id {
			return m, raw, page.Items, nil
		}
	}

	return nil, nil, nil, clierr.NotFound("schema %q not found", clierr.Sanitize(id)).WithHint("run 'gctl ai authz schema list'")
}

// schemaCreateConflict reads the schema list once and refuses a create
// whose name is taken, or one of whose targets already holds a schema (the
// server answers 409 SchemaTargetTaken, and its impact preview does not
// show it: spike WP2-R1 session 3). Both exit 6 before the plan.
func schemaCreateConflict(f *factory.Factory, doc gamma.AuthzSchemaDocument) error {
	page, err := f.AI().ListAuthzSchemas()
	if err != nil {
		return err
	}

	return schemaConflict(page.Items, "", doc.Name, doc.Targets)
}

// schemaConflict refuses a name another schema holds (the server accepts a
// duplicate name, but names are how people and agents tell schemas apart)
// or a target another schema holds (the server answers 409
// SchemaTargetTaken). selfID is skipped (an update); an empty name or no
// targets skips that check. Both exit 6 with the holder's id.
func schemaConflict(items []json.RawMessage, selfID, name string, targets []string) error {
	for _, raw := range items {
		m := object(raw)
		id := str(m, "id")

		if id == selfID {
			continue
		}

		if name != "" && str(m, "name") == name {
			return clierr.Conflict("a schema named %q already exists", clierr.Sanitize(name)).
				WithDetails(map[string]any{"id": id}).
				WithHint("change it with 'gctl ai authz schema update " + hintID(id, "<id from error.details>") + "', or pick another name")
		}

		held, _ := stringList(m["targets"])
		for _, t := range targets {
			if slices.Contains(held, t) {
				return clierr.Conflict("target %q already holds schema %q (a target holds one schema)", clierr.Sanitize(t), clierr.Sanitize(str(m, "name"))).
					WithDetails(map[string]any{"id": id, "target": t}).
					WithHint("change that schema with 'gctl ai authz schema update " + hintID(id, "<id from error.details>") + "', or pick another target")
			}
		}
	}

	return nil
}

// oneGateway refuses targets on more than one PDP gateway before any call:
// the server assigns a schema document to one gateway (400
// InvalidArgument, live on authz 3.25.3). A gateway is a targetPdpId or a
// targetPdpId@tag, and the server counts each distinct form as its own
// gateway: id@t1 with id@t2, or id with id@t1, is refused the same way as
// two different ids. A repeated identical target counts once.
func oneGateway(targets []string) error {
	var gateways []string

	for _, t := range targets {
		if !slices.Contains(gateways, t) {
			gateways = append(gateways, t)
		}
	}

	if len(gateways) > 1 {
		return clierr.Usage("a schema applies to one PDP gateway (a targetPdpId or one targetPdpId@tag), got %d (%s)",
			len(gateways), clierr.Sanitize(strings.Join(gateways, ", "))).
			WithHint("create one schema per PDP gateway")
	}

	return nil
}

func newSchemaGetCmd(f *factory.Factory) *cobra.Command {
	var parsed bool

	cmd := &cobra.Command{
		Use:   "get <schemaId>",
		Short: "Show an authorization schema",
		Long:  "Show a named schema document (read from the list: the server has no single-schema read). --parsed shows the parsed view.",
		Example: `  gctl ai authz schema get 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 -o json
  gctl ai authz schema get 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 --parsed -o yaml`,
		Args: aicmd.ExactArgs("schemaId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if parsed {
				raw, err := f.AI().AuthzSchemaParsed(args[0])
				if err != nil {
					return err
				}

				return printDoc(f, raw, "")
			}

			_, raw, err := schemaByID(f, args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "id")
		},
	}

	cmd.Flags().BoolVar(&parsed, "parsed", false, "Show the parsed schema")

	return read(cmd)
}

// schemaInput holds the flags of create, update and impact.
type schemaInput struct {
	file, schemaFile, name string
	targets                []string
}

func (in *schemaInput) flags(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body: name, schema, targets ('-' reads stdin)")
	cmd.Flags().StringVar(&in.schemaFile, "schema-file", "", "File holding the schema text ('-' reads stdin)")
	cmd.Flags().StringVar(&in.name, "name", "", "Schema name")
	cmd.Flags().StringSliceVar(&in.targets, "target", nil, "PDP the schema applies to: a targetPdpId, or targetPdpId@tag (one PDP gateway per schema)")
}

// load returns the fields given (-f first, then flags on top).
func (in *schemaInput) load(f *factory.Factory, cmd *cobra.Command) (gamma.AuthzSchemaPatch, error) {
	var p gamma.AuthzSchemaPatch

	if in.file != "" {
		m, err := readJSONObject(f, in.file)
		if err != nil {
			return p, err
		}

		if v, ok := m["name"].(string); ok {
			p.Name = &v
		}

		if v, ok := m["schema"].(string); ok {
			p.Schema = &v
		}

		if v, ok := stringList(m["targets"]); ok {
			p.Targets = &v
		}
	}

	if in.schemaFile != "" {
		data, err := readInput(f, in.schemaFile, "--schema-file")
		if err != nil {
			return p, err
		}

		s := string(data)
		p.Schema = &s
	}

	if cmd.Flags().Changed("name") {
		p.Name = &in.name
	}

	if cmd.Flags().Changed("target") {
		t := in.targets
		p.Targets = &t
	}

	return p, nil
}

func fullDocument(p gamma.AuthzSchemaPatch) (gamma.AuthzSchemaDocument, error) {
	if p.Name == nil || p.Schema == nil || p.Targets == nil || strings.TrimSpace(*p.Name) == "" || len(*p.Targets) == 0 {
		return gamma.AuthzSchemaDocument{}, clierr.Usage("a schema needs a name, a schema text and at least one target").
			WithHint("pass --name, --schema-file and --target, or -f <body.json>")
	}

	if err := oneGateway(*p.Targets); err != nil {
		return gamma.AuthzSchemaDocument{}, err
	}

	return gamma.AuthzSchemaDocument{Name: *p.Name, Schema: *p.Schema, Targets: *p.Targets}, nil
}

// noteImpact adds the impact preview to a plan.
func noteImpact(plan *aicmd.Plan, raw []byte) {
	m := object(raw)
	conflicts, _ := m["conflicts"].([]any)
	plan.Note(fmt.Sprintf("impact preview: %v object(s) broken, %v fixed, %d conflict(s)", m["brokenTotal"], m["fixedTotal"], len(conflicts)))
}

func newSchemaCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		in   schemaInput
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an authorization schema",
		Long: "Create a named schema document for a PDP gateway (one targetPdpId, optionally as targetPdpId@tag; " +
			"two gateways, or two tag forms of one targetPdpId, exit 2). A target holds one document: a taken target, or a schema with the same " +
			"name, exits 6 before the plan. The server's impact preview (what the schema would break or fix) is part " +
			"of the plan. Dangerous: a schema on a strict PDP makes it refuse writes.",
		Example: `  gctl ai authz schema create --name team-schema --schema-file schema.txt --target team-pdp --dry-run -o json
  gctl ai authz schema create -f schema.json --confirm <token>`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := in.load(f, cmd)
			if err != nil {
				return err
			}

			doc, err := fullDocument(p)
			if err != nil {
				return err
			}

			if cerr := schemaCreateConflict(f, doc); cerr != nil {
				return cerr
			}

			impact, err := f.AI().AuthzSchemaImpact(doc)
			if err != nil {
				return err
			}

			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "create", Method: http.MethodPost, Path: planPath("schemas"),
				Kind: "AuthzSchema", ID: doc.Name, Description: "targets " + strings.Join(doc.Targets, ","), BodyDigest: aicmd.BodyDigest(doc)})
			noteImpact(plan, impact)

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			created, err := f.AI().CreateAuthzSchema(doc)
			if err != nil {
				return err
			}

			return schemaReadBack(f, str(object(created), "id"), "created", doc)
		},
	}

	in.flags(cmd)

	return dangerous(cmd, &opts)
}

// schemaReadBack reads a schema document after a write.
func schemaReadBack(f *factory.Factory, id, status string, want gamma.AuthzSchemaDocument) error {
	obs, _, err := schemaByID(f, id)
	if isNotFound(err) {
		return readBackMismatch("schema "+id, "listed", "absent")
	}

	if err != nil {
		return err
	}

	if str(obs, "schema") != want.Schema {
		return readBackMismatch("schema text", "the text sent", "different text")
	}

	if str(obs, "name") != want.Name {
		return readBackMismatch("schema name", want.Name, str(obs, "name"))
	}

	if got, _ := stringList(obs["targets"]); !sameSet(got, want.Targets) {
		return readBackMismatch("schema targets", strings.Join(want.Targets, ","), strings.Join(got, ","))
	}

	warnings, _ := obs["warnings"].([]any)

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: status, Target: targetPtr(f), Fields: map[string]any{
		"name": str(obs, "name"), "targets": want.Targets, "parses": obs["parses"], "warnings": len(warnings),
	}})
}

func newSchemaUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		in   schemaInput
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <schemaId>",
		Short: "Update an authorization schema",
		Long: "Change the name, text or targets of a named schema (read, merge on the stored values, then PUT). The " +
			"impact preview is part of the plan. Nothing is sent when nothing changes. A new name or target that " +
			"another schema holds exits 6 before the plan; two PDP gateways (or two tag forms of one) exit 2. A missing schema " +
			"exits 5. Dangerous.",
		Example: `  gctl ai authz schema update 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 --schema-file schema.txt --dry-run -o json
  gctl ai authz schema update 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 --schema-file schema.txt --confirm <token>`,
		Args: aicmd.ExactArgs("schemaId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSchemaUpdate(f, cmd, args, in, opts)
		},
	}

	in.flags(cmd)

	return dangerous(cmd, &opts)
}

func newSchemaDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <schemaId>",
		Short: "Delete an authorization schema",
		Long:  "Delete a named schema document. The server's delete-impact preview is part of the plan. A missing schema exits 5.",
		Example: `  gctl ai authz schema delete 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 --dry-run -o json
  gctl ai authz schema delete 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 --confirm <token>`,
		Args: aicmd.ExactArgs("schemaId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			cur, raw, err := schemaByID(f, id)
			if err != nil {
				return err
			}

			impact, err := f.AI().AuthzSchemaDeleteImpact(id)
			if err != nil {
				return err
			}

			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "delete", Method: http.MethodDelete,
				Path: planPath("schemas", "="+id), Kind: "AuthzSchema", ID: id, Description: str(cur, "name"), BeforeDigest: aicmd.BeforeDigest(raw)})
			noteImpact(plan, impact)

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if err := f.AI().DeleteAuthzSchema(id); err != nil {
				return err
			}

			return expectGone(f, id, func() error { _, _, err := schemaByID(f, id); return err }, map[string]any{"name": str(cur, "name")})
		},
	}

	return dangerous(cmd, &opts)
}

func newSchemaImpactCmd(f *factory.Factory) *cobra.Command {
	var in schemaInput

	cmd := &cobra.Command{
		Use:   "impact",
		Short: "Show what an authorization schema change would affect",
		Long:  "Ask the server what a schema document would break or fix on its targets, without storing anything.",
		Example: `  gctl ai authz schema impact --name team-schema --schema-file schema.txt --target team-pdp
  gctl ai authz schema impact -f schema.json -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := in.load(f, cmd)
			if err != nil {
				return err
			}

			doc, err := fullDocument(p)
			if err != nil {
				return err
			}

			raw, err := f.AI().AuthzSchemaImpact(doc)
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	in.flags(cmd)

	return roPost(read(cmd))
}

func newSchemaDeleteImpactCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "delete-impact <schemaId>",
		Short:   "Show what deleting an authorization schema would affect",
		Long:    "Ask the server what deleting a schema document would break or fix.",
		Example: "  gctl ai authz schema delete-impact 0f77eb64-f4af-4d40-8d7d-41224dcb2b07 -o json",
		Args:    aicmd.ExactArgs("schemaId"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().AuthzSchemaDeleteImpact(args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	return read(cmd)
}

func runSchemaUpdate(f *factory.Factory, cmd *cobra.Command, args []string, in schemaInput, opts aicmd.ConfirmOpts) error {
	id := args[0]

	p, err := in.load(f, cmd)
	if err != nil {
		return err
	}

	if p.Targets != nil {
		if gerr := oneGateway(*p.Targets); gerr != nil {
			return gerr
		}
	}

	cur, raw, items, err := schemaInList(f, id)
	if err != nil {
		return err
	}

	next, changed := schemaChanges(cur, p)

	if len(changed) == 0 && !opts.DryRun {
		return schemaReadBack(f, id, "unchanged", next)
	}

	if cerr := schemaUpdateConflict(items, id, next, changed); cerr != nil {
		return cerr
	}

	plan := newPlan(f, cmd, cmdmeta.TierDangerous)

	if len(changed) > 0 {
		impact, err := f.AI().AuthzSchemaImpact(next)
		if err != nil {
			return err
		}

		plan.Add(aicmd.PlanItem{Action: "update", Method: http.MethodPut, Path: planPath("schemas", "="+id), Kind: "AuthzSchema", ID: id,
			Description: "change " + strings.Join(changed, ", "), BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(next)})
		noteImpact(plan, impact)
	}

	if ok, err := aicmd.Confirm(f, opts, plan); !ok {
		return err
	}

	if _, err := f.AI().UpdateAuthzSchema(id, p); err != nil {
		return err
	}

	return schemaReadBack(f, id, "updated", next)
}

// schemaChanges merges the given fields on the stored schema and names the
// fields that change.
func schemaChanges(cur map[string]any, p gamma.AuthzSchemaPatch) (gamma.AuthzSchemaDocument, []string) {
	next := gamma.AuthzSchemaDocument{Name: str(cur, "name"), Schema: str(cur, "schema")}
	next.Targets, _ = stringList(cur["targets"])

	var changed []string

	if p.Name != nil && *p.Name != next.Name {
		next.Name, changed = *p.Name, append(changed, "name")
	}

	if p.Schema != nil && *p.Schema != next.Schema {
		next.Schema, changed = *p.Schema, append(changed, "schema")
	}

	if p.Targets != nil && !sameSet(*p.Targets, next.Targets) {
		next.Targets, changed = *p.Targets, append(changed, "targets")
	}

	return next, changed
}

// schemaUpdateConflict refuses a new name or target that another schema
// holds, before the plan (the server would answer 409 on the target and
// accept the name). Unchanged fields are not checked.
func schemaUpdateConflict(items []json.RawMessage, id string, next gamma.AuthzSchemaDocument, changed []string) error {
	var (
		name    string
		targets []string
	)

	if slices.Contains(changed, "name") {
		name = next.Name
	}

	if slices.Contains(changed, "targets") {
		targets = next.Targets
	}

	return schemaConflict(items, id, name, targets)
}
