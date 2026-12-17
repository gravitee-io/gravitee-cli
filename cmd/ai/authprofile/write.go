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

package authprofile

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

type createFlags struct {
	file, name, strategy, headerName, service string
	secretStdin                               bool
	confirm                                   aicmd.ConfirmOpts
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var fl createFlags

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an auth profile (the secret is read from stdin)",
		Long: "Create an auth profile. The name must be free: every auth profile is listed first (the server " +
			"has no name filter), and a taken name stops with exit 6 before the POST, so a second run stores " +
			"no second copy of the secret.",
		Example: `  printf '%s' "$KEY" | gctl ai auth-profile create --name team-openai --strategy API_KEY --header-name Authorization --secret-stdin
  gctl ai auth-profile create -f profile.json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body, err := createBody(f, cmd, &fl)
			if err != nil {
				return err
			}

			name := kit.Str(body, "name")
			plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)
			plan.Note("the name must be free: every auth profile is listed first (GET {AIM}/auth-profiles, all pages)")
			plan.Add(kit.Mutation("create", "POST", "{AIM}/auth-profiles", "AuthProfile", name, "store the credential", body))

			return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
				if err := nameFree(f, name); err != nil {
					return kit.Outcome{}, err
				}

				raw, err := f.AI().CreateAuthProfile(body)
				if err != nil {
					return kit.Outcome{}, err
				}

				c, err := kit.Object(raw)
				if err != nil {
					return kit.Outcome{}, err
				}

				return readBack(f, kit.Str(c, "id"), "created")
			})
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "CreateAuthProfileRequest body (JSON or YAML; - for stdin)")
	cmd.Flags().StringVar(&fl.name, "name", "", "Profile name")
	cmd.Flags().StringVar(&fl.strategy, "strategy", "", "Credential strategy")
	cmd.Flags().StringVar(&fl.headerName, "header-name", "", "Header the API key is sent in (API_KEY)")
	cmd.Flags().StringVar(&fl.service, "service", "", "Service id the credential is for (see 'provider services')")
	cmd.Flags().BoolVar(&fl.secretStdin, "secret-stdin", false, "Read the secret from stdin")
	cmdmeta.FlagEnum(cmd, "strategy", "BEARER", "API_KEY")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// nameFree lists every auth profile (the server has no name filter and no
// _verify route, and stores a second profile under a taken name) and refuses
// a name one of them already has, or a list too long to prove it free.
func nameFree(f *factory.Factory, name string) error {
	page, err := f.AI().ListAuthProfiles(gamma.ListOpts{All: true})
	if err != nil {
		return err
	}

	for _, it := range page.Items {
		p, err := kit.Object(it)
		if err != nil {
			return err
		}

		if kit.Str(p, "name") == name {
			return clierr.Conflict("an auth profile named %q already exists", clierr.Sanitize(name)).
				WithDetails(map[string]any{"id": kit.Str(p, "id")}).
				WithHint("pick another --name, or rotate the existing profile's secret with 'gctl ai auth-profile rotate'")
		}
	}

	if page.Truncated {
		return clierr.Conflict("cannot prove the name %q is free: the auth profile list was truncated", clierr.Sanitize(name))
	}

	return nil
}

func createBody(f *factory.Factory, cmd *cobra.Command, fl *createFlags) (map[string]any, error) {
	if fl.file != "" {
		if cmd.Flags().Changed("name") || fl.secretStdin || fl.strategy != "" {
			return nil, clierr.Usage("-f cannot be combined with --name, --strategy or --secret-stdin")
		}

		v, err := kit.ReadBody(f, fl.file)
		if err != nil {
			return nil, err
		}

		m, ok := v.(map[string]any)
		if !ok || kit.Str(m, "name") == "" {
			return nil, clierr.Usage("the body must be a CreateAuthProfileRequest object with a name")
		}

		return m, nil
	}

	if fl.name == "" || fl.strategy == "" || !fl.secretStdin {
		return nil, clierr.Usage("--name, --strategy and --secret-stdin are required (or -f <file>)")
	}

	if fl.strategy != "BEARER" && fl.strategy != "API_KEY" {
		return nil, clierr.Usage("--strategy must be BEARER or API_KEY (use -f for other strategies)")
	}

	if fl.strategy == "API_KEY" && fl.headerName == "" {
		return nil, clierr.Usage("--header-name is required for API_KEY")
	}

	secret, err := kit.ReadSecret(f, "--secret-stdin")
	if err != nil {
		return nil, err
	}

	creds, err := Credentials(fl.strategy, fl.headerName, secret)
	if err != nil {
		return nil, err
	}

	body := map[string]any{"name": fl.name, "strategy": fl.strategy, "credentials": creds}
	if fl.service != "" {
		body["serviceId"] = fl.service
	}

	return body, nil
}

func readBack(f *factory.Factory, id, status string) (kit.Outcome, error) {
	if id == "" {
		return kit.Outcome{}, clierr.Invalid("the server answered without an auth profile id")
	}

	p, _, err := GetObject(f, id)
	if err != nil {
		return kit.Outcome{}, err
	}

	return kit.Outcome{ID: id, Status: status, Fields: observed(p)}, nil
}

type updateFlags struct {
	file    string
	confirm aicmd.ConfirmOpts
}

// updatable are the non-secret fields update may send (UpdateAuthProfileRequest).
var updatable = []string{"name", "expiresAt", "clearExpiresAt", "serviceId", "owner", "ownerReference", "clearOwner"}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var fl updateFlags

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update the non-secret fields of an auth profile (use rotate for the secret)",
		Long: "Update an auth profile's name, expiry, service or owner from -f. A body with credentials is refused " +
			"(that is 'rotate'). Fields already equal to the stored ones make no PUT.",
		Example: `  gctl ai auth-profile update 6a1f2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b -f rename.json`,
		Args:    kit.UUIDArgs("auth profile id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "UpdateAuthProfileRequest body without credentials (JSON or YAML)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runUpdate(f *factory.Factory, cmd *cobra.Command, id string, fl *updateFlags) error {
	v, err := kit.ReadBody(f, fl.file)
	if err != nil {
		return err
	}

	body, ok := v.(map[string]any)
	if !ok {
		return clierr.Usage("the body must be an UpdateAuthProfileRequest object")
	}

	if _, has := body["credentials"]; has {
		return clierr.Usage("the body carries credentials: rotate the secret with 'gctl ai auth-profile rotate'")
	}

	for k := range body {
		if !contains(updatable, k) {
			return clierr.Usage("unknown field %q (allowed: name, expiresAt, clearExpiresAt, serviceId, owner, ownerReference, clearOwner)", clierr.Sanitize(k))
		}
	}

	p, before, err := GetObject(f, id)
	if err != nil {
		return err
	}

	plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)
	if unchanged(p, body) {
		return kit.Unchanged(f, fl.confirm, plan, id, observed(p))
	}

	plan.Add(kit.Before(kit.Mutation("update", "PUT", Path(id), "AuthProfile", id, "update the non-secret fields", body), before))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if _, err := f.AI().UpdateAuthProfile(id, body); err != nil {
			return kit.Outcome{}, err
		}

		out, err := readBack(f, id, "updated")
		if err == nil && body["name"] != nil && out.Fields["name"] != body["name"] {
			return kit.Outcome{}, kit.ReadBackMismatch("name")
		}

		return out, err
	})
}

// unchanged reports whether every plain field of body already has its value
// (the clear flags and owner references always count as a change).
func unchanged(p, body map[string]any) bool {
	for k, v := range body {
		switch k {
		case "name", "expiresAt", "serviceId":
			if !kit.Equal(p[k], v) {
				return false
			}
		case "owner":
			o, _ := p["owner"].(map[string]any)
			if kit.Str(o, "id") != v {
				return false
			}
		default:
			return false
		}
	}

	return true
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}
