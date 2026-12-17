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

// Package workflowtool holds `gctl ai workflow-tool` (wp3-mcp): Arazzo
// workflow tools. A published workflow tool becomes the catalog tool
// mcp-tool.<name>; it runs through a studio (there is no execute route).
package workflowtool

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// NewWorkflowToolCmd builds the group.
func NewWorkflowToolCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("workflow-tool", "Manage workflow tools (Arazzo)", "workflow-tools")
	aicmd.ROHelp(cmd, "Browse workflow tools (Arazzo)", "")
	cmd.AddCommand(newListCmd(f), newGetCmd(f), newCreateCmd(f), newUpdateCmd(f), newValidateCmd(f), newPublishCmd(f), newDeleteCmd(f))

	return cmd
}

func aim(segs ...string) string { return mcpcli.Path(mcpcli.AIM, segs...) }

const exampleID = "3c9e0d1a-0000-4000-8000-000000000001"

func newListCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workflow tools",
		Example: `  gctl ai workflow-tool list
  gctl ai workflow-tool list --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			res, err := f.AI().ListWorkflowTools(gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All})
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(res.Items, res.Page, res.PerPage, res.TotalCount, res.Truncated), []aicmd.Column{
				{Name: "name", Value: func(m map[string]any) string { return aicmd.Field(m, "name") }},
				{Name: "status", Value: func(m map[string]any) string { return aicmd.Field(m, "status") }},
				{Name: "entity-id", Value: func(m map[string]any) string { return aicmd.Field(m, "entityId") }},
				{Name: "published-tool", Value: func(m map[string]any) string { return aicmd.Field(m, "publishedMcpToolId") }},
				{Name: "id", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
			})
		},
	}

	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show a workflow tool",
		Example: "  gctl ai workflow-tool get " + exampleID + " -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := checkID(args[0]); err != nil {
				return err
			}

			data, err := f.AI().GetWorkflowTool(args[0])
			if err != nil {
				return err
			}

			return mcpcli.PrintObject(f, data, []mcpcli.Row{
				{Label: "NAME", Path: []string{"name"}},
				{Label: "ID", Path: []string{"id"}},
				{Label: "ENTITY-ID", Path: []string{"entityId"}},
				{Label: "STATUS", Path: []string{"status"}},
				{Label: "PUBLISHED-TOOL", Path: []string{"publishedMcpToolId"}},
				{Label: "DESCRIPTION", Path: []string{"description"}},
			})
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// readArazzo reads an Arazzo document (YAML or JSON) as the string AIM
// stores; JSON is valid YAML for the server's reader.
func readArazzo(path string) (string, error) {
	if path == "" {
		return "", clierr.Usage("an Arazzo file is required")
	}

	fi, err := os.Stat(path)
	if err != nil {
		return "", clierr.Usage("cannot read %q", clierr.Sanitize(path))
	}

	if fi.Size() > mcpcli.MaxFileBytes {
		return "", clierr.Usage("%q is larger than %d bytes", clierr.Sanitize(path), mcpcli.MaxFileBytes)
	}

	data, err := os.ReadFile(path) //nolint:gosec // the user names the file to read
	if err != nil {
		return "", clierr.Usage("cannot read %q", clierr.Sanitize(path))
	}

	if _, err := mcpcli.ParseDocument(data); err != nil {
		return "", err
	}

	return string(data), nil
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                                        aicmd.ConfirmOpts
		file, name, description, arazzo, sourceAuth string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workflow tool",
		Long: "Create a workflow tool (status DRAFT) from an Arazzo 1.1.0 document whose sourceDescriptions point at " +
			"API proxies (apim://api/<apiId>). Validate it first with 'workflow-tool validate'; publish it with " +
			"'workflow-tool publish'. --source-auth-file holds [{sourceRef, apiEntityId, authProfileId?}]: each sourceRef " +
			"must name a sourceDescription of the document and each authProfileId an auth profile (checked before any " +
			"write, exit 2; publish would refuse them). The server derives the entityId from the name, or from a " +
			"given entityId, as workflow-tool.<lower-case slug> (a leading workflow-tool. is not repeated). A name or " +
			"entityId another workflow tool holds is refused before any write (exit 6), so a second run of the same " +
			"create exits 6 and writes nothing. status cannot be set (publish makes a tool ACTIVE). The tool is read " +
			"back: every key sent must show (exit 6 otherwise).",
		Example: `  gctl ai workflow-tool create --name onboard_engineer --arazzo-file onboard.arazzo.yaml
  gctl ai workflow-tool create -f workflow-tool.json --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := createBody(file, name, description, arazzo, sourceAuth)
			if err != nil {
				return err
			}

			if strings.TrimSpace(mcpcli.Str(body, "name")) == "" {
				return clierr.Usage("the workflow tool needs a name")
			}

			if err = checkKeys(body, true); err != nil {
				return err
			}

			want, notes, err := createChecks(f, body)
			if err != nil {
				return err
			}

			if err = refuseClash(f, "", mcpcli.Str(body, "name"), mcpcli.Str(want, "entityId")); err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, Notes: notes,
				Items: []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("workflow-tools"), Kind: "WorkflowTool",
					Description: "create " + mcpcli.Str(body, "name"), BodyDigest: aicmd.BodyDigest(body)}}}

			return w.Run(func() (aicmd.Action, error) { return applyCreate(f, body, want) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Create from this JSON or YAML request body ({name, description?, entityId?, draftArazzo, sourceAuth?})")
	cmd.Flags().StringVar(&name, "name", "", "Workflow tool name (the catalog tool becomes mcp-tool.<name>)")
	cmd.Flags().StringVar(&description, "description", "", "Description")
	cmd.Flags().StringVar(&arazzo, "arazzo-file", "", "Arazzo 1.1.0 document (YAML or JSON)")
	cmd.Flags().StringVar(&sourceAuth, "source-auth-file", "", "Source auth list [{sourceRef, apiEntityId?, authProfileId}] (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// createBody builds a create request from -f or the flags.
func createBody(file, name, description, arazzo, sourceAuth string) (map[string]any, error) {
	if file != "" {
		if name != "" || arazzo != "" {
			return nil, clierr.Usage("-f cannot be combined with --name or --arazzo-file")
		}

		doc, err := mcpcli.ReadDocument(file)
		if err != nil {
			return nil, err
		}

		// A masked value (a redacted get) would be stored as "********".
		if err = mcpcli.RejectMasked(doc, "workflow tool file"); err != nil {
			return nil, err
		}

		return mcpcli.Object(doc), nil
	}

	if name == "" || arazzo == "" {
		return nil, clierr.Usage("--name and --arazzo-file are required (or pass -f <file>)")
	}

	draft, err := readArazzo(arazzo)
	if err != nil {
		return nil, err
	}

	body := map[string]any{"name": name, "draftArazzo": draft}
	if description != "" {
		body["description"] = description
	}

	if sourceAuth != "" {
		sa, err := mcpcli.ReadDocument(sourceAuth)
		if err != nil {
			return nil, err
		}

		if err = mcpcli.RejectMasked(sa, "source auth file"); err != nil {
			return nil, err
		}

		body["sourceAuth"] = sa
	}

	return body, nil
}

// createChecks normalises the entityId of a create body (in place), checks
// its sourceAuth against its draft, and returns what the created tool must
// show and the plan notes.
func createChecks(f *factory.Factory, body map[string]any) (map[string]any, []string, error) {
	entityID := entitySlug(mcpcli.Str(body, "name"))

	if v, ok := body["entityId"]; ok {
		s, isStr := v.(string)
		if !isStr {
			return nil, nil, clierr.Usage("entityId must be a string")
		}

		send, stored, err := entityRequest(s)
		if err != nil {
			return nil, nil, err
		}

		body["entityId"], entityID = send, stored
	}

	notes := []string{"entityId: " + entityID + " (the catalog tool becomes " + catalogEntity(entityID) + " when published)",
		"status DRAFT: no studio can serve it until 'gctl ai workflow-tool publish'"}

	want := map[string]any{"entityId": entityID, "status": "DRAFT"}

	for _, k := range []string{"description", "draftArazzo", "graphState", "sourceAuth"} {
		if v, ok := body[k]; ok {
			want[k] = v
		}
	}

	if sa, ok := body["sourceAuth"]; ok {
		more, err := checkSourceAuth(f, sa, mcpcli.Str(body, "draftArazzo"), true)
		if err != nil {
			return nil, nil, err
		}

		notes = append(notes, more...)
	}

	return want, notes, nil
}

// applyCreate posts the tool and reads it back by its id: the name and
// every key of want must be the ones sent.
func applyCreate(f *factory.Factory, body, want map[string]any) (aicmd.Action, error) {
	created, err := f.AI().CreateWorkflowTool(body)
	if isConflict(err) {
		return aicmd.Action{}, clierr.Conflict("a workflow tool with this entityId already exists; nothing was stored").
			WithHint("list them with 'gctl ai workflow-tool list'")
	}

	if err != nil {
		return aicmd.Action{}, err
	}

	id := mcpcli.Str(mcpcli.Object(created), "id")

	t, err := readTool(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if got := mcpcli.Str(t, "name"); strings.TrimSpace(got) != strings.TrimSpace(mcpcli.Str(body, "name")) {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the created workflow tool is named %s", aicmd.Cell(got))
	}

	if err = readBackKeys(t, want); err != nil {
		return aicmd.Action{}, err
	}

	return actionOf(id, "created", t), nil
}

// updatePatch reads the update patch from -f and --arazzo-file.
func updatePatch(file, arazzo string) (map[string]any, error) {
	patch := map[string]any{}

	if file != "" {
		doc, err := mcpcli.ReadDocument(file)
		if err != nil {
			return nil, err
		}

		patch = mcpcli.Object(doc)
	}

	if arazzo != "" {
		draft, err := readArazzo(arazzo)
		if err != nil {
			return nil, err
		}

		patch["draftArazzo"] = draft
	}

	return patch, nil
}

// patchBody keeps the updatable keys of a patch that change the tool: body
// is what is sent, want what the tool must show after (an entityId is sent
// without its workflow-tool. prefix and shows with it, spike WP3-R2S5-1);
// present reports that the patch sets an updatable key at all. Only the
// changed keys are sent: the PUT keeps the keys it is not given (spike
// SB-WF-1), an unchanged entityId sent back would be prefixed again, and the
// current tool comes from a redacted read, so rebuilding the body from it
// would write "********" over a credential in draftArazzo or sourceAuth
// (review SEC-WP3-02).
func patchBody(cur, patch map[string]any) (body, want map[string]any, present bool, err error) {
	body, want = map[string]any{}, map[string]any{}

	for _, k := range updatable {
		v, ok := patch[k]
		if !ok {
			continue
		}

		present = true
		shown := v

		if k == "entityId" {
			s, isStr := v.(string)
			if !isStr {
				return nil, nil, true, clierr.Usage("entityId must be a string")
			}

			if v, shown, err = entityRequest(s); err != nil {
				return nil, nil, true, err
			}
		}

		if mcpcli.Changed(cur[k], shown) {
			body[k], want[k] = v, shown
		}
	}

	return body, want, present, nil
}

// readTool reads a workflow tool by the id a write answered with.
func readTool(f *factory.Factory, id string) (map[string]any, error) {
	if id == "" {
		return nil, mcpcli.ReadbackMismatch("the server answered without an id")
	}

	data, err := f.AI().GetWorkflowTool(id)
	if err != nil {
		return nil, err
	}

	return mcpcli.Object(data), nil
}

// actionOf reports a workflow tool.
func actionOf(id, status string, t map[string]any) aicmd.Action {
	return aicmd.Action{ID: id, Status: status, Fields: map[string]any{
		"name": mcpcli.Str(t, "name"), "entityId": mcpcli.Str(t, "entityId"), "workflowStatus": mcpcli.Str(t, "status"),
		"publishedMcpToolId": mcpcli.Str(t, "publishedMcpToolId")}}
}

// toolAction reads a workflow tool back and reports it.
func toolAction(f *factory.Factory, id, status string) (aicmd.Action, error) {
	t, err := readTool(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	return actionOf(id, status, t), nil
}

// updatable are the keys of a workflow-tool PUT that update sends. status
// is not one of them: checkKeys refuses it (only publish makes a tool
// ACTIVE, PG-WP3-9).
var updatable = []string{"name", "description", "entityId", "draftArazzo", "graphState", "sourceAuth"}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts         aicmd.ConfirmOpts
		file, arazzo string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a workflow tool",
		Long: "Update a workflow tool: only the file's keys that change the tool (name, description, entityId, " +
			"draftArazzo, graphState, sourceAuth) are sent, and the server keeps the others; --arazzo-file replaces " +
			"draftArazzo. A file that changes nothing sends no request, so a get, edited and sent back, sends only " +
			"the edit. A changed masked value is refused, and so are status (publish sets it), a blank name, an " +
			"empty draftArazzo, and a sourceAuth whose sourceRef the document does not name or whose auth profile " +
			"does not exist (exit 2). An entityId is stored as workflow-tool.<lower-case slug>. A name or entityId " +
			"another workflow tool holds is refused before any write (exit 6). " +
			"A rename keeps the entityId (and the catalog tool's name). A published tool keeps serving the published " +
			"version: publish it again to change the catalog tool.",
		Example: "  gctl ai workflow-tool update " + exampleID + " --arazzo-file onboard.arazzo.yaml --dry-run -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if err := checkID(id); err != nil {
				return err
			}

			patch, err := updatePatch(file, arazzo)
			if err != nil {
				return err
			}

			if len(patch) == 0 {
				return clierr.Usage("pass -f and/or --arazzo-file")
			}

			if err = checkKeys(patch, false); err != nil {
				return err
			}

			data, err := f.AI().GetWorkflowTool(id)
			if err != nil {
				return err
			}

			cur := mcpcli.Object(data)

			body, want, present, err := patchBody(cur, patch)
			if err != nil {
				return err
			}

			if !present {
				return clierr.Usage("the file sets none of the updatable keys %v", updatable)
			}

			if err = mcpcli.RefuseMaskedMerge(body, "the key"); err != nil {
				return err
			}

			notes, err := updateChecks(f, id, cur, body, want)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Unchanged: len(body) == 0, Notes: notes,
				Items: []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("workflow-tools", id), Kind: "WorkflowTool", ID: id,
					BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(body)}}}

			return w.Run(func() (aicmd.Action, error) { return applyUpdate(f, id, body, want) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Patch document (JSON or YAML)")
	cmd.Flags().StringVar(&arazzo, "arazzo-file", "", "Replace draftArazzo with this Arazzo document")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// updateChecks runs the pre-write checks of an update that changes
// something (a rename clash, the sourceAuth against the draft it will be
// published with) and returns the plan notes.
func updateChecks(f *factory.Factory, id string, cur, body, want map[string]any) ([]string, error) {
	if len(body) == 0 {
		return nil, nil
	}

	if err := refuseRenameClash(f, id, cur, want); err != nil {
		return nil, err
	}

	notes := updateNotes(cur, body, want)

	sa, saSent := body["sourceAuth"]
	draft, draftSent := body["draftArazzo"].(string)

	if !saSent && !draftSent {
		return notes, nil
	}

	if !saSent {
		// Only the draft changes: the stored sourceAuth must still name its
		// sources (its auth profiles are not read again).
		list, _ := cur["sourceAuth"].([]any)
		if len(list) == 0 {
			return notes, nil
		}

		sa = list
	}

	if !draftSent {
		draft = mcpcli.Str(cur, "draftArazzo")
	}

	more, err := checkSourceAuth(f, sa, draft, saSent)
	if err != nil {
		return nil, err
	}

	return append(notes, more...), nil
}

// refuseRenameClash refuses a new name or entityId another tool holds (AIM
// would store it: two tools with one name serve two catalog tools with one
// name, which a studio refuses).
func refuseRenameClash(f *factory.Factory, id string, cur, body map[string]any) error {
	name, entityID := "", ""

	if v, ok := body["name"].(string); ok && mcpcli.Changed(cur["name"], v) {
		name = v
	}

	if v, ok := body["entityId"].(string); ok && mcpcli.Changed(cur["entityId"], v) {
		entityID = v
	}

	if name == "" && entityID == "" {
		return nil
	}

	return refuseClash(f, id, name, entityID)
}

// updateNotes says which keys are sent and what a change means for a
// published tool (spike WP3-COMPL-18).
func updateNotes(cur, body, want map[string]any) []string {
	keys := make([]string, 0, len(body))
	for _, k := range updatable {
		if _, ok := body[k]; ok {
			keys = append(keys, k)
		}
	}

	notes := []string{"sends only " + strings.Join(keys, ", ") + "; the other keys are kept"}

	if v, ok := body["name"]; ok && mcpcli.Changed(cur["name"], v) {
		notes = append(notes, "a rename keeps the entityId "+mcpcli.Str(cur, "entityId")+" (and the catalog tool's entityId)")
	}

	pub := mcpcli.Str(cur, "publishedMcpToolId")
	if pub == "" {
		return notes
	}

	notes = append(notes, "published: the catalog tool "+pub+" keeps the published version until 'gctl ai workflow-tool publish "+
		mcpcli.Str(cur, "id")+"'")

	if v, ok := want["entityId"].(string); ok {
		notes = append(notes, "the next publish moves the catalog tool to "+catalogEntity(v))
	}

	return notes
}

// applyUpdate sends the changed keys and requires the tool to show want.
func applyUpdate(f *factory.Factory, id string, body, want map[string]any) (aicmd.Action, error) {
	if _, err := f.AI().UpdateWorkflowTool(id, body); err != nil {
		return aicmd.Action{}, err
	}

	t, err := readTool(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if err = readBackKeys(t, want); err != nil {
		return aicmd.Action{}, err
	}

	return actionOf(id, "updated", t), nil
}

// Validation is the `workflow-tool validate` document.
type Validation struct {
	Issues json.RawMessage `json:"issues"`
	Valid  bool            `json:"valid"`
}

func newValidateCmd(f *factory.Factory) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate a workflow tool",
		Long: "Validate an Arazzo document on the server (nothing is stored). It prints {valid, issues} and exits 10 " +
			"when the document is not valid. In gctl-ro this POST is refused (exit 4) until its non-persistence " +
			"evidence is reviewed for the read-only allow-list.",
		Example: `  gctl ai workflow-tool validate -f onboard.arazzo.yaml -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			draft, err := readArazzo(file)
			if err != nil {
				return err
			}

			raw, err := f.AI().ValidateWorkflowTool(draft)
			if err != nil {
				return err
			}

			var v Validation
			if err := json.Unmarshal(raw, &v); err != nil {
				return clierr.New(clierr.CodeError, "failed to parse the server response")
			}

			if v.Issues == nil {
				v.Issues = json.RawMessage("[]")
			}

			if err := mcpcli.PrintDocument(f, v); err != nil {
				return err
			}

			if !v.Valid {
				var issues []json.RawMessage

				_ = json.Unmarshal(v.Issues, &issues)

				return clierr.Findings("the Arazzo document is not valid (%d issue(s))", len(issues))
			}

			return nil
		},
	}

	mcpcli.AddFileFlag(cmd, &file, "Arazzo document (YAML or JSON)")
	cmdmeta.MarkRead(cmd)
	// POST workflow-tools/validate is off the gctl-ro allow-list (WP8R1-F4).
	cmdmeta.ExcludeFromRO(cmd)
	cmd.Long += " Not in gctl-ro: it reads with a POST that the read-only guard does not admit."
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newPublishCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "publish <id>",
		Short: "Publish a workflow tool",
		Long: "Publish a workflow tool: the server checks the Arazzo document and mints (or, for a published tool, " +
			"refreshes) the catalog tool mcp-tool.<entityId suffix>, which any studio can then serve. It grants a new " +
			"capability, so it is marked security-relevant. Studios that serve it and must be saved again are " +
			"listed: a studio keeps the sourceAuth credential it copied when it was last saved until it is saved again. " +
			"Every run publishes again (the server answers 200 and refreshes the catalog tool), so it is not " +
			"idempotent. An Arazzo document the server finds invalid is exit 7: check it with 'workflow-tool validate'.",
		Example: "  gctl ai workflow-tool publish " + exampleID + " --dry-run -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if err := checkID(id); err != nil {
				return err
			}

			data, err := f.AI().GetWorkflowTool(id)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Notes: publishNotes(mcpcli.Object(data)),
				Items: []aicmd.PlanItem{{Action: "publish", Method: "POST", Path: aim("workflow-tools", id, "publish"), Kind: "WorkflowTool", ID: id,
					BeforeDigest: aicmd.BeforeDigest(data)}}}

			return w.Run(func() (aicmd.Action, error) { return applyPublish(f, id) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// publishNotes names the catalog tool a publish mints or refreshes.
func publishNotes(t map[string]any) []string {
	notes := []string{"status now: " + mcpcli.Str(t, "status")}

	if usesAuthProfile(t["sourceAuth"]) {
		// Spike WP3-R2S5-1: a studio copies the credential when it is
		// saved; neither a rotation nor a republish reaches it.
		notes = append(notes, "sourceAuth: a studio that serves the tool keeps the credential it copied when it was last saved, "+
			"until it is saved again")
	}

	if pub := mcpcli.Str(t, "publishedMcpToolId"); pub != "" {
		return append(notes, "republish: refreshes the catalog tool "+pub+" (studios that serve it are listed to be saved again)")
	}

	return append(notes, "mints the catalog tool "+catalogEntity(mcpcli.Str(t, "entityId"))+": any studio can then serve it")
}

// usesAuthProfile reports a sourceAuth entry with an auth profile.
func usesAuthProfile(sa any) bool {
	list, _ := sa.([]any)
	for _, e := range list {
		if m, ok := e.(map[string]any); ok && mcpcli.Str(m, "authProfileId") != "" {
			return true
		}
	}

	return false
}

// applyPublish publishes, then reads the tool and its catalog tool back.
func applyPublish(f *factory.Factory, id string) (aicmd.Action, error) {
	raw, err := f.AI().PublishWorkflowTool(id)
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == 400 {
			return aicmd.Action{}, clierr.New(clierr.CodeInvalid, "the server refused to publish the workflow tool (nothing was published)").
				WithCause(err).WithHint("check its Arazzo document with 'gctl ai workflow-tool validate -f <file>'")
		}

		return aicmd.Action{}, err
	}

	var r struct {
		MustBeResavedIn []struct {
			ID string `json:"id"`
		} `json:"mustBeResavedIn"`
		DeployedToGateway bool `json:"deployedToGateway"`
	}

	_ = json.Unmarshal(raw, &r)

	a, err := toolAction(f, id, "published")
	if err != nil {
		return a, err
	}

	pub := fmt.Sprint(a.Fields["publishedMcpToolId"])
	if pub == "" || a.Fields["workflowStatus"] != "ACTIVE" {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the tool is not ACTIVE with a publishedMcpToolId after publishing")
	}

	if _, err = f.AI().GetCatalogItem(pub); err != nil {
		if mcpcli.IsNotFound(err) {
			return aicmd.Action{}, mcpcli.ReadbackMismatch("the catalog tool %s is not in the catalog after publishing", aicmd.Cell(pub))
		}

		return aicmd.Action{}, err
	}

	studios := make([]string, 0, len(r.MustBeResavedIn))
	for _, s := range r.MustBeResavedIn {
		studios = append(studios, s.ID)
	}

	a.Fields["deployedToGateway"] = r.DeployedToGateway
	a.Fields["studiosToResave"] = len(studios)
	a.Fields["studiosToResaveIds"] = studios

	return a, nil
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a workflow tool",
		Long: "Delete a workflow tool. Its published catalog tool (mcp-tool.<entityId suffix>) is removed with it; " +
			"the plan names it. The server refuses (exit 6, nothing deleted) while a studio serves that catalog " +
			"tool: remove it from the studio first. A second delete is exit 5.",
		Example: "  gctl ai workflow-tool delete " + exampleID + " --dry-run -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if err := checkID(id); err != nil {
				return err
			}

			data, err := f.AI().GetWorkflowTool(id)
			if err != nil {
				return err
			}

			t := mcpcli.Object(data)
			notes := []string{}

			if pub := mcpcli.Str(t, "publishedMcpToolId"); pub != "" {
				notes = append(notes, fmt.Sprintf("cascade: the published catalog tool %s (%s) is removed too; a studio that serves it blocks the delete",
					pub, catalogEntity(mcpcli.Str(t, "entityId"))))
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Notes: notes,
				Items: []aicmd.PlanItem{{Action: "delete", Method: "DELETE", Path: aim("workflow-tools", id), Kind: "WorkflowTool", ID: id,
					BeforeDigest: aicmd.BeforeDigest(data)}}}

			return w.Run(func() (aicmd.Action, error) { return applyDelete(f, id, mcpcli.Str(t, "publishedMcpToolId")) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// applyDelete deletes the tool and reads back that it and its catalog tool
// are gone.
func applyDelete(f *factory.Factory, id, pub string) (aicmd.Action, error) {
	if err := f.AI().DeleteWorkflowTool(id); err != nil {
		if isConflict(err) {
			hintPub := mcpcli.HintID(pub, "<catalogToolId>")

			return aicmd.Action{}, clierr.Conflict("a studio serves this workflow tool's catalog tool; nothing was deleted").
				WithCause(err).WithHint("remove " + hintPub + " from the studio first ('gctl ai mcp-studio compose <studioId> --remove " + hintPub + "')")
		}

		return aicmd.Action{}, err
	}

	_, err := f.AI().GetWorkflowTool(id)
	if err = mcpcli.ExpectGone(err, "the workflow tool"); err != nil {
		return aicmd.Action{}, err
	}

	if pub != "" {
		_, err = f.AI().GetCatalogItem(pub)
		if err = mcpcli.ExpectGone(err, "its catalog tool"); err != nil {
			return aicmd.Action{}, err
		}
	}

	return aicmd.Action{ID: id, Status: "deleted", Fields: map[string]any{"publishedMcpToolId": pub}}, nil
}
