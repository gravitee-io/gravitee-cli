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

package llmproxy

import (
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

type importFlags struct {
	file    string
	confirm aicmd.ConfirmOpts
}

func readEnvelope(f *factory.Factory, file string) (map[string]any, string, error) {
	v, err := kit.ReadBody(f, file)
	if err != nil {
		return nil, "", err
	}

	env, ok := v.(map[string]any)
	if !ok {
		return nil, "", clierr.Usage("the body must be an export envelope ({api, plans, …})")
	}

	api, _ := env["api"].(map[string]any)
	if api == nil || kit.Str(api, "name") == "" {
		return nil, "", clierr.Usage("the envelope has no api.name")
	}

	return env, kit.Str(api, "name"), nil
}

func newImportCmd(f *factory.Factory) *cobra.Command {
	var fl importFlags

	cmd := &cobra.Command{
		Use:   "import",
		Short: "Create an LLM proxy from an export envelope",
		Long: "Create an LLM proxy from a definition envelope as 'export' writes it. The server refuses an envelope " +
			"whose api.id exists already (api.exists): drop api.id and change api.name and the listener paths to " +
			"import a copy. The listener paths and the name are checked free first (_verify, persists nothing), so " +
			"a second run stops there (exit 6). A KEY_LESS plan makes the import dangerous (anyone can call the " +
			"proxy). There is no server preview: --dry-run prints the client plan.",
		Example: `  gctl ai llm-proxy import -f proxy.json --dry-run -o json
  gctl ai llm-proxy import -f proxy.json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runImport(f, cmd, &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "Export envelope (JSON or YAML; - for stdin)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd) // a copy or an import is a create (T7, like create)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runImport(f *factory.Factory, cmd *cobra.Command, fl *importFlags) error {
	env, name, err := readEnvelope(f, fl.file)
	if err != nil {
		return err
	}

	paths := envelopePaths(env)
	plan := keylessPlan(f, cmd, keylessPlans(env), "")

	if len(paths) > 0 {
		plan.Add(kit.Mutation("verify", "POST", "{AIM}/llm-proxies/_verify/paths", "LLMProxy", strings.Join(paths, ","),
			"the listener paths must be free (persists nothing)", nil))
	}

	plan.Add(kit.Mutation("verify", "POST", "{AIM}/llm-proxies/_verify/entity-id", "LLMProxy", name, "the name must be free (persists nothing)", nil))
	plan.Add(kit.Mutation("import", "POST", "{AIM}/llm-proxies/_import/definition", "LLMProxy", name, "create the proxy from the envelope", env))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if err := verifyFree(f, name, paths...); err != nil {
			return kit.Outcome{}, err
		}

		raw, err := f.AI().ImportLLMProxy("", env)
		if err != nil {
			return kit.Outcome{}, err
		}

		out, err := readBackCreated(f, raw, "imported")
		if err == nil && out.Fields["name"] != name {
			return out, kit.ReadBackMismatch("the imported proxy is not named " + quoted([]string{name}))
		}

		return out, err
	})
}

// keylessPlan starts a create-type plan: a write, or dangerous with one
// note per KEY_LESS plan (07 T7).
func keylessPlan(f *factory.Factory, cmd *cobra.Command, reasons []string, prefix string) *aicmd.Plan {
	tier := cmdmeta.TierWrite
	if len(reasons) > 0 {
		tier = cmdmeta.TierDangerous
	}

	plan := kit.NewPlan(f, cmd, tier)
	for _, r := range reasons {
		plan.Note("dangerous: " + prefix + r)
	}

	return plan
}

// readBackCreated reads back the object a create-type call answered with.
func readBackCreated(f *factory.Factory, raw []byte, status string) (kit.Outcome, error) {
	c, err := kit.Object(raw)
	if err != nil {
		return kit.Outcome{}, err
	}

	return readBack(f, kit.Str(c, "id"), status)
}

func newReimportCmd(f *factory.Factory) *cobra.Command {
	var fl importFlags

	cmd := &cobra.Command{
		Use:   "reimport <apiId>",
		Short: "Replace an LLM proxy's whole definition from an export envelope",
		Long: "Overwrite the proxy with the envelope (PUT …/_import/definition). A whole replace can drop a policy " +
			"step, a plan or a guardrail, so it is dangerous (T9). The proxy then needs a deploy. An envelope equal " +
			"to the stored export (server ids, timestamps and derived names aside) changes nothing: no call, no token. " +
			"After the write the export is read back and must hold the envelope (exit 6 otherwise).",
		Example: `  gctl ai llm-proxy reimport 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b -f proxy.json --confirm <token>`,
		Args:    kit.IDArgs("api id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReimport(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "Export envelope (JSON or YAML; - for stdin)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runReimport(f *factory.Factory, cmd *cobra.Command, id string, fl *importFlags) error {
	env, name, err := readEnvelope(f, fl.file)
	if err != nil {
		return err
	}

	stored, err := readExport(f, id)
	if err != nil {
		return err
	}

	plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
	plan.Note("replaces the whole definition: flows, policy steps, plans and guardrails the file leaves out are removed")

	for _, r := range keylessPlans(env) {
		plan.Note("dangerous: " + r)
	}

	if sameEnvelope(env, stored) {
		return kit.Unchanged(f, fl.confirm, plan, id, map[string]any{"name": name})
	}

	// The before digest binds the token to the stored definition, not to
	// the export stamp (export.date changes on every read).
	plan.Add(kit.Before(kit.Mutation("reimport", "PUT", Path(id)+"/_import/definition", "LLMProxy", id,
		"replace the whole definition with "+name, env), []byte(kit.Canonical(comparableEnvelope(stored)))))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if _, err := f.AI().ImportLLMProxy(id, env); err != nil {
			return kit.Outcome{}, err
		}

		after, err := readExport(f, id)
		if err != nil {
			return kit.Outcome{}, err
		}

		if diff := envelopeDiff(env, after); len(diff) > 0 {
			return kit.Outcome{}, kit.ReadBackMismatch("the export read back differs in " + strings.Join(diff, ", "))
		}

		return readBack(f, id, "reimported")
	})
}

func readExport(f *factory.Factory, id string) (map[string]any, error) {
	raw, err := f.AI().ExportLLMProxy(id)
	if err != nil {
		return nil, err
	}

	return kit.Object(raw)
}

type duplicateFlags struct {
	contextPath, version string
	exclude              []string
	confirm              aicmd.ConfirmOpts
}

var duplicateFields = []string{"GROUPS", "MEMBERS", "PAGES", "PLANS"}

func newDuplicateCmd(f *factory.Factory) *cobra.Command {
	var fl duplicateFlags

	cmd := &cobra.Command{
		Use:   "duplicate <apiId>",
		Short: "Duplicate an LLM proxy under a new context path",
		Long: "Copy an LLM proxy. The copy keeps the source's name (the server takes no new name); it differs by " +
			"its context path, which is checked free first (_verify, persists nothing), so a second run stops there " +
			"(exit 6). --exclude drops groups, members, pages or plans from the copy. Copying a KEY_LESS plan is " +
			"dangerous (the copy can be called by anyone once deployed).",
		Example: `  gctl ai llm-proxy duplicate 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --context-path /team-llm-copy --exclude MEMBERS,GROUPS`,
		Args:    kit.IDArgs("api id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDuplicate(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().StringVar(&fl.contextPath, "context-path", "", "Context path of the copy")
	cmd.Flags().StringVar(&fl.version, "version", "1.0", "Version of the copy")
	cmd.Flags().StringSliceVar(&fl.exclude, "exclude", nil, "Parts not copied: GROUPS, MEMBERS, PAGES, PLANS (comma-separated)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd) // a copy or an import is a create (T7, like create)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runDuplicate(f *factory.Factory, cmd *cobra.Command, id string, fl *duplicateFlags) error {
	if fl.contextPath == "" {
		return clierr.Usage("--context-path is required")
	}

	excluded, err := excludedFields(fl.exclude)
	if err != nil {
		return err
	}

	body := map[string]any{"version": fl.version, "contextPath": fl.contextPath, "filteredFields": excluded}

	reasons, err := copiedKeylessPlans(f, id, excluded)
	if err != nil {
		return err
	}

	plan := keylessPlan(f, cmd, reasons, "the copy keeps it: ")
	plan.Add(kit.Mutation("verify", "POST", "{AIM}/llm-proxies/_verify/paths", "LLMProxy", fl.contextPath,
		"the context path must be free (persists nothing)", nil))
	plan.Add(kit.Mutation("duplicate", "POST", Path(id)+"/_duplicate", "LLMProxy", id, "copy the proxy to "+fl.contextPath, body))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if err := verifyPath(f, fl.contextPath); err != nil {
			return kit.Outcome{}, err
		}

		raw, err := f.AI().DuplicateLLMProxy(id, body)
		if err != nil {
			return kit.Outcome{}, err
		}

		out, err := readBackCreated(f, raw, "duplicated")
		if err != nil {
			return out, err
		}

		out.Fields["sourceId"] = id

		if got, _ := out.Fields["contextPath"].(string); strings.TrimSuffix(got, "/") != strings.TrimSuffix(fl.contextPath, "/") {
			return out, kit.ReadBackMismatch("the copy's context path is not " + quoted([]string{fl.contextPath}))
		}

		return out, nil
	})
}

// excludedFields validates --exclude (upper-cased).
func excludedFields(in []string) ([]string, error) {
	excluded := []string{}

	for _, e := range in {
		e = strings.ToUpper(strings.TrimSpace(e))
		if !contains(duplicateFields, e) {
			return nil, clierr.Usage("--exclude takes GROUPS, MEMBERS, PAGES or PLANS, got %q", clierr.Sanitize(e))
		}

		excluded = append(excluded, e)
	}

	return excluded, nil
}

// copiedKeylessPlans are the T7 reasons of a duplicate: the source's
// KEY_LESS plans, unless the plans are not copied.
func copiedKeylessPlans(f *factory.Factory, id string, excluded []string) ([]string, error) {
	if contains(excluded, "PLANS") {
		return nil, nil
	}

	raw, err := f.AI().LLMProxySection(id, "plans")
	if err != nil {
		return nil, err
	}

	plans, err := kit.Decode(raw)
	if err != nil {
		return nil, err
	}

	return keylessPlans(plans), nil
}

func verifyPath(f *factory.Factory, ctx string) error {
	raw, err := f.AI().VerifyLLMProxy("paths", map[string]any{"paths": []any{map[string]any{"path": ctx}}})
	if err != nil {
		return err
	}

	if v, err := kit.Object(raw); err != nil || v["ok"] != true {
		return clierr.Conflict("the context path %q is not available", clierr.Sanitize(ctx))
	}

	return nil
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <apiId>",
		Short: "Delete an LLM proxy (stopped first when it runs)",
		Long: "Delete an LLM proxy through AIM's deployable route (the LLM resource has no DELETE). A started proxy " +
			"is stopped first. Its plans and subscriptions go with it, and callers lose access at once.",
		Example: `  gctl ai llm-proxy delete 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --dry-run -o json
  gctl ai llm-proxy delete 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --confirm <token>`,
		Args: kit.IDArgs("api id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDelete(f, cmd, args[0], confirm)
		},
	}

	kit.AddWriteFlags(cmd, &confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

func runDelete(f *factory.Factory, cmd *cobra.Command, id string, confirm aicmd.ConfirmOpts) error {
	before, err := f.AI().GetLLMProxy(id)
	if err != nil {
		return err
	}

	p, err := kit.Object(before)
	if err != nil {
		return err
	}

	started := false

	if raw, err := f.AI().APIDefinition(id); err == nil {
		if v, err := kit.Object(raw); err == nil {
			started = kit.Str(v, "state") == "STARTED"
		}
	}

	plans := 0
	if raw, err := f.AI().LLMProxySection(id, "plans"); err == nil {
		if v, err := kit.Decode(raw); err == nil {
			plans = len(asList(v))
		}
	}

	plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
	if started {
		plan.Add(kit.Mutation("stop", "PATCH", "{AIM}/deployable/"+id+"?kind=LLM", "LLMProxy", id, "stop the running proxy", map[string]any{"started": false}))
	}

	plan.Add(kit.Before(kit.Mutation("delete", "DELETE", "{AIM}/deployable/"+id+"?kind=LLM", "LLMProxy", id, "delete the proxy", nil), before))
	plan.Note("cascade: " + plural(plans, "plan") + " and their subscriptions go with it; callers lose access")

	return kit.Exec(f, confirm, plan, func() (kit.Outcome, error) {
		if started {
			if _, err := f.AI().StopLLMProxy(id); err != nil {
				return kit.Outcome{}, err
			}
		}

		if err := f.AI().DeleteLLMProxy(id); err != nil {
			return kit.Outcome{}, err
		}

		if _, err := f.AI().GetLLMProxy(id); !kit.IsNotFound(err) {
			return kit.Outcome{}, kit.ReadBackMismatch("the proxy can still be read")
		}

		return kit.Outcome{ID: id, Status: "deleted", Fields: map[string]any{"name": p["name"], "contextPath": p["contextPath"]}}, nil
	})
}
