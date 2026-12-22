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

package proxyplan

import (
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

var securityChoices = []string{"keyless", "api-key", "jwt", "oauth2", "mtls"}

type createOpts struct {
	confirm     aicmd.ConfirmOpts
	apiID       string
	file        string
	name        string
	security    string
	validation  string
	header      string
	description string
	configFile  string
	selection   string
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var o createOpts

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a plan on an AI proxy",
		Long: "Create a plan on an LLM, MCP or A2A proxy, from flags or from a JSON body (-f). The plan starts in STAGING; " +
			"publish it with 'gctl ai plan publish'. Re-running with the same name changes nothing (status \"exists\"). " +
			"A keyless plan lets anyone call the API without credentials once published, so it is dangerous and needs --confirm. " +
			"--selection-rule sets the EL condition that picks this plan when the API has several JWT or OAuth2 plans. " +
			"Every key sent is read back: the AIM plan route drops some keys the plugin schema lists (a JWT plan's " +
			"userClaim and useSystemProxy on 4.14), so gctl sets what it drops under the security configuration or the " +
			"selection rule through management v2 and reports repairedVia and repaired; a key still missing is exit 6.",
		Example: `  gctl ai plan create --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 --name gold --security api-key --validation auto
  gctl ai plan create --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 --name gold --security api-key --dry-run -o json
  gctl ai plan create --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 -f plan.json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCreate(f, cmd, o)
		},
	}

	fl := cmd.Flags()
	fl.StringVar(&o.apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	fl.StringVarP(&o.file, "file", "f", "", "JSON body of the plan (the AIM create shape); - reads stdin")
	fl.StringVar(&o.name, "name", "", "Plan name (without -f)")
	fl.StringVar(&o.security, "security", "", "Security: keyless, api-key, jwt, oauth2, mtls (without -f)")
	fl.StringVar(&o.validation, "validation", "manual", "Subscription validation: auto or manual")
	fl.StringVar(&o.header, "header", "", "Custom API key header name (api-key only)")
	fl.StringVar(&o.description, "description", "", "Plan description")
	fl.StringVar(&o.configFile, "config-file", "", "JSON file with the security configuration (required for jwt and oauth2)")
	fl.StringVar(&o.selection, "selection-rule", "", "Selection rule (an EL condition) that picks this plan among the API's JWT/OAuth2 plans (without -f)")
	cmdmeta.FlagEnum(cmd, "security", securityChoices...)
	cmdmeta.FlagEnum(cmd, "validation", "auto", "manual")
	aiop.AddFlags(cmd, &o.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

func runCreate(f *factory.Factory, cmd *cobra.Command, o createOpts) error {
	if err := aiop.RequireAPI(o.apiID); err != nil {
		return err
	}

	if err := checkCreateFlags(cmd, o); err != nil {
		return err
	}

	p, err := loadPlans(f, o.apiID)
	if err != nil {
		return err
	}

	body, err := createBody(p.t, cmd, o)
	if err != nil {
		return err
	}

	name, _ := body["name"].(string)
	secType := securityType(body)

	w := &aiop.Write{F: f, Cmd: cmd, Opts: o.confirm, Tier: cmdmeta.TierWrite}

	if existing := p.byName(name); existing != nil {
		if got := aiop.Str(existing, "security.type"); got != secType {
			return clierr.Conflict("a plan named %q already exists on this API with security %q", clierr.Sanitize(name), clierr.Sanitize(got)).
				WithHint("choose another name, or close the existing plan first")
		}

		w.Unchanged = aicmd.Action{ID: aiop.Str(existing, "id"), Status: "exists", Fields: planFields(o.apiID, existing)}

		return w.Run(nil)
	}

	if gamma.IsKeyless(secType) {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "keyless plan: once published, anyone can call the API without credentials")
	}

	w.Items = []aicmd.PlanItem{{
		Action: "create", Method: http.MethodPost, Path: p.path(), Kind: "Plan", Description: name + " (" + secType + ")",
		BodyDigest: aicmd.BodyDigest(body),
	}}
	w.Notes = append(w.Notes, repairNote)

	return w.Run(func() (aicmd.Action, error) {
		created, err := f.AI().CreateProxyPlan(p.t, o.apiID, body)
		if err != nil {
			return aicmd.Action{}, err
		}

		m, err := aiop.Decode(created)
		if err != nil {
			return aicmd.Action{}, err
		}

		id := aiop.Str(m, "id")

		plan, err := reread(f, p, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(plan, "name"); got != name {
			return aicmd.Action{}, aiop.CreatedDiffers(aiop.Mismatch("name", name, got), "plan", id)
		}

		if got := aiop.Str(plan, "security.type"); got != secType {
			return aicmd.Action{}, aiop.CreatedDiffers(aiop.Mismatch("security.type", secType, got), "plan", id)
		}

		return createdReadBack(f, o.apiID, id, secType, body, plan)
	})
}

// createdReadBack checks that every field sent reads back (a secret the
// read-back masks matches). The AIM plan route stores fewer keys than the
// plugin schema lists (live 4.14: a JWT plan's userClaim, useSystemProxy,
// followRedirects and connectTimeout): what it drops under the security
// configuration or the selection rule is set through management v2;
// anything else, or a key v2 does not store either, is exit 6 that names it.
func createdReadBack(f *factory.Factory, apiID, id, secType string, body, plan map[string]any) (aicmd.Action, error) {
	repaired, err := readBackOrRepair(f, apiID, id, body, plan, func(dropped, changed []string, cause error) error {
		hint := "the plan was created (STAGING) without them: " + notStoredHint(secType, cause) + "; " +
			v2Hint(apiID, id) + "; or delete it"

		return aiop.CreatedDiffers(aiop.ReadbackDiff("plan "+id, dropped, changed, hint), "plan", id)
	})
	if err != nil {
		return aicmd.Action{}, err
	}

	return withFields(aicmd.Action{ID: id, Status: "created", Fields: planFields(apiID, plan)}, repaired), nil
}

func checkCreateFlags(cmd *cobra.Command, o createOpts) error {
	if o.file != "" {
		for _, n := range []string{"name", "security", "header", "description", "config-file", "selection-rule"} {
			if cmd.Flags().Changed(n) {
				return clierr.Usage("--%s cannot be combined with -f", n).WithHint("put the field in the JSON body")
			}
		}

		return nil
	}

	if err := aiop.RequireFlag("name", o.name); err != nil {
		return err
	}

	if err := aiop.OneOf("security", o.security, securityChoices...); err != nil {
		return err
	}

	if err := aiop.OneOf("validation", o.validation, "auto", "manual"); err != nil {
		return err
	}

	if o.header != "" && o.security != "api-key" {
		return clierr.Usage("--header applies to --security api-key only")
	}

	if (o.security == "jwt" || o.security == "oauth2") && o.configFile == "" {
		return clierr.Usage("--security %s needs --config-file with the security configuration", o.security).
			WithHint("or pass the whole plan with -f")
	}

	return nil
}

// createBody builds the AIM create body from -f or from the flags.
func createBody(t gamma.ProxyType, cmd *cobra.Command, o createOpts) (map[string]any, error) {
	if o.file != "" {
		return fileBody(t, cmd, o)
	}

	secType, _ := t.Security(o.security)
	sec := map[string]any{"type": secType}

	switch o.security {
	case "api-key":
		conf := map[string]any{"source": "HEADER"}
		if o.header != "" {
			conf["enableCustomApiKeyHeader"] = true
			conf["apiKeyHeader"] = o.header
		}

		sec["configuration"] = conf
	case "jwt", "oauth2":
		conf, err := aiop.ReadObject(o.configFile, cmd.InOrStdin())
		if err != nil {
			return nil, err
		}

		if err := mcpcli.RejectMaskedValue(conf, "--config-file"); err != nil {
			return nil, err
		}

		if err := mcpcli.CheckURLHosts("--config-file "+o.security, conf); err != nil {
			return nil, err
		}

		gamma.RegisterPlanSharedKeys(conf)
		sec["configuration"] = conf
	}

	body := map[string]any{"name": o.name, "validation": strings.ToUpper(o.validation), "security": sec}
	if o.description != "" {
		body["description"] = o.description
	}

	if o.selection != "" {
		body["selectionRule"] = o.selection
	}

	// A flag value that holds the mask (--selection-rule, --name ...) would
	// be stored as is, and written again by the management v2 repair.
	if err := mcpcli.RejectMaskedValue(body, "plan flags"); err != nil {
		return nil, err
	}

	return body, nil
}

// fileBody reads the plan body of -f and checks its name and security.
func fileBody(t gamma.ProxyType, cmd *cobra.Command, o createOpts) (map[string]any, error) {
	body, err := aiop.ReadObject(o.file, cmd.InOrStdin())
	if err != nil {
		return nil, err
	}

	if err := mcpcli.RejectMaskedValue(body, "plan body"); err != nil {
		return nil, err
	}

	if name, _ := body["name"].(string); strings.TrimSpace(name) == "" {
		return nil, clierr.Usage("the plan body needs a name")
	}

	if securityType(body) == "" {
		return nil, clierr.Usage("the plan body needs security.type")
	}

	if err := t.CheckSecurityType(securityType(body)); err != nil {
		return nil, err
	}

	gamma.RegisterPlanSharedKeys(body)

	if _, ok := body["validation"]; !ok && cmd.Flags().Changed("validation") {
		body["validation"] = strings.ToUpper(o.validation)
	}

	return body, nil
}

func securityType(body map[string]any) string {
	sec, _ := body["security"].(map[string]any)
	t, _ := sec["type"].(string)

	return t
}
