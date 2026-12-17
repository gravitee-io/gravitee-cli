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

// Package authprofile holds `gctl ai auth-profile` (wp4-llm): the AIM
// credentials vault. A secret enters only through stdin (--secret-stdin) or
// a -f file and is never printed: no GET returns it (SB-LLM-4).
package authprofile

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// NewAuthProfileCmd builds the group.
func NewAuthProfileCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("auth-profile", "Manage LLM provider auth profiles (stored credentials)", "auth-profiles")
	aicmd.ROHelp(cmd, "Browse LLM provider auth profiles", "")

	cmd.AddCommand(
		newListCmd(f), newGetCmd(f), newUsagesCmd(f),
		newCreateCmd(f), newUpdateCmd(f), newRotateCmd(f), newTestCmd(f), newDeleteCmd(f),
	)

	return cmd
}

// Path is the display path of an auth profile in plans.
func Path(id string) string {
	return "{AIM}/auth-profiles/" + id
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.PageOpts

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List auth profiles (never their secrets)",
		Example: `  gctl ai auth-profile list -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return kit.List(f, opts, f.AI().ListAuthProfiles, []aicmd.Column{
				kit.Col("name", "name"), kit.Col("strategy", "strategy"), kit.Col("service", "serviceId"),
				kit.Col("rotated", "credentialsRotatedAt"), kit.Col("id", "id"),
			})
		},
	}

	aicmd.AddPageFlags(cmd, &opts)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show an auth profile (the secret is never returned; redacted anyway)",
		Example: `  gctl ai auth-profile get 6a1f2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b`,
		Args:    kit.UUIDArgs("auth profile id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetAuthProfile(args[0])
			if err != nil {
				return err
			}

			return kit.PrintDoc(f, raw)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newUsagesCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "usages <id>",
		Short:   "List what uses an auth profile, and the studios a change forces a re-save of",
		Example: `  gctl ai auth-profile usages 6a1f2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b -o json`,
		Args:    kit.UUIDArgs("auth profile id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().AuthProfileUsages(args[0])
			if err != nil {
				return err
			}

			return kit.PrintDoc(f, raw)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// Credentials builds the credentials body of a strategy from one secret.
// BEARER and API_KEY take one secret; the others need -f.
func Credentials(strategy, headerName, secret string) (map[string]any, error) {
	switch strategy {
	case "BEARER":
		return map[string]any{"type": "bearer", "token": secret}, nil
	case "API_KEY":
		if headerName == "" {
			return nil, clierr.Usage("an API_KEY credential needs a header name (--header-name)")
		}

		return map[string]any{"type": "api-key", "headerName": headerName, "value": secret}, nil
	default:
		return nil, clierr.Unsupported("a %s credential has more than one secret part", clierr.Sanitize(strategy)).
			WithHint("use -f with the full credentials object")
	}
}

// GetObject reads one auth profile as an object with its raw bytes.
func GetObject(f *factory.Factory, id string) (map[string]any, []byte, error) {
	raw, err := f.AI().GetAuthProfile(id)
	if err != nil {
		return nil, nil, err
	}

	p, err := kit.Object(raw)

	return p, raw, err
}

func observed(p map[string]any) map[string]any {
	return map[string]any{
		"name": p["name"], "strategy": p["strategy"], "serviceId": p["serviceId"],
		"credentialsRotatedAt": p["credentialsRotatedAt"], "origin": p["origin"],
	}
}
