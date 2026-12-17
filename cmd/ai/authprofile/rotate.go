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
)

// Rotation is a prepared secret replacement of one auth profile.
type Rotation struct {
	Credentials map[string]any
	ID          string
	RotatedAt   any
	Before      []byte
}

// PrepareRotation reads the profile and builds the credentials of its
// strategy (the API_KEY header name comes from credentialContext).
func PrepareRotation(f *factory.Factory, id, secret string) (*Rotation, error) {
	p, before, err := GetObject(f, id)
	if err != nil {
		return nil, err
	}

	ctx, _ := p["credentialContext"].(map[string]any)

	creds, err := Credentials(kit.Str(p, "strategy"), kit.Str(ctx, "headerName"), secret)
	if err != nil {
		return nil, err
	}

	return &Rotation{ID: id, Credentials: creds, Before: before, RotatedAt: p["credentialsRotatedAt"]}, nil
}

// Test tries the new secret against one provider using the profile (stores
// nothing). A refused candidate stops the rotation (exit 7) unless
// allowFailed.
func (r *Rotation) Test(f *factory.Factory, providerID string, allowFailed bool) error {
	raw, err := f.AI().TestAuthProfile(r.ID, map[string]any{"providerId": providerID, "credentials": r.Credentials})
	if err != nil {
		return err
	}

	res, err := kit.Object(raw)
	if err != nil {
		return err
	}

	if res["passed"] == true || allowFailed {
		return nil
	}

	return clierr.Invalid("the provider refused the new secret in the test (%s); nothing was changed", clierr.Sanitize(kit.Str(res, "code"))).
		WithHint("check the secret, or re-run with --allow-failed-test to store it anyway")
}

// Apply writes the new secret and requires credentialsRotatedAt to advance.
func (r *Rotation) Apply(f *factory.Factory) (kit.Outcome, error) {
	if _, err := f.AI().UpdateAuthProfile(r.ID, map[string]any{"credentials": r.Credentials}); err != nil {
		return kit.Outcome{}, err
	}

	out, err := readBack(f, r.ID, "rotated")
	if err != nil {
		return kit.Outcome{}, err
	}

	after := out.Fields["credentialsRotatedAt"]
	if after == nil || kit.Equal(after, r.RotatedAt) {
		return kit.Outcome{}, kit.ReadBackMismatch("credentialsRotatedAt did not advance")
	}

	return out, nil
}

type rotateFlags struct {
	secretStdin bool
	confirm     aicmd.ConfirmOpts
}

func newRotateCmd(f *factory.Factory) *cobra.Command {
	var fl rotateFlags

	cmd := &cobra.Command{
		Use:   "rotate <id>",
		Short: "Replace the secret of an auth profile (read from stdin)",
		Long: "Replace the secret of a BEARER or API_KEY auth profile with the value on stdin. Every provider and " +
			"workflow tool using the profile picks it up; 'usages' lists the studios that must be re-saved. The " +
			"read-back requires credentialsRotatedAt to advance.",
		Example: `  printf '%s' "$NEW" | gctl ai auth-profile rotate 6a1f2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b --secret-stdin --confirm <token>`,
		Args:    kit.UUIDArgs("auth profile id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !fl.secretStdin {
				return clierr.Usage("--secret-stdin is required: the secret is read from stdin, never from a flag")
			}

			secret, err := kit.ReadSecret(f, "--secret-stdin")
			if err != nil {
				return err
			}

			r, err := PrepareRotation(f, args[0], secret)
			if err != nil {
				return err
			}

			plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
			plan.Add(kit.Before(kit.Mutation("rotate", "PUT", Path(r.ID), "AuthProfile", r.ID, "replace the secret",
				map[string]any{"credentials": r.Credentials}), r.Before))
			plan.Note("every provider and workflow tool using this profile gets the new secret")

			return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) { return r.Apply(f) })
		},
	}

	cmd.Flags().BoolVar(&fl.secretStdin, "secret-stdin", false, "Read the new secret from stdin (required)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

type testFlags struct {
	provider    string
	secretStdin bool
	confirm     aicmd.ConfirmOpts
}

func newTestCmd(f *factory.Factory) *cobra.Command {
	var fl testFlags

	cmd := &cobra.Command{
		Use:     "test <id>",
		Short:   "Try a replacement secret against one provider without storing it (an outbound call)",
		Example: `  printf '%s' "$NEW" | gctl ai auth-profile test 6a1f2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b --provider 3f6c… --secret-stdin`,
		Args:    kit.UUIDArgs("auth profile id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !fl.secretStdin || fl.provider == "" {
				return clierr.Usage("--provider and --secret-stdin are required")
			}

			secret, err := kit.ReadSecret(f, "--secret-stdin")
			if err != nil {
				return err
			}

			r, err := PrepareRotation(f, args[0], secret)
			if err != nil {
				return err
			}

			body := map[string]any{"providerId": fl.provider, "credentials": r.Credentials}
			plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)
			plan.Add(kit.Mutation("test", "POST", Path(r.ID)+"/_test", "AuthProfile", r.ID, "test the candidate (nothing stored)", body))

			return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
				raw, err := f.AI().TestAuthProfile(r.ID, body)
				if err != nil {
					return kit.Outcome{}, err
				}

				res, err := kit.Object(raw)
				if err != nil {
					return kit.Outcome{}, err
				}

				status := "refused"
				if res["passed"] == true {
					status = "passed"
				}

				return kit.Outcome{ID: r.ID, Status: status, Fields: map[string]any{
					"providerId": res["providerId"], "passed": res["passed"], "tested": res["tested"],
					"code": res["code"], "elapsedMillis": res["elapsedMillis"],
				}}, nil
			})
		},
	}

	cmd.Flags().StringVar(&fl.provider, "provider", "", "Provider (using this profile) to test against")
	cmd.Flags().BoolVar(&fl.secretStdin, "secret-stdin", false, "Read the candidate secret from stdin")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "delete <id>",
		Short:   "Delete an auth profile (refused while anything uses it)",
		Example: `  gctl ai auth-profile delete 6a1f2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b --confirm <token>`,
		Args:    kit.UUIDArgs("auth profile id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			p, before, err := GetObject(f, id)
			if err != nil {
				return err
			}

			raw, err := f.AI().AuthProfileUsages(id)
			if err != nil {
				return err
			}

			u, err := kit.Object(raw)
			if err != nil {
				return err
			}

			if n := len(asList(u["usages"])); n > 0 {
				return clierr.Conflict("the auth profile is used by %d object(s); nothing was deleted", n).
					WithHint("see 'gctl ai auth-profile usages " + id + "', detach it first")
			}

			plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
			plan.Add(kit.Before(kit.Mutation("delete", "DELETE", Path(id), "AuthProfile", id, "delete the credential", nil), before))

			return kit.Exec(f, confirm, plan, func() (kit.Outcome, error) {
				if err := f.AI().DeleteAuthProfile(id); err != nil {
					return kit.Outcome{}, err
				}

				if _, err := f.AI().GetAuthProfile(id); !kit.IsNotFound(err) {
					return kit.Outcome{}, kit.ReadBackMismatch("the auth profile can still be read")
				}

				return kit.Outcome{ID: id, Status: "deleted", Fields: map[string]any{"name": p["name"]}}, nil
			})
		},
	}

	kit.AddWriteFlags(cmd, &confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func asList(v any) []any {
	l, _ := v.([]any)

	return l
}
