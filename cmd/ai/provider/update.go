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

type updateFlags struct {
	file, name, visibility, target, authProfile, headersFile string
	noAuthProfile                                            bool
	confirm                                                  aicmd.ConfirmOpts
}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var fl updateFlags

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an LLM provider (stored header values are kept unless --headers-file replaces them)",
		Long: "Update an LLM provider: the stored provider is read, the flags are merged in and the full body is " +
			"written back without a headers key, so stored header values are kept. A run that changes nothing makes " +
			"no PUT. The plan is dangerous (confirm token, T4) when the credential is attached, replaced or detached " +
			"(--auth-profile, --no-auth-profile, --headers-file, or the same in -f), or when the target URI changes " +
			"while a credential is attached: the stored credential then goes to the new host, which the plan names.",
		Example: `  gctl ai provider update 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f --visibility EVERYONE
  gctl ai provider update 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f -f provider.json`,
		Args: kit.UUIDArgs("provider id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "Full UpdateProviderRequest body (JSON or YAML; - for stdin)")
	cmd.Flags().StringVar(&fl.name, "name", "", "New name")
	cmd.Flags().StringVar(&fl.visibility, "visibility", "", "New visibility")
	cmd.Flags().StringVar(&fl.target, "target-uri", "", "New base URL (dangerous while a credential is attached)")
	cmd.Flags().StringVar(&fl.authProfile, "auth-profile", "", "New auth profile id (dangerous)")
	cmd.Flags().BoolVar(&fl.noAuthProfile, "no-auth-profile", false, "Detach the credential (custom providers only; dangerous)")
	cmd.Flags().StringVar(&fl.headersFile, "headers-file", "", "Replace the custom headers with this JSON/YAML map ({} removes them; dangerous)")
	cmdmeta.FlagEnum(cmd, "visibility", "RESTRICTED", "EVERYONE")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runUpdate(f *factory.Factory, cmd *cobra.Command, id string, fl *updateFlags) error {
	if fl.file != "" && anyChanged(cmd, "name", "visibility", "target-uri", "auth-profile", "no-auth-profile", "headers-file") {
		return clierr.Usage("-f cannot be combined with the field flags")
	}

	if fl.authProfile != "" && fl.noAuthProfile {
		return clierr.Usage("--auth-profile and --no-auth-profile are exclusive")
	}

	fileBody, err := updateFile(f, fl.file)
	if err != nil {
		return err
	}

	p, before, err := GetObject(f, id)
	if err != nil {
		return err
	}

	current, err := WriteBody(p)
	if err != nil {
		return err
	}

	body := fileBody
	if body == nil {
		if body, err = mergeFlags(f, current, fl); err != nil {
			return err
		}
	}

	reasons := credentialRisk(p, current, body)
	tier := cmdmeta.TierWrite

	if len(reasons) > 0 {
		tier = cmdmeta.TierDangerous
	}

	plan := kit.NewPlan(f, cmd, tier)
	for _, r := range reasons {
		plan.Note("dangerous: " + r)
	}

	if len(reasons) == 0 && targetOf(current) != targetOf(body) {
		plan.Note("security-relevant: the target URI changes to " + kit.Host(targetOf(body)) + " (no credential attached)")
	}

	if kit.Equal(current, body) {
		return kit.Unchanged(f, fl.confirm, plan, id, observed(p))
	}

	plan.Add(kit.Before(kit.Mutation("update", "PUT", Path(id), "Provider", id, "replace the provider (headers kept unless set)", body), before))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) { return applyUpdate(f, id, body) })
}

// applyUpdate PUTs the provider and requires the read-back to hold the
// request (headers, prices and registry references are not read back).
func applyUpdate(f *factory.Factory, id string, body map[string]any) (kit.Outcome, error) {
	if _, err := f.AI().UpdateProvider(id, body); err != nil {
		return kit.Outcome{}, err
	}

	out, err := readBack(f, id, "updated")
	if err != nil {
		return out, err
	}

	after, _, err := GetObject(f, id)
	if err != nil {
		return kit.Outcome{}, err
	}

	got, err := WriteBody(after)
	if err != nil || !kit.ReadBackHolds(withoutHeaders(body), got) {
		return kit.Outcome{}, kit.ReadBackMismatch("the provider read back differs from the request")
	}

	return out, nil
}

// withoutHeaders drops what a provider GET never reads back in the write
// shape: connection.headers (write-only) and each model's price and
// registry reference.
func withoutHeaders(body map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range body {
		out[k] = v
	}

	if models, ok := body["models"].([]any); ok {
		kept := make([]any, 0, len(models))

		for _, m := range models {
			if mm, ok := m.(map[string]any); ok {
				kept = append(kept, ModelRequest(mm))
			}
		}

		out["models"] = kept
	}

	if c, ok := body["connection"].(map[string]any); ok {
		conn := map[string]any{}

		for k, v := range c {
			if k != "headers" {
				conn[k] = v
			}
		}

		out["connection"] = conn
	}

	return out
}

// updateFile reads the optional -f body (nil without -f).
func updateFile(f *factory.Factory, file string) (map[string]any, error) {
	if file == "" {
		return nil, nil //nolint:nilnil // no -f
	}

	v, err := kit.ReadBody(f, file)
	if err != nil {
		return nil, err
	}

	m, ok := v.(map[string]any)
	if !ok {
		return nil, clierr.Usage("the body must be an UpdateProviderRequest object")
	}

	return m, nil
}

func mergeFlags(f *factory.Factory, current map[string]any, fl *updateFlags) (map[string]any, error) {
	body := map[string]any{}
	for k, v := range current {
		body[k] = v
	}

	conn := map[string]any{}
	stored, _ := current["connection"].(map[string]any)

	for k, v := range stored {
		conn[k] = v
	}

	set := func(m map[string]any, k, v string) {
		if v != "" {
			m[k] = v
		}
	}

	set(body, "name", fl.name)
	set(body, "visibility", fl.visibility)
	set(conn, "targetUri", fl.target)
	set(body, "authProfileId", fl.authProfile)

	if fl.noAuthProfile {
		delete(body, "authProfileId")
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

	body["connection"] = conn

	return body, nil
}

// credentialRisk is T4 for a provider write: the reasons the change moves,
// replaces or detaches a credential. stored is the provider as read (its
// connection lists the stored header names), before its write body.
func credentialRisk(stored, before, after map[string]any) []string {
	var reasons []string

	if kit.Str(before, "authProfileId") != kit.Str(after, "authProfileId") {
		reasons = append(reasons, "the credential (auth profile) is attached, replaced or detached")
	}

	if ac, _ := after["connection"].(map[string]any); ac["headers"] != nil {
		reasons = append(reasons, "the custom headers (credential values) are replaced")
	}

	sc, _ := stored["connection"].(map[string]any)
	attached := kit.Str(before, "authProfileId") != "" || kit.Str(after, "authProfileId") != "" || len(asList(sc["headerNames"])) > 0

	if attached && targetOf(before) != targetOf(after) {
		reasons = append(reasons, "the target URI changes while a credential is attached: the credential goes to "+kit.Host(targetOf(after)))
	}

	return reasons
}

func targetOf(body map[string]any) string {
	c, _ := body["connection"].(map[string]any)

	return kit.Str(c, "targetUri")
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an LLM provider and its models",
		Example: `  gctl ai provider delete 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f --dry-run -o json
  gctl ai provider delete 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f --confirm <token>`,
		Args: kit.UUIDArgs("provider id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			p, before, err := GetObject(f, id)
			if err != nil {
				return err
			}

			plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
			plan.Add(kit.Before(kit.Mutation("delete", "DELETE", Path(id), "Provider", id, "delete the provider", nil), before))
			plan.Note("the provider's models go with it: " + joinNames(ModelNames(p)))

			return kit.Exec(f, confirm, plan, func() (kit.Outcome, error) {
				if err := f.AI().DeleteProvider(id); err != nil {
					return kit.Outcome{}, err
				}

				if _, err := f.AI().GetProvider(id); !kit.IsNotFound(err) {
					return kit.Outcome{}, kit.ReadBackMismatch("the provider can still be read")
				}

				return kit.Outcome{ID: id, Status: "deleted", Fields: map[string]any{"name": p["name"], "slug": p["slug"]}}, nil
			})
		},
	}

	kit.AddWriteFlags(cmd, &confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func joinNames(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}

	out := ""

	for i, n := range names {
		if i > 0 {
			out += ", "
		}

		out += n
	}

	return out
}
