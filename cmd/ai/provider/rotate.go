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

	"gravitee.io/gctl/cmd/ai/authprofile"
	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

type testFlags struct {
	file, typ, target, authProfile, provider, anthropicVersion string
	confirm                                                    aicmd.ConfirmOpts
}

func newTestCmd(f *factory.Factory) *cobra.Command {
	var fl testFlags

	cmd := &cobra.Command{
		Use:   "test",
		Short: "Test a provider connection without saving anything (an outbound call)",
		Long: "Run the provider connection test: the server calls the service's model listing with the credential " +
			"and reports the models it found. Nothing is stored. --provider alone tests a stored provider as it is. " +
			"The plan names the host the call goes to; it is dangerous (confirm token) when a stored credential " +
			"(an auth profile) would be sent to a target other than the stored provider's.",
		Example: `  gctl ai provider test --provider 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f
  gctl ai provider test --target-uri https://llm.example.com/v1 --auth-profile 6a1f…`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runTest(f, cmd, &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "TestProviderConnectionRequest body (JSON or YAML; - for stdin)")
	cmd.Flags().StringVar(&fl.typ, "type", "openai-compatible", "Connection type")
	cmd.Flags().StringVar(&fl.target, "target-uri", "", "Base URL of the service")
	cmd.Flags().StringVar(&fl.authProfile, "auth-profile", "", "Auth profile (credential) to test with")
	cmd.Flags().StringVar(&fl.provider, "provider", "", "Stored provider the test runs against (its connection is used when no --target-uri)")
	cmd.Flags().StringVar(&fl.anthropicVersion, "anthropic-version", "2023-06-01", "anthropic-version for an anthropic connection")
	cmdmeta.FlagEnum(cmd, "type", "openai-compatible", "anthropic", "gemini")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runTest(f *factory.Factory, cmd *cobra.Command, fl *testFlags) error {
	body, err := testBody(f, cmd, fl)
	if err != nil {
		return err
	}

	reason, err := testRisk(f, body)
	if err != nil {
		return err
	}

	tier := cmdmeta.TierWrite
	if reason != "" {
		tier = cmdmeta.TierDangerous
	}

	plan := kit.NewPlan(f, cmd, tier)
	if reason != "" {
		plan.Note("dangerous: " + reason)
	}

	if c, _ := body["connection"].(map[string]any); kit.Str(c, "targetUri") != "" {
		plan.Note("outbound call to " + kit.Host(kit.Str(c, "targetUri")))
	}

	plan.Add(kit.Mutation("test", "POST", "{AIM}/providers/_test", "Provider", fl.provider,
		"connection test: an outbound call to the service, nothing stored", body))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		raw, err := f.AI().TestProvider(body)
		if err != nil {
			return kit.Outcome{}, err
		}

		r, err := kit.Object(raw)
		if err != nil {
			return kit.Outcome{}, err
		}

		names := []string{}

		for _, m := range asList(r["models"]) {
			if mm, _ := m.(map[string]any); mm != nil {
				names = append(names, kit.Str(mm, "name"))
			}
		}

		return kit.Outcome{ID: fl.provider, Status: "passed", Fields: map[string]any{
			"credentialName": r["credentialName"], "elapsedMillis": r["elapsedMillis"], "models": names,
		}}, nil
	})
}

// testRisk is T4 for a connection test: a stored credential (an auth
// profile, or a stored provider's) sent to a target other than the stored
// provider's would hand the credential to that host. Credentials the caller
// puts in a -f body are their own.
func testRisk(f *factory.Factory, body map[string]any) (string, error) {
	c, _ := body["connection"].(map[string]any)
	target := kit.Str(c, "targetUri")

	// A providerId names a stored credential too (the server may test with
	// the provider's own auth profile).
	if target == "" || (kit.Str(body, "authProfileId") == "" && kit.Str(body, "providerId") == "") {
		return "", nil
	}

	if pid := kit.Str(body, "providerId"); pid != "" {
		p, _, err := GetObject(f, pid)
		if err != nil {
			return "", err
		}

		if sc, _ := p["connection"].(map[string]any); kit.Str(sc, "targetUri") == target {
			return "", nil
		}
	}

	return "the test sends a stored credential to " + kit.Host(target) + ", which is not the stored provider's target", nil
}

func testBody(f *factory.Factory, cmd *cobra.Command, fl *testFlags) (map[string]any, error) {
	if fl.file != "" {
		if anyChanged(cmd, "type", "target-uri", "auth-profile", "provider") {
			return nil, clierr.Usage("-f cannot be combined with the field flags")
		}

		v, err := kit.ReadBody(f, fl.file)
		if err != nil {
			return nil, err
		}

		m, ok := v.(map[string]any)
		if !ok {
			return nil, clierr.Usage("the body must be a TestProviderConnectionRequest object")
		}

		return m, nil
	}

	body := map[string]any{}

	switch {
	case fl.target != "":
		conn := map[string]any{"type": fl.typ, "targetUri": fl.target}
		if fl.typ == "anthropic" {
			conn["anthropicVersion"] = fl.anthropicVersion
		}

		body["connection"] = conn
	case fl.provider != "":
		p, _, err := GetObject(f, fl.provider)
		if err != nil {
			return nil, err
		}

		w, err := WriteBody(p)
		if err != nil {
			return nil, err
		}

		body["connection"] = w["connection"]

		if fl.authProfile == "" && w["authProfileId"] != nil {
			body["authProfileId"] = w["authProfileId"]
		}
	default:
		return nil, clierr.Usage("give --target-uri, --provider or -f <file>")
	}

	if fl.provider != "" {
		body["providerId"] = fl.provider
	}

	if fl.authProfile != "" {
		body["authProfileId"] = fl.authProfile
	}

	return body, nil
}

type rotateFlags struct {
	keyStdin, allowFailedTest bool
	confirm                   aicmd.ConfirmOpts
}

func newRotateKeyCmd(f *factory.Factory) *cobra.Command {
	var fl rotateFlags

	cmd := &cobra.Command{
		Use:   "rotate-key <id>",
		Short: "Rotate the API key of an LLM provider (through its auth profile, tested first)",
		Long: "Replace the secret of the provider's auth profile. The new key is read from stdin (--key-stdin), tried " +
			"against this provider first (auth-profile _test, nothing stored) and written only when the provider " +
			"accepts it, unless --allow-failed-test. The read-back requires credentialsRotatedAt to advance. Every " +
			"provider sharing the auth profile gets the new key.",
		Example: `  printf '%s' "$NEW_KEY" | gctl ai provider rotate-key 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f --key-stdin --dry-run -o json
  printf '%s' "$NEW_KEY" | gctl ai provider rotate-key 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f --key-stdin --confirm <token>`,
		Args: kit.UUIDArgs("provider id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRotateKey(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().BoolVar(&fl.keyStdin, "key-stdin", false, "Read the new key from stdin (required)")
	cmd.Flags().BoolVar(&fl.allowFailedTest, "allow-failed-test", false, "Write the key even when the provider refuses it in the test")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runRotateKey(f *factory.Factory, cmd *cobra.Command, id string, fl *rotateFlags) error {
	if !fl.keyStdin {
		return clierr.Usage("--key-stdin is required: the key is read from stdin, never from a flag")
	}

	p, _, err := GetObject(f, id)
	if err != nil {
		return err
	}

	apID := kit.Str(p, "authProfileId")
	if apID == "" {
		return clierr.Invalid("the provider has no auth profile to rotate").
			WithHint("attach one with 'gctl ai provider update " + id + " --auth-profile <id>'")
	}

	key, err := kit.ReadSecret(f, "--key-stdin")
	if err != nil {
		return err
	}

	r, err := authprofile.PrepareRotation(f, apID, key)
	if err != nil {
		return err
	}

	plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
	plan.Add(kit.Mutation("test", "POST", authprofile.Path(apID)+"/_test", "AuthProfile", apID,
		"try the new key against this provider (nothing stored)", map[string]any{"providerId": id, "credentials": r.Credentials}))
	plan.Add(kit.Before(kit.Mutation("rotate", "PUT", authprofile.Path(apID), "AuthProfile", apID,
		"replace the secret", map[string]any{"credentials": r.Credentials}), r.Before))
	plan.Note("every provider using this auth profile gets the new key")

	if fl.allowFailedTest {
		plan.Note("--allow-failed-test: the key is written even when the provider refuses it in the test")
	}

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if err := r.Test(f, id, fl.allowFailedTest); err != nil {
			return kit.Outcome{}, err
		}

		out, err := r.Apply(f)
		if err != nil {
			return kit.Outcome{}, err
		}

		out.Fields["providerId"] = id

		return out, nil
	})
}
