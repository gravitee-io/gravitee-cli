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

package application

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// namePageSize is the page size of the by-name lookup.
const namePageSize = 100

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		name, description string
		confirm           aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create --name <name>",
		Short: "Create a simple application to subscribe to AI proxies",
		Long: "Create a simple application (no client configuration) that can subscribe to LLM, MCP and A2A " +
			"proxies. The name is the key: when an active application with this exact name exists, nothing is " +
			"sent and its id is printed (status unchanged); a different --description for it is a conflict " +
			"(exit 6). The description defaults to the name. For an OAuth, mTLS or other client configuration " +
			"use 'gctl apim application create -f <file>'. Subscribe the application with " +
			"'gctl ai subscription create --api <apiId> --plan <planId> --application <id>'.",
		Example: "  gctl ai application create --name team-assistant --description team-assistant --dry-run -o json\n" +
			"  gctl ai application create --name team-assistant -o id",
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCreate(f, cmd, name, description, cmd.Flags().Changed("description"), confirm)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Application name (required; the key for idempotence)")
	cmd.Flags().StringVar(&description, "description", "", "Application description (default: the name)")
	aiop.AddFlags(cmd, &confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierWrite)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)
	cmdmeta.UntrustedOutputFields(cmd, "name", "description")

	return cmd
}

func runCreate(f *factory.Factory, cmd *cobra.Command, name, description string, descGiven bool,
	confirm aicmd.ConfirmOpts) error {
	name = strings.TrimSpace(name)
	if err := aiop.RequireFlag("name", name); err != nil {
		return err
	}

	if descGiven && strings.TrimSpace(description) == "" {
		return clierr.Usage("--description is empty: leave it out to use the name")
	}

	if !descGiven {
		description = name
	}

	existing, err := findByName(f, name)
	if err != nil {
		return err
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}

	if existing != nil {
		if descGiven && aiop.Str(existing, "description") != description {
			return clierr.Conflict("an application named %q exists with another description", clierr.Sanitize(name)).
				WithHint("change it with 'gctl apim application update', or pick another --name")
		}

		w.Unchanged = aicmd.Action{ID: aiop.Str(existing, "id"), Status: "unchanged", Fields: appFields(existing)}

		return w.Run(nil)
	}

	body := map[string]any{"name": name, "description": description}
	w.Items = []aicmd.PlanItem{{
		Action: "create", Method: http.MethodPost, Path: "{V1}/applications", Kind: "Application",
		Name: name, Description: "create the application " + name, BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		raw, err := json.Marshal(body)
		if err != nil {
			return aicmd.Action{}, err
		}

		out, err := f.APIM().CreateApplication(raw)
		if err != nil {
			return aicmd.Action{}, err
		}

		var created map[string]any
		if err := json.Unmarshal(out, &created); err != nil {
			return aicmd.Action{}, clierr.Invalid("the created application is not a JSON object")
		}

		if got := aiop.Str(created, "name"); got != name {
			return aicmd.Action{}, aiop.Mismatch("the application name", name, got)
		}

		return aicmd.Action{ID: aiop.Str(created, "id"), Status: "created", Fields: appFields(created)}, nil
	})
}

// findByName returns the active application with exactly this name, nil
// when there is none. Two or more with the name is a conflict: gctl cannot
// tell which one is meant.
func findByName(f *factory.Factory, name string) (map[string]any, error) {
	var found []map[string]any

	for page := 1; ; page++ {
		resp, err := f.APIM().ListApplications(apim.ListApplicationsParams{
			Query: name, Status: "ACTIVE", Page: page, PerPage: namePageSize,
		})
		if err != nil {
			return nil, err
		}

		for _, raw := range resp.Data {
			var app map[string]any
			if json.Unmarshal(raw, &app) == nil && aiop.Str(app, "name") == name {
				found = append(found, app)
			}
		}

		if len(resp.Data) < namePageSize || page >= resp.Pagination.PageCount {
			break
		}
	}

	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	default:
		return nil, clierr.Conflict("%d active applications are named %q: gctl cannot tell which one is meant",
			len(found), clierr.Sanitize(name)).
			WithHint("list them with 'gctl apim application list --query <name>' and use an id")
	}
}

func appFields(app map[string]any) map[string]any {
	return map[string]any{"name": aiop.Str(app, "name"), "description": aiop.Str(app, "description")}
}
