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

// Package sharedpolicygroup holds gctl apim shared-policy-group: reusable
// policy chains that a flow of a V4 API calls as one step.
package sharedpolicygroup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const groupLong = `Manage shared policy groups: an ordered chain of policies (steps) for one API
type and one flow phase, created once and called from the flows of many V4 APIs
with a "shared-policy-group-policy" step. A group runs on the gateways only once
deployed ('deploy'); changing it marks it PENDING until the next deploy.

Use one in a flow step of an API or plan, naming the group by its crossId
(shown by 'create', 'get' and 'list -o json'), NOT its id:

  {"name": "common-headers", "enabled": true, "policy": "shared-policy-group-policy",
   "configuration": {"sharedPolicyGroupId": "<group crossId>"}}

The gateway looks groups up by crossId: a step that names the id, or a group
that is not deployed, is skipped on every call with only a warning in the
gateway log. 'gctl apim api create|update' check the steps before writing: a
group named by its id exits 2 with the crossId to use, an unknown value exits 5.`

// NewSharedPolicyGroupCmdRO creates the group with its read leaves.
func NewSharedPolicyGroupCmdRO(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "shared-policy-group",
		Aliases: []string{"shared-policy-groups", "spg"},
		Short:   "Manage shared policy groups (reusable policy chains for V4 flows)",
		Long:    groupLong,
		Args:    cobra.NoArgs,
		RunE:    func(c *cobra.Command, _ []string) error { return c.Help() },
	}

	cmdutil.AddOutputFlags(cmd, f)
	cmd.AddCommand(newListCmd(f), newGetCmd(f))

	return cmd
}

// NewSharedPolicyGroupCmd creates the group with every leaf.
func NewSharedPolicyGroupCmd(f *factory.Factory) *cobra.Command {
	cmd := NewSharedPolicyGroupCmdRO(f)
	cmd.AddCommand(newCreateCmd(f), newUpdateCmd(f), newDeployCmd(f), newUndeployCmd(f), newDeleteCmd(f))

	return cmd
}

func read(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func columns() []printer.Column {
	return cmdutil.SafeColumns([]printer.Column{
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Name", Value: func(i any) string { return cmdutil.StringField(i, "name") }},
		{Name: "API Type", Value: func(i any) string { return cmdutil.StringField(i, "apiType") }},
		{Name: "Phase", Value: func(i any) string { return cmdutil.StringField(i, "phase") }},
		{Name: "State", Value: func(i any) string { return cmdutil.StringField(i, "lifecycleState") }},
		{Name: "Version", Value: func(i any) string { return cmdutil.StringField(i, "version") }},
	})
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var (
		query         string
		page, perPage int
		all           bool
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the shared policy groups of the environment",
		Example: `  gctl apim shared-policy-group list
  gctl apim shared-policy-group list --query headers --all -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.ValidatePagination(page, perPage); err != nil {
				return err
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			if all {
				items, ferr := apim.FetchAllPages(func(pg int) (*apim.PaginatedResponse, error) {
					return f.APIM().ListSharedPolicyGroups(query, pg, perPage)
				})
				if ferr != nil {
					return ferr
				}

				if f.OutputFormat != printer.FormatTable {
					return p.PrintDetail(items)
				}

				return p.PrintList(items, columns())
			}

			resp, err := f.APIM().ListSharedPolicyGroups(query, page, perPage)
			if err != nil {
				return err
			}

			if f.OutputFormat != printer.FormatTable {
				return p.PrintDetail(resp)
			}

			if err := p.PrintList(resp.Data, columns()); err != nil {
				return err
			}

			pg := resp.Pagination
			cmdutil.PrintPaginationHint(p, pg.Page, pg.PerPage, pg.PageCount, pg.TotalCount, pg.PageItemsCount, false)

			return nil
		},
	}

	cmd.Flags().StringVar(&query, "query", "", "Only groups matching this text")
	cmd.Flags().IntVar(&page, "page", 1, "Page number")
	cmd.Flags().IntVar(&perPage, "per-page", 10, "Results per page")
	cmd.Flags().BoolVar(&all, "all", false, "Fetch all pages")

	return read(cmd)
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show a shared policy group with its steps",
		Example: `  gctl apim shared-policy-group get 8a7b3c4d-1234-5678-abcd-ef0123456789 -o json`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			data, err := getGroup(f, args[0])
			if err != nil {
				return err
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			if f.OutputFormat != printer.FormatTable {
				return p.PrintDetail(data)
			}

			m, err := aiop.Decode(data)
			if err != nil {
				return err
			}

			for _, k := range []string{"name", "id", "crossId", "apiType", "phase", "lifecycleState", "version", "description", "deployedAt"} {
				if v := aiop.Str(m, k); v != "" {
					p.PrintMessage("%-16s%s", k+":", cmdutil.Safe(v))
				}
			}

			steps, _ := m["steps"].([]any)
			for i, s := range steps {
				sm, _ := s.(map[string]any)
				p.PrintMessage("step %d:         %s (%s)", i+1, cmdutil.Safe(aiop.Str(sm, "name")), cmdutil.Safe(aiop.Str(sm, "policy")))
			}

			return nil
		},
	}

	return read(cmd)
}

// getGroup reads a group; a missing one is exit 5 with a hint.
func getGroup(f *factory.Factory, id string) (json.RawMessage, error) {
	if err := client.ValidateID(id); err != nil {
		return nil, clierr.Usage("invalid id: %s", err.Error())
	}

	data, err := f.APIM().GetSharedPolicyGroup(id)
	if err != nil && clierr.Classify(err).Code == clierr.CodeNotFound {
		return nil, clierr.NotFound("shared policy group %q not found", id).
			WithHint("list them with 'gctl apim shared-policy-group list'")
	}

	return data, err
}

// findByName returns the id of the group named exactly name, "" if none.
func findByName(f *factory.Factory, name string) (string, error) {
	items, err := apim.FetchAllPages(func(pg int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListSharedPolicyGroups(name, pg, 100)
	})
	if err != nil {
		return "", err
	}

	for _, it := range items {
		m, derr := aiop.Decode(it)
		if derr == nil && aiop.Str(m, "name") == name {
			return aiop.Str(m, "id"), nil
		}
	}

	return "", nil
}

func groupPath(f *factory.Factory, segs ...string) string {
	return client.V2Path(f.Resolved.Env, strings.Join(append([]string{"shared-policy-groups"}, segs...), "/"))
}

var (
	apiTypes = []string{"PROXY", "MESSAGE", "LLM_PROXY", "MCP_PROXY", "A2A_PROXY"}
	phases   = []string{"REQUEST", "RESPONSE", "PUBLISH", "SUBSCRIBE", "INTERACT", "CONNECT"}
)

const exampleBody = `{
  "name": "common-headers",
  "description": "Adds the headers every API sends",
  "apiType": "PROXY",
  "phase": "REQUEST",
  "steps": [
    {"name": "add headers", "policy": "transform-headers", "enabled": true,
     "configuration": {"addHeaders": [{"name": "X-Gateway", "value": "gravitee"}]}}
  ]
}`

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		file, name, apiType, phase, description, steps string
		example                                        bool
		opts                                           aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create (-f <file> | --name <name> --api-type <type> --phase <phase> --steps <json>)",
		Short: "Create a shared policy group",
		Long: `Create a shared policy group from a JSON body (-f) or from flags. The group is
created UNDEPLOYED: deploy it with 'gctl apim shared-policy-group deploy <id>'.
A group named like an existing one exits 6 and sends nothing, so a re-run never
creates a second group. --steps takes a JSON array of steps ({name, policy,
enabled, configuration}); 'gctl apim plugin schema <policy>' lists a policy's
configuration. --example prints a complete body.`,
		Example: `  gctl apim shared-policy-group create --example > group.json
  gctl apim shared-policy-group create -f group.json
  gctl apim shared-policy-group create --name common-headers --api-type PROXY --phase REQUEST \
      --steps '[{"name":"add headers","policy":"transform-headers","enabled":true,"configuration":{"addHeaders":[{"name":"X-Gateway","value":"gravitee"}]}}]'`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if example {
				_, err := fmt.Fprintln(f.IOStreams.Out, exampleBody)

				return err
			}

			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			body, err := createBody(f, c, file, name, apiType, phase, description, steps)
			if err != nil {
				return err
			}

			return runCreate(f, c, body, opts)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON body file (- reads stdin)")
	cmd.Flags().StringVar(&name, "name", "", "Group name (flag form)")
	cmd.Flags().StringVar(&apiType, "api-type", "", "API type the group serves: "+strings.Join(apiTypes, ", ")+" (flag form)")
	cmd.Flags().StringVar(&phase, "phase", "", "Flow phase: "+strings.Join(phases, ", ")+" (flag form)")
	cmd.Flags().StringVar(&description, "description", "", "Description (flag form)")
	cmd.Flags().StringVar(&steps, "steps", "", "Steps as a JSON array (flag form)")
	cmd.Flags().BoolVar(&example, "example", false, "Print a complete body for -f and exit")
	cmdmeta.FlagEnum(cmd, "api-type", apiTypes...)
	cmdmeta.FlagEnum(cmd, "phase", phases...)
	aicmd.AddConfirmFlags(cmd, &opts)

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func createBody(f *factory.Factory, c *cobra.Command, file, name, apiType, phase, description, steps string) (map[string]any, error) {
	flagForm := false
	for _, n := range []string{"name", "api-type", "phase", "description", "steps"} {
		flagForm = flagForm || c.Flags().Changed(n)
	}

	if file != "" {
		if flagForm {
			return nil, clierr.Usage("-f cannot be combined with --name, --api-type, --phase, --description or --steps")
		}

		body, err := aiop.ReadObject(file, f.IOStreams.In)
		if err != nil {
			return nil, err
		}

		if aiop.Str(body, "name") == "" {
			return nil, clierr.Usage("the body needs a name")
		}

		return body, nil
	}

	if !flagForm {
		return nil, clierr.Usage("give -f <file> or --name, --api-type, --phase and --steps").
			WithHint("print a complete body with --example")
	}

	if strings.TrimSpace(name) == "" {
		return nil, clierr.Usage("--name is required")
	}

	if err := aiop.OneOf("api-type", apiType, apiTypes...); err != nil {
		return nil, err
	}

	if err := aiop.OneOf("phase", phase, phases...); err != nil {
		return nil, err
	}

	var stepList []any
	if steps != "" {
		if err := json.Unmarshal([]byte(steps), &stepList); err != nil {
			return nil, clierr.Usage("--steps must be a JSON array of steps")
		}

		aiop.RegisterSecrets(stepList)
	}

	body := map[string]any{"name": name, "apiType": apiType, "phase": phase, "steps": stepList}
	if description != "" {
		body["description"] = description
	}

	return body, nil
}

// runCreate refuses a taken name, then plans, creates and reads back.
func runCreate(f *factory.Factory, c *cobra.Command, body map[string]any, opts aicmd.ConfirmOpts) error {
	n := aiop.Str(body, "name")
	if existing, err := findByName(f, n); err != nil {
		return err
	} else if existing != "" {
		return clierr.Conflict("a shared policy group named %q already exists; nothing was created", clierr.Sanitize(n)).
			WithHint("change it with 'gctl apim shared-policy-group update <id>' (the id is in error.details.id)").
			WithDetails(map[string]any{"id": existing})
	}

	w := &aiop.Write{F: f, Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite}
	w.Items = []aicmd.PlanItem{{Action: "create", Method: http.MethodPost, Path: groupPath(f), Kind: "SharedPolicyGroup",
		Description: aiop.Str(body, "apiType") + " " + aiop.Str(body, "phase"), BodyDigest: aicmd.BodyDigest(body)}}
	w.Notes = []string{"the group is created UNDEPLOYED"}

	return w.Run(func() (aicmd.Action, error) {
		raw, _ := json.Marshal(body)

		out, err := f.APIM().CreateSharedPolicyGroup(raw)
		if err != nil {
			return aicmd.Action{}, err
		}

		m, _ := aiop.Decode(out)
		id := aiop.Str(m, "id")

		back, err := f.APIM().GetSharedPolicyGroup(id)
		if err != nil {
			return aicmd.Action{}, err
		}

		bm, _ := aiop.Decode(back)
		if aiop.Str(bm, "name") != n {
			return aicmd.Action{}, clierr.Conflict("the group read back differs from the one sent")
		}

		fields := map[string]any{"name": n, "lifecycleState": aiop.Str(bm, "lifecycleState")}
		if cross := aiop.Str(bm, "crossId"); cross != "" {
			// Flow steps name the group by crossId, not id.
			fields["crossId"] = cross
			aicmd.NewPrinter(f).Hint("Reference it in a flow step by its crossId (not its id): %s", stepSnippet)
		}

		return aicmd.Action{ID: id, Status: "created", Fields: fields}, nil
	})
}

// stepSnippet is the flow step that calls a group.
const stepSnippet = `{"policy": "` + apim.SharedPolicyGroupPolicy + `", "configuration": {"sharedPolicyGroupId": "<crossId>"}}`
