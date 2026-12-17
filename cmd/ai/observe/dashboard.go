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
	"errors"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// DefaultDashboardModule is the Gamma module a dashboard is created in and
// listed for (the server requires one, SB-OBS-2).
const DefaultDashboardModule = "aim"

const dashboardsPath = "{GAMMA}/observability/dashboards"

var dashboardColumns = []aicmd.Column{
	leaf.Col("id", "id"),
	leaf.Col("title", "title"),
	leaf.Col("module", "module"),
	leaf.Col("widgets", "widgets"),
	leaf.Col("version", "version"),
}

func newDashboardListCmd(f *factory.Factory) *cobra.Command {
	var (
		module string
		page   aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List dashboards",
		Long: "List the custom observability dashboards, optionally of one Gamma module (--module aim). " +
			"A dashboard created without a module is listed only when no --module is given.",
		Example: `  gctl ai observe dashboard list
  gctl ai observe dashboard list --module aim -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			if module != "" {
				if err := checkModule(module); err != nil {
					return err
				}
			}

			p, err := f.AI().ListDashboards(module, leaf.PageFlags(page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, p, dashboardColumns)
		},
	}

	cmd.Flags().StringVar(&module, "module", "", "Only the dashboards of this Gamma module")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newDashboardGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show a dashboard",
		Long:    "Show one dashboard with its filters, time range and widgets.",
		Example: `  gctl ai observe dashboard get <id> -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetDashboard(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newDashboardCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts   aicmd.ConfirmOpts
		file   string
		module string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a dashboard",
		Long: "Create a dashboard from a JSON or YAML file ({title, description?, filters, timeRange, widgets}). " +
			"The client chooses the id: the file's id, else a UUID derived from the file (stable across runs). The module defaults to --module. " +
			"When the id already exists with every field of the file (title, description, filters, timeRange, widgets, module), " +
			"nothing is sent (status exists); with another value, exit 6 (use 'dashboard update'). " +
			"A key the server does not store is refused (exit 2); id, version, createdAt and updatedAt of a 'dashboard get' " +
			"output are accepted and not sent.",
		Example: `  gctl ai observe dashboard create -f dashboard.json --dry-run
  gctl ai observe dashboard create -f dashboard.yaml --module aim`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := dashboardBody(f, file, module)
			if err != nil {
				return err
			}

			id, _ := body["id"].(string)

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("create", http.MethodPost, dashboardsPath, "dashboard", id, body, nil)},
				Do: func() (aicmd.Action, error) {
					return createDashboard(f, id, body)
				},
			}

			// The client chooses the id, so a second run finds the first
			// one's dashboard: every field equal is "exists" with no POST,
			// anything else a conflict (the server answers a second POST of
			// an id with a 500, SB-OBS-2).
			existing, err := f.AI().GetDashboard(id)

			switch {
			case leaf.IsNotFound(err):
				return leaf.Run(f, m)
			case err != nil:
				return err
			}

			if err := takenDashboard(id, existing, body); err != nil {
				return err
			}

			return leaf.Exists(f, m, aicmd.Action{ID: id, Fields: leaf.Observed(existing, "title", "module", "version")})
		},
	}

	leaf.FileFlag(cmd, &file, "Dashboard file (JSON or YAML, - for stdin)")
	cmd.Flags().StringVar(&module, "module", DefaultDashboardModule, "Gamma module of the dashboard when the file names none")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

// dashboardBody reads the file and fills the defaults the server requires.
func dashboardBody(f *factory.Factory, file, module string) (map[string]any, error) {
	body, err := leaf.ReadBody(f, file)
	if err != nil {
		return nil, err
	}

	if err := leaf.RefuseUnknown(body, append([]string{"module"}, dashboardWritable...), dashboardReadOnly); err != nil {
		return nil, err
	}

	// The server sets these itself; a 'dashboard get' output may carry
	// them, they are never sent (the id is kept: the client chooses it).
	for _, k := range []string{"version", "createdAt", "updatedAt"} {
		delete(body, k)
	}

	if t, _ := body["title"].(string); t == "" {
		return nil, clierr.Usage("the dashboard file needs a title")
	}

	if m, _ := body["module"].(string); m == "" {
		body["module"] = module
	}

	if err := checkModule(body["module"]); err != nil {
		return nil, err
	}

	for k, v := range map[string]any{"filters": []any{}, "widgets": []any{}, "timeRange": map[string]any{"type": "relative", "period": "24h"}} {
		if _, ok := body[k]; !ok {
			body[k] = v
		}
	}

	if id, ok := body["id"].(string); !ok || id == "" {
		body["id"] = leaf.IDFor(body)
	}

	return body, nil
}

func createDashboard(f *factory.Factory, id string, body map[string]any) (aicmd.Action, error) {
	created, err := f.AI().CreateDashboard(body)
	if err != nil {
		return aicmd.Action{}, err
	}

	if got := leaf.IDOf(created); got != "" {
		id = got
	}

	back, err := f.AI().GetDashboard(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if diff := dashboardDiff(back, body, dashboardCreated...); len(diff) > 0 {
		return aicmd.Action{}, readBackDiffers(diff)
	}

	return aicmd.Action{ID: id, Status: "created", Fields: leaf.Observed(back, "title", "module", "version")}, nil
}

func newDashboardDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a dashboard",
		Long:  "Delete one dashboard. Dangerous: it needs the confirm token of its plan (--dry-run shows both).",
		Example: `  gctl ai observe dashboard delete <id> --dry-run
  gctl ai observe dashboard delete <id> --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetDashboard(id)
			if err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous,
				Items: []aicmd.PlanItem{leaf.Item("delete", http.MethodDelete, dashboardsPath+"/"+id, "dashboard", id, nil, before)},
				Do: func() (aicmd.Action, error) {
					if err := f.AI().DeleteDashboard(id); err != nil {
						return aicmd.Action{}, err
					}

					return leaf.ConfirmGone(func() ([]byte, error) { return f.AI().GetDashboard(id) }, "dashboard", id)
				},
			})
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}

// dashboardWritable are the fields a dashboard PUT replaces (SB-OBS-2: the
// PUT is a full replace, a field left out is cleared; title is required).
var dashboardWritable = []string{"title", "description", "filters", "timeRange", "widgets"}

// dashboardReadOnly are the fields of the GET shape a patch may repeat; they
// are never sent (the server ignores a module change, SB-OBS-2).
var dashboardReadOnly = []string{"id", "module", "version", "createdAt", "updatedAt"}

func newDashboardUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a dashboard",
		Long: "Update a dashboard: the file's fields (title, description, filters, timeRange, widgets) replace the " +
			"current ones (GET, merge, PUT). The PUT carries the version read (If-Match), so a dashboard changed in " +
			"between is a conflict (exit 6) instead of being overwritten. The module cannot change. Nothing is sent " +
			"when the merge changes nothing.",
		Example: `  gctl ai observe dashboard update <id> -f patch.json --dry-run
  gctl ai observe dashboard update <id> -f patch.yaml -o json`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			return runDashboardUpdate(f, c, args[0], file, opts)
		},
	}

	leaf.FileFlag(cmd, &file, "Fields to change (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.Idempotent(cmd, true)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

func runDashboardUpdate(f *factory.Factory, c *cobra.Command, id, file string, opts aicmd.ConfirmOpts) error {
	if err := client.ValidateID(id); err != nil {
		return clierr.Usage("invalid dashboard id: %s", clierr.Sanitize(err.Error()))
	}

	patch, err := leaf.ReadBody(f, file)
	if err != nil {
		return err
	}

	if err = leaf.RefuseUnknown(patch, dashboardWritable, dashboardReadOnly); err != nil {
		return err
	}

	before, err := f.AI().GetDashboard(id)
	if err != nil {
		return err
	}

	all := leaf.Observed(before, append(append([]string{}, dashboardWritable...), dashboardReadOnly...)...)

	if m, sent := patch["module"]; sent && !leaf.Same(m, all["module"]) {
		return clierr.Usage("the module of a dashboard cannot change").
			WithHint("create a dashboard in the other module instead")
	}

	version, ok := dashboardVersion(all["version"])
	if !ok {
		return clierr.Conflict("the dashboard %s has no version to update against", clierr.Sanitize(id)).
			WithHint("re-read the dashboard; the server must report its version")
	}

	current := leaf.Pick(all, dashboardWritable...)
	desired := leaf.Merge(current, leaf.Pick(patch, dashboardWritable...))

	if t, _ := desired["title"].(string); t == "" {
		return clierr.Usage("a dashboard needs a title")
	}

	item := leaf.Item("update", http.MethodPut, dashboardsPath+"/"+id, "dashboard", id, desired, before)
	item.Description = "If-Match version " + strconv.Itoa(version)

	m := leaf.Mutation{
		Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: desired,
		Items: []aicmd.PlanItem{item},
		Do: func() (aicmd.Action, error) {
			if _, err := f.AI().UpdateDashboard(id, desired, version); err != nil {
				return aicmd.Action{}, staleDashboard(err, id)
			}

			back, err := f.AI().GetDashboard(id)
			if err != nil {
				return aicmd.Action{}, err
			}

			if diff := dashboardDiff(back, desired, dashboardWritable...); len(diff) > 0 {
				return aicmd.Action{}, readBackDiffers(diff)
			}

			return aicmd.Action{ID: id, Status: "updated", Fields: leaf.Observed(back, "title", "module", "version")}, nil
		},
	}

	if len(dashboardDiff(before, desired, dashboardWritable...)) == 0 {
		return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: leaf.Pick(all, "title", "module", "version")})
	}

	return leaf.Run(f, m)
}

// dashboardVersion reads the version of a GET (a JSON number).
func dashboardVersion(v any) (int, bool) {
	var s string

	switch n := v.(type) {
	case json.Number:
		s = n.String()
	case float64:
		s = strconv.FormatFloat(n, 'f', -1, 64)
	default:
		return 0, false
	}

	version, err := strconv.Atoi(s)
	if err != nil || version < 0 {
		return 0, false
	}

	return version, true
}

// staleDashboard maps the server's 412 (the dashboard changed after the
// GET) to a conflict, exit 6; the PUT changed nothing.
func staleDashboard(err error, id string) error {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusPreconditionFailed {
		return clierr.Conflict("the dashboard %s changed after it was read; nothing was updated", clierr.Sanitize(id)).
			WithHint("re-run the command: it reads the current version again")
	}

	return err
}
