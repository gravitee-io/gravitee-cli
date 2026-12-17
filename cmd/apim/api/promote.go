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

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

const promoteLong = `Copy an API to another environment: the same install with --to-env, or
another install (a gctl context made with 'gctl login apim') with --to-context
(add --to-env to pick that install's environment). gctl exports the API (the
management v2 export envelope, plans and pages included), applies the --set
overrides, and imports it into the target.

The target API is found by the source's crossId (by exact name when the source
has none):
  - none found: it is created (write; runs at once, --dry-run prints the plan);
  - one found: its definition, plans and pages are replaced. That is dangerous:
    gctl prints the plan and refuses (exit 2, nothing sent) until confirmed with
    --confirm <token> from --dry-run, or --yes on a terminal. A target context
    marked protected always needs the confirmation;
  - the target already holds the same definition: nothing is sent ("unchanged").

--set <path>=<value> changes the exported envelope before the import. The path
is dotted from the envelope root, array items by index; the value is JSON when
it parses as JSON, else a string. Typical overrides:
  --set api.endpointGroups.0.endpoints.0.configuration.target=https://staging.example.com
  --set api.listeners.0.paths.0.path=/weather-staging/
gctl checks that the target's context paths are free (exit 6 when another API
uses them) before planning. The target API is imported stopped and not deployed:
deploy it there with 'gctl apim api deploy <id> --wait' in that context.

--to-env is checked against the target install's environment list (id or
hrid) before anything is read or sent: an environment it does not list exits 5
with the list in error.details.environments. gctl cannot create environments
(they are created in Gravitee Cloud or Cockpit). A target that is the source
environment exits 2, also when it names it another way (another case, or an
hrid of the source environment's id), or through a --to-context on the same
install.

On a single-environment install, promotion between two installs is done with
--to-context; for apply-managed APIs, 'gctl ai export' then 'gctl ai apply
--context <other>' is the declarative equivalent.`

type promoteOptions struct {
	toEnv     string
	toContext string
	sets      []string
	confirm   aicmd.ConfirmOpts
}

// promoteTarget builds the APIM service of the promotion target. Tests
// replace it.
var promoteTarget = defaultPromoteTarget

func defaultPromoteTarget(f *factory.Factory, ctxName, env string) (apim.Service, *config.ResolvedContext, error) {
	if ctxName == "" {
		r := *f.Resolved
		r.Env = env

		return apim.NewService(f.Client, &r), &r, nil
	}

	if f.Config == nil {
		return nil, nil, clierr.Usage("--to-context needs a gctl config file").WithHint("create the context with 'gctl login apim --context <name>'")
	}

	r, err := f.Config.Resolve(config.Overrides{Context: ctxName, EnvID: env}, "apim")
	if err != nil {
		return nil, nil, clierr.Usage("--to-context: %s", clierr.Sanitize(err.Error()))
	}

	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: r.URL, Token: r.Token, Debug: f.Debug, DebugOut: f.IOStreams.Err})

	return apim.NewService(c, r), r, nil
}

func newPromoteCmd(f *factory.Factory) *cobra.Command {
	opts := &promoteOptions{}

	cmd := &cobra.Command{
		Use:   "promote <apiId> (--to-env <envId> | --to-context <name>)",
		Short: "Copy an API to another environment or install",
		Long:  promoteLong,
		Example: `  gctl apim api promote /weather/ --to-env STAGING --dry-run -o json
  gctl apim api promote /weather/ --to-context staging --set api.endpointGroups.0.endpoints.0.configuration.target=https://staging.example.com
  gctl apim api promote 8a7b3c4d-1234-5678-abcd-ef0123456789 --to-context prod --confirm <token>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if opts.toEnv == "" && opts.toContext == "" {
				return usageErr("give --to-env or --to-context")
			}

			apiID, err := resolveValidID(f, args[0])
			if err != nil {
				return err
			}

			return runPromote(f, cmd, apiID, opts)
		},
	}

	cmd.Flags().StringVar(&opts.toEnv, "to-env", "", "Target environment id (in this install, or in --to-context)")
	cmd.Flags().StringVar(&opts.toContext, "to-context", "", "Target gctl context (another install)")
	cmd.Flags().StringArrayVar(&opts.sets, "set", nil, "Override in the exported envelope: <dotted.path>=<value> (repeatable)")
	aicmd.AddConfirmFlags(cmd, &opts.confirm)

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// promotion is a planned copy of one API into a target.
type promotion struct {
	tgt      apim.Service
	tr       *config.ResolvedContext
	envelope map[string]any
	body     []byte
	apiID    string
	match    string
	name     string
	target   string
}

func runPromote(f *factory.Factory, cmd *cobra.Command, apiID string, o *promoteOptions) error {
	pr, err := preparePromotion(f, apiID, o)
	if err != nil {
		return err
	}

	// The plan, the confirm token and the protected check name the install
	// and environment that receive the write, not the source (SEC-07).
	target := aicmd.TargetOfResolved(pr.tr)
	w := &aiop.Write{F: f, Cmd: cmd, Opts: o.confirm, Tier: cmdmeta.TierWrite, Target: &target}
	source := fmt.Sprintf("source: API %s in context %s, environment %s", apiID, aicmd.Cell(f.Resolved.Name), aicmd.Cell(f.Resolved.Env))

	if pr.tr.Protected {
		w.Tier = cmdmeta.TierDangerous
	}

	w.Unchanged = aicmd.Action{ID: pr.match, Status: "unchanged", Fields: map[string]any{"sourceApiId": apiID, "target": pr.target}}

	if pr.match == "" {
		w.Items = []aicmd.PlanItem{{
			Action: "create", Method: http.MethodPost, Path: client.V2Path(pr.tr.Env, "apis/_import/definition"),
			Kind: "API", Description: fmt.Sprintf("import %q into %s", pr.name, pr.target), BodyDigest: aicmd.BodyDigest(pr.body),
		}}
		w.Notes = []string{source, "the new API is stopped and not deployed: deploy it in the target with 'gctl apim api deploy <id> --wait'"}

		return w.Run(pr.exec)
	}

	current, err := pr.tgt.ExportAPI(pr.match, nil)
	if err != nil {
		return err
	}

	if samePromotion(current, pr.envelope) {
		return w.Run(func() (aicmd.Action, error) { return w.Unchanged, nil })
	}

	w.Tier = cmdmeta.TierDangerous
	w.Items = []aicmd.PlanItem{{
		Action: "update", Method: http.MethodPut, Path: client.V2Path(pr.tr.Env, "apis/"+pr.match+"/_import/definition"),
		Kind: "API", ID: pr.match, Description: replaceDescription(current, pr),
		BeforeDigest: aicmd.BeforeDigest(current), BodyDigest: aicmd.BodyDigest(pr.body),
	}}
	w.Notes = []string{
		source,
		"the target API's definition, plans and pages are replaced by the source's; changes made there are lost",
		"the target runs the new definition only after a deploy there: 'gctl apim api deploy " + pr.match + " --wait'",
	}

	return w.Run(pr.exec)
}

// replaceDescription names the target API by its current name (the one it
// has in the target before the replace), and the source name it gets, so a
// --set crossId or a name match that points the replace at another API than
// expected shows in the plan.
func replaceDescription(targetExport []byte, pr *promotion) string {
	var cur struct {
		API struct {
			Name string `json:"name"`
		} `json:"api"`
	}

	_ = json.Unmarshal(targetExport, &cur)

	return fmt.Sprintf("replace target API %s (now named %q) with %q in %s",
		pr.match, aicmd.Cell(cur.API.Name), aicmd.Cell(pr.name), pr.target)
}

// preparePromotion resolves the target, exports the source, applies the
// overrides, finds the target API and checks its context paths.
func preparePromotion(f *factory.Factory, apiID string, o *promoteOptions) (*promotion, error) {
	env := o.toEnv
	if env == "" && o.toContext == "" {
		env = f.Resolved.Env
	}

	tgt, tr, err := promoteTarget(f, o.toContext, env)
	if err != nil {
		return nil, err
	}

	same := sameInstall(f.Resolved, tr) && tr.Org == f.Resolved.Org
	if same && strings.EqualFold(tr.Env, f.Resolved.Env) {
		if o.toContext != "" {
			return nil, usageErr("context %s points at the same install (%s) and environment (%s) as the current context",
				clierr.Sanitize(o.toContext), cmdutil.DisplayURL(tr.URL), tr.Env).
				WithHint("--to-context is for another install; on this install give --to-env <another environment> " +
					"('gctl apim environment list')")
		}

		return nil, usageErr("the target is the source environment (%s)", tr.Env).
			WithHint("give another --to-env, or --to-context for another install")
	}

	if o.toEnv != "" || same {
		names, eerr := checkTargetEnv(tgt, tr.Env, describeTarget(o.toContext, tr), o.toEnv != "")
		if eerr != nil {
			return nil, eerr
		}

		if same && containsFold(names, f.Resolved.Env) {
			return nil, usageErr("the target is the source environment (%s is also named %s); nothing was sent",
				clierr.Sanitize(tr.Env), f.Resolved.Env).
				WithHint("an environment id and its hrids name one environment; give another --to-env, " +
					"or --to-context for another install ('gctl apim environment list')")
		}
	}

	envelope, err := exportEnvelope(f, apiID, o.sets)
	if err != nil {
		return nil, err
	}

	api, _ := envelope["api"].(map[string]any)

	match, err := findPromoted(tgt, api)
	if err != nil {
		return nil, err
	}

	if perr := checkTargetPaths(tgt, match, api); perr != nil {
		return nil, perr
	}

	body, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}

	name, _ := api["name"].(string)

	return &promotion{tgt: tgt, tr: tr, envelope: envelope, body: body, apiID: apiID, match: match, name: name,
		target: describeTarget(o.toContext, tr)}, nil
}

// exportEnvelope exports the source API and applies the --set overrides.
func exportEnvelope(f *factory.Factory, apiID string, sets []string) (map[string]any, error) {
	exported, err := f.APIM().ExportAPI(apiID, nil)
	if err != nil {
		return nil, err
	}

	var envelope map[string]any
	if jerr := json.Unmarshal(exported, &envelope); jerr != nil || !isExportEnvelope(envelope) {
		return nil, clierr.New(clierr.CodeError, "the export of API %q is not an export envelope", apiID)
	}

	// The export carries the source's credentials (endpoint and resource
	// configurations) unredacted, and gctl sends them to the target. They
	// join the known secrets, so a target error that echoes one never
	// prints it (SEC-03).
	aiop.RegisterSecrets(envelope)

	for _, s := range sets {
		if serr := applySet(envelope, s); serr != nil {
			return nil, serr
		}
	}

	aiop.RegisterSecrets(envelope)

	return envelope, nil
}

func checkTargetPaths(tgt apim.Service, match string, api map[string]any) error {
	paths := listenerPaths(api)
	if len(paths) == 0 {
		return nil
	}

	free, reason, err := tgt.VerifyAPIPaths(match, paths)
	if err != nil {
		return err
	}

	if !free {
		return pathTakenErr(strings.Join(paths, ", "), reason)
	}

	return nil
}

// exec imports (create) or replaces (update) the target API.
func (pr *promotion) exec() (aicmd.Action, error) {
	var (
		out json.RawMessage
		err error
	)

	status := "created"

	if pr.match == "" {
		out, err = pr.tgt.ImportAPI(pr.body)
	} else {
		status = "updated"
		out, err = pr.tgt.UpdateAPIFromImport(pr.match, pr.body)
	}

	if err != nil {
		return aicmd.Action{}, definitionError(err)
	}

	m, _ := aiop.Decode(out)

	return aicmd.Action{ID: aiop.Str(m, "id"), Status: status, Fields: map[string]any{
		"sourceApiId": pr.apiID, "target": pr.target, "name": pr.name,
	}}, nil
}

// checkTargetEnv finds env (an id or hrid, compared without case) in the
// target install's environment list and returns every name of that
// environment (its id and hrids), so the caller can tell an alias of the
// source environment. With mustExist, an env the list lacks is refused
// (exit 5, nothing sent). Best effort: a list that cannot be read, or reads
// empty, checks nothing and the server answers the import.
func checkTargetEnv(tgt apim.Service, env, target string, mustExist bool) ([]string, error) {
	data, err := tgt.ListEnvironments()
	if err != nil {
		return nil, nil //nolint:nilerr // best effort, see above
	}

	var envs []struct {
		ID    string   `json:"id"`
		Hrids []string `json:"hrids"`
	}

	if json.Unmarshal(data, &envs) != nil || len(envs) == 0 {
		return nil, nil
	}

	ids := make([]string, 0, len(envs))

	for _, e := range envs {
		ids = append(ids, e.ID)

		names := append([]string{e.ID}, e.Hrids...)
		if containsFold(names, env) {
			return names, nil
		}
	}

	if !mustExist {
		return nil, nil
	}

	return nil, clierr.NotFound("environment %q is not an environment of %s; nothing was sent", clierr.Sanitize(env), target).
		WithHint("pick one of error.details.environments ('gctl apim environment list'). gctl cannot create an " +
			"environment: it is created in Gravitee Cloud or Cockpit. On a single-environment install, promote to " +
			"another install with --to-context").
		WithDetails(map[string]any{"environments": ids})
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}

	return false
}

func sameInstall(a, b *config.ResolvedContext) bool {
	return strings.TrimRight(a.URL, "/") == strings.TrimRight(b.URL, "/")
}

func describeTarget(ctxName string, r *config.ResolvedContext) string {
	if ctxName == "" {
		return "environment " + r.Env
	}

	return fmt.Sprintf("context %s (%s), environment %s", r.Name, cmdutil.DisplayURL(r.URL), r.Env)
}

// findPromoted finds the target API by crossId, else by exact name.
func findPromoted(tgt apim.Service, api map[string]any) (string, error) {
	crossID, _ := api["crossId"].(string)
	name, _ := api["name"].(string)

	query := name
	if crossID != "" {
		query = ""
	}

	items, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return tgt.ListAPIs(apim.ListAPIsParams{Query: query, Page: page, PerPage: 100})
	})
	if err != nil {
		return "", err
	}

	var ids []string

	for _, it := range items {
		var m struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			CrossID string `json:"crossId"`
		}

		if json.Unmarshal(it, &m) != nil || m.ID == "" {
			continue
		}

		if (crossID != "" && m.CrossID == crossID) || (crossID == "" && m.Name == name) {
			ids = append(ids, m.ID)
		}
	}

	if len(ids) > 1 {
		return "", clierr.Conflict("%d APIs in the target match the source", len(ids)).
			WithHint("the target holds several copies: remove the extra ones first (their ids are in error.details.ids)").
			WithDetails(map[string]any{"ids": ids})
	}

	if len(ids) == 1 {
		return ids[0], nil
	}

	return "", nil
}

// promotedAPIKeys are the definition keys compared to tell an unchanged
// target.
var promotedAPIKeys = []string{
	"name", "apiVersion", "description", "type", "definitionVersion", "listeners", "endpointGroups", "flows",
	"flowExecution", "properties", "resources", "responseTemplates", "analytics", "failover", "tags", "labels",
}

// samePromotion reports whether the target's export already holds the
// definition and plans of the envelope.
func samePromotion(targetExport []byte, envelope map[string]any) bool {
	var cur map[string]any
	if json.Unmarshal(targetExport, &cur) != nil {
		return false
	}

	ca, _ := cur["api"].(map[string]any)
	na, _ := envelope["api"].(map[string]any)

	for _, k := range promotedAPIKeys {
		if !jsonEqual(ca[k], na[k]) {
			return false
		}
	}

	return jsonEqual(planShapes(cur["plans"]), planShapes(envelope["plans"]))
}

func planShapes(v any) []map[string]any {
	items, _ := v.([]any)
	out := make([]map[string]any, 0, len(items))

	for _, it := range items {
		m, _ := it.(map[string]any)
		out = append(out, map[string]any{
			"name": m["name"], "security": m["security"], "status": m["status"], "flows": m["flows"],
			"validation": m["validation"], "mode": m["mode"],
		})
	}

	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["name"]) < fmt.Sprint(out[j]["name"]) })

	return out
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)

	return string(x) == string(y)
}

// applySet applies one --set <dotted.path>=<value> to doc.
func applySet(doc map[string]any, expr string) error {
	key, value, found := strings.Cut(expr, "=")
	if !found || strings.TrimSpace(key) == "" {
		return usageErr("--set %q: want <dotted.path>=<value>", clierr.Sanitize(expr))
	}

	var v any
	if err := json.Unmarshal([]byte(value), &v); err != nil {
		v = value
	}

	parts := strings.Split(key, ".")

	var cur any = doc

	for i, part := range parts {
		last := i == len(parts)-1

		switch node := cur.(type) {
		case map[string]any:
			if last {
				node[part] = v

				return nil
			}

			next, ok := node[part]
			if !ok {
				return usageErr("--set %q: %s does not exist in the export", clierr.Sanitize(key), strings.Join(parts[:i+1], "."))
			}

			cur = next
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(node) {
				return usageErr("--set %q: %s is not an index of a %d-item list", clierr.Sanitize(key), part, len(node))
			}

			if last {
				node[idx] = v

				return nil
			}

			cur = node[idx]
		default:
			return usageErr("--set %q: %s is not an object or a list", clierr.Sanitize(key), strings.Join(parts[:i], "."))
		}
	}

	return nil
}
