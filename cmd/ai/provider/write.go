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

package provider

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// Path is the display path of a provider in plans (never a secret).
func Path(id string) string {
	return "{AIM}/providers/" + id
}

type createFlags struct {
	file, name, slug, typ, target, authProfile, visibility, headersFile, anthropicVersion string
	models                                                                                []string
	confirm                                                                               aicmd.ConfirmOpts
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var fl createFlags

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an LLM provider",
		Long: "Create an LLM provider. With --model the models are declared and the server makes no outbound call; " +
			"without it the server lists the service's models, which is also its connection test. A custom provider " +
			"(a URL no catalogue service matches) may have no credential. Header values come only from --headers-file.",
		Example: `  gctl ai provider create --name internal-llm --slug internal-llm --target-uri https://llm.example.com/v1 --model m1
  gctl ai provider create -f provider.json --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCreate(f, cmd, &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "CreateProviderRequest body (JSON or YAML; - for stdin)")
	cmd.Flags().StringVar(&fl.name, "name", "", "Provider name")
	cmd.Flags().StringVar(&fl.slug, "slug", "", "Routing namespace (lowercase, dashes); defaults to the name")
	cmd.Flags().StringVar(&fl.typ, "type", "openai-compatible", "Connection type")
	cmd.Flags().StringVar(&fl.target, "target-uri", "", "Base URL of the service")
	cmd.Flags().StringVar(&fl.authProfile, "auth-profile", "", "Auth profile (credential) id")
	cmd.Flags().StringVar(&fl.visibility, "visibility", "RESTRICTED", "Who may use the provider")
	cmd.Flags().StringVar(&fl.headersFile, "headers-file", "", "JSON/YAML map of custom header names to values (values are secrets)")
	cmd.Flags().StringVar(&fl.anthropicVersion, "anthropic-version", "2023-06-01", "anthropic-version pinned on an anthropic connection")
	cmd.Flags().StringArrayVar(&fl.models, "model", nil, "Declare a model by name (repeatable); none: the server discovers them")
	cmdmeta.FlagEnum(cmd, "type", "openai-compatible", "anthropic", "gemini")
	cmdmeta.FlagEnum(cmd, "visibility", "RESTRICTED", "EVERYONE")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runCreate(f *factory.Factory, cmd *cobra.Command, fl *createFlags) error {
	body, err := createBody(f, cmd, fl)
	if err != nil {
		return err
	}

	slug := kit.Str(body, "slug")
	plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)
	plan.Add(kit.Mutation("verify", "POST", "{AIM}/providers/_verify/slug", "Provider", slug, "slug must be free (persists nothing)", nil))
	plan.Add(kit.Mutation("create", "POST", "{AIM}/providers", "Provider", slug, "create the provider", body))

	if _, ok := body["models"]; !ok {
		plan.Note("no models declared: the server lists the service's models (an outbound call)")
	}

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		raw, err := f.AI().VerifyProviderSlug(map[string]any{"slug": slug})
		if err != nil {
			return kit.Outcome{}, err
		}

		if v, perr := kit.Object(raw); perr != nil || v["available"] != true {
			return kit.Outcome{}, clierr.Conflict("the provider slug %q is already taken", clierr.Sanitize(slug)).
				WithHint("pick another --slug, or update the existing provider")
		}

		created, err := f.AI().CreateProvider(body)
		if err != nil {
			return kit.Outcome{}, err
		}

		c, err := kit.Object(created)
		if err != nil {
			return kit.Outcome{}, err
		}

		return readBack(f, kit.Str(c, "id"), "created")
	})
}

func createBody(f *factory.Factory, cmd *cobra.Command, fl *createFlags) (map[string]any, error) {
	if fl.file != "" {
		if anyChanged(cmd, "name", "slug", "type", "target-uri", "auth-profile", "visibility", "headers-file", "model") {
			return nil, clierr.Usage("-f cannot be combined with the field flags")
		}

		v, err := kit.ReadBody(f, fl.file)
		if err != nil {
			return nil, err
		}

		m, ok := v.(map[string]any)
		if !ok || kit.Str(m, "slug") == "" {
			return nil, clierr.Usage("the body must be a CreateProviderRequest object with a slug")
		}

		return m, nil
	}

	return flagBody(f, fl)
}

// flagBody builds a CreateProviderRequest from the field flags.
func flagBody(f *factory.Factory, fl *createFlags) (map[string]any, error) {
	if fl.name == "" || fl.target == "" {
		return nil, clierr.Usage("--name and --target-uri are required (or -f <file>)")
	}

	if fl.slug == "" {
		fl.slug = fl.name
	}

	conn := map[string]any{"type": fl.typ, "targetUri": fl.target}
	if fl.typ == "anthropic" {
		conn["anthropicVersion"] = fl.anthropicVersion
	}

	if fl.headersFile != "" {
		h, err := kit.ReadBody(f, fl.headersFile)
		if err != nil {
			return nil, err
		}

		hm, ok := h.(map[string]any)
		if !ok {
			return nil, clierr.Usage("--headers-file must hold a map of header names to values")
		}

		kit.RegisterAll(hm)
		conn["headers"] = hm
	}

	body := map[string]any{"name": fl.name, "slug": fl.slug, "visibility": fl.visibility, "connection": conn}

	if fl.authProfile != "" {
		body["authProfileId"] = fl.authProfile
	}

	if len(fl.models) > 0 {
		models := make([]any, 0, len(fl.models))
		for _, m := range fl.models {
			models = append(models, map[string]any{"name": m, "taskType": "CHAT"})
		}

		body["models"] = models
	}

	return body, nil
}

func anyChanged(cmd *cobra.Command, names ...string) bool {
	for _, n := range names {
		if fl := cmd.Flags().Lookup(n); fl != nil && fl.Changed {
			return true
		}
	}

	return false
}

// readBack reads the provider after a write and reports its observed state.
func readBack(f *factory.Factory, id, status string) (kit.Outcome, error) {
	if id == "" {
		return kit.Outcome{}, clierr.Invalid("the server answered without a provider id")
	}

	raw, err := f.AI().GetProvider(id)
	if err != nil {
		return kit.Outcome{}, err
	}

	p, err := kit.Object(raw)
	if err != nil {
		return kit.Outcome{}, err
	}

	return kit.Outcome{ID: id, Status: status, Fields: observed(p)}, nil
}

func observed(p map[string]any) map[string]any {
	fields := map[string]any{
		"name": p["name"], "slug": p["slug"], "visibility": p["visibility"], "models": ModelNames(p),
	}

	if c, ok := p["connection"].(map[string]any); ok {
		fields["type"] = c["type"]
		fields["targetUri"] = c["targetUri"]
	}

	if v, ok := p["authProfileId"]; ok {
		fields["authProfileId"] = v
	}

	return fields
}

// GetObject reads one provider as an object, with its raw bytes for the
// plan digest.
func GetObject(f *factory.Factory, id string) (map[string]any, []byte, error) {
	raw, err := f.AI().GetProvider(id)
	if err != nil {
		return nil, nil, err
	}

	p, err := kit.Object(raw)

	return p, raw, err
}
