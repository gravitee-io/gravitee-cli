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

package authz

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/gapl"
	"gravitee.io/gctl/internal/redact"
)

// Policy enums (authz spec v3.1.1).
var (
	policyTypes    = []string{"MCP", "API", "AGENT", "MODEL", "CUSTOM"}
	policyStatuses = []string{"DRAFT", "DEPLOYED", "DISABLED"}
)

const (
	statusDeployed = "DEPLOYED"
	statusDisabled = "DISABLED"
	statusDraft    = "DRAFT"
)

func newPolicyGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("policy", "Manage GAPL policies", "policies")
	aicmd.ROHelp(cmd, "Browse GAPL policies", "")
	cmd.AddCommand(
		newPolicyListCmd(f), newPolicyGetCmd(f), newPolicyValidateCmd(f), newPolicyCreateCmd(f),
		newPolicyUpdateCmd(f), newPolicyDeployCmd(f), newPolicyDisableCmd(f), newPolicyDeleteCmd(f),
	)

	return cmd
}

var policyColumns = []aicmd.Column{
	col("name", "name"), col("type", "policyType"), col("status", "status"), col("entity-id", "entityId"), col("id", "id"),
}

func newPolicyListCmd(f *factory.Factory) *cobra.Command {
	var (
		po           aicmd.PageOpts
		typ, statusF string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List GAPL policies",
		Long: "List GAPL policies. --status filters on the server. --type filters on the client, because the server " +
			"ignores a policy-type filter: with --type every page is read and the matching policies are paged locally.",
		Example: `  gctl ai authz policy list
  gctl ai authz policy list --status DEPLOYED --type MCP -o json
  gctl ai authz policy list --all -o id`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			opts, err := pageOpts(po)
			if err != nil {
				return err
			}

			t, err := enumFlag("type", typ, policyTypes...)
			if err != nil {
				return err
			}

			s, err := enumFlag("status", statusF, policyStatuses...)
			if err != nil {
				return err
			}

			page, err := listPolicies(f, opts, s, t)
			if err != nil {
				return err
			}

			return printPage(f, page, "id", policyColumns)
		},
	}

	aicmd.AddPageFlags(cmd, &po)
	cmd.Flags().StringVar(&typ, "type", "", "Only policies of this type (filtered on the client): "+strings.Join(policyTypes, ", "))
	cmd.Flags().StringVar(&statusF, "status", "", "Only policies in this status (filtered on the server): "+strings.Join(policyStatuses, ", "))
	cmdmeta.FlagEnum(cmd, "type", policyTypes...)
	cmdmeta.FlagEnum(cmd, "status", policyStatuses...)

	return read(cmd)
}

// listPolicies pages on the server, or, with a type, reads every page and
// pages the matching policies on the client.
func listPolicies(f *factory.Factory, opts gamma.ListOpts, status, typ string) (gamma.Page, error) {
	if typ == "" {
		return f.AI().ListAuthzPolicies(opts, status)
	}

	all, err := f.AI().ListAuthzPolicies(gamma.ListOpts{All: true}, status)
	if err != nil {
		return gamma.Page{}, err
	}

	kept := make([]json.RawMessage, 0, len(all.Items))

	for _, raw := range all.Items {
		if str(object(raw), "policyType") == typ {
			kept = append(kept, raw)
		}
	}

	if opts.All {
		return gamma.Page{Items: kept, Page: 1, PerPage: len(kept), TotalCount: len(kept), Truncated: all.Truncated}, nil
	}

	start := min((opts.Page-1)*opts.PerPage, len(kept))
	end := min(start+opts.PerPage, len(kept))

	return gamma.Page{Items: kept[start:end], Page: opts.Page, PerPage: opts.PerPage, TotalCount: len(kept), Truncated: all.Truncated}, nil
}

func newPolicyGetCmd(f *factory.Factory) *cobra.Command {
	var text bool

	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show a GAPL policy",
		Long: "Show a GAPL policy. --text prints only the policy text, for piping into 'gctl ai authz lint -'. " +
			"Control characters other than tab and line breaks are removed from it.",
		Example: `  gctl ai authz policy get 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 -o json
  gctl ai authz policy get 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --text | gctl ai authz lint -`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetAuthzPolicy(args[0])
			if err != nil {
				return err
			}

			if !text {
				return printDoc(f, raw, "id")
			}

			if f.Quiet {
				return nil
			}

			_, err = f.IOStreams.Out.Write([]byte(policyTextOut(str(object(raw), "policyText"))))

			return err
		},
	}

	cmd.Flags().BoolVar(&text, "text", false, "Print only the policy text")

	return read(cmd)
}

// policyTextOut sanitises each line of a policy text (escape sequences,
// controls and bidi characters removed) and keeps the line breaks.
func policyTextOut(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = redact.Sanitize(l)
	}

	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}

	return out
}

// policyInput holds the policy flags shared by create, update and validate.
type policyInput struct {
	file         string
	textFile     string
	name         string
	typ          string
	targets      []string
	clearTargets bool
}

func (in *policyInput) addTextFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&in.textFile, "text-file", "", "File holding the GAPL policy text ('-' reads stdin)")
	cmd.Flags().StringSliceVar(&in.targets, "target", nil, "Target PDP scope (repeatable): a PDP targetPdpId, 'default' or '*'")
}

// load reads -f (a JSON policy body) then applies the flags on top.
func (in *policyInput) load(f *factory.Factory, cmd *cobra.Command) (map[string]any, error) {
	body := map[string]any{}

	if in.file != "" {
		m, err := readJSONObject(f, in.file)
		if err != nil {
			return nil, err
		}

		for _, k := range []string{"name", "policyText", "policyType", "targets"} {
			if v, ok := m[k]; ok {
				body[k] = v
			}
		}

		if _, ok := m["kind"]; ok {
			aicmd.NewPrinter(f).Warn("-f: the deprecated field kind is not sent (it has no effect)")
		}
	}

	if in.textFile != "" {
		data, err := readInput(f, in.textFile, "--text-file")
		if err != nil {
			return nil, err
		}

		body["policyText"] = string(data)
	}

	if cmd.Flags().Changed("name") {
		body["name"] = in.name
	}

	if cmd.Flags().Changed("type") {
		t, err := enumFlag("type", in.typ, policyTypes...)
		if err != nil {
			return nil, err
		}

		body["policyType"] = t
	}

	if cmd.Flags().Changed("target") {
		body["targets"] = in.targets
	}

	if in.clearTargets {
		body["targets"] = []string{}
	}

	return body, nil
}

// stringList reads a JSON string array value.
func stringList(v any) ([]string, bool) {
	switch l := v.(type) {
	case []string:
		return l, true
	case []any:
		out := make([]string, 0, len(l))

		for _, x := range l {
			s, ok := x.(string)
			if !ok {
				return nil, false
			}

			out = append(out, s)
		}

		return out, true
	}

	return nil, false
}

// lintStored lints a policy text against the groups of the server: a
// GAPL-001 finding on a group that exists is dropped. The groups are read
// only when there is such a finding; when they cannot be read, every
// finding stays.
func lintStored(f *factory.Factory, text string) []gapl.Finding {
	findings := gapl.Lint(text)
	if !gapl.Has(findings, gapl.RuleDisplayNameGroup) {
		return findings
	}

	page, err := f.AI().ListAuthzEntities(gamma.ListOpts{All: true}, gamma.AuthzEntityFilter{EntityType: "Group"})
	if err != nil {
		return findings
	}

	return gapl.DropKnownGroups(findings, gamma.EntityIDs(page))
}

// lintGate lints a policy text before it is sent. GAPL-010 (an
// unconditional permit) is always checked: it is refused unless
// allowBroad, and then makes the plan dangerous. The other rules are
// skipped with --no-lint. It returns whether the text is a broad permit.
func lintGate(f *factory.Factory, text string, noLint, allowBroad bool) (bool, error) {
	findings := lintStored(f, text)
	broad := gapl.Has(findings, gapl.RuleUnscopedPermit)

	var blocking []gapl.Finding

	for _, fd := range findings {
		switch {
		case fd.Rule == gapl.RuleUnscopedPermit && allowBroad:
		case fd.Rule == gapl.RuleUnscopedPermit, !noLint && fd.Severity == gapl.SeverityError:
			blocking = append(blocking, fd)
		case !noLint:
			aicmd.NewPrinter(f).Warn("%s %d:%d %s", fd.Rule, fd.Line, fd.Col, aicmd.Cell(fd.Message))
		}
	}

	if len(blocking) == 0 {
		return broad, nil
	}

	hint := "fix the policy text, or pass --no-lint to skip the lint rules"
	if gapl.Has(blocking, gapl.RuleUnscopedPermit) {
		hint = "scope the policy; an unconditional permit needs --allow-broad-permit, which makes the command dangerous"
	}

	return broad, clierr.Findings("the policy text has %d lint error(s); nothing was sent", len(blocking)).
		WithDetails(map[string]any{"findings": blocking}).
		WithTextDetails(findingLines(blocking)).
		WithHint(hint)
}

func findingLines(findings []gapl.Finding) []string {
	lines := make([]string, 0, len(findings))
	for _, fd := range findings {
		lines = append(lines, fmt.Sprintf("%s %d:%d %s %s", fd.Rule, fd.Line, fd.Col, fd.Severity, aicmd.Cell(fd.Message)))
	}

	return lines
}

func newPolicyValidateCmd(f *factory.Factory) *cobra.Command {
	var (
		in     policyInput
		policy string
	)

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate GAPL policy text on the server",
		Long: "Ask the server whether a policy text parses and whether the strict PDPs among its targets would " +
			"refuse it if it were deployed now. Nothing is stored. Exits 10 when the policy is not valid.",
		Example: `  gctl ai authz policy validate --text-file policy.gapl
  gctl ai authz policy validate --text-file policy.gapl --target my-pdp -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body, err := in.load(f, cmd)
			if err != nil {
				return err
			}

			text, _ := body["policyText"].(string)
			if strings.TrimSpace(text) == "" {
				return clierr.Usage("no policy text: pass --text-file <file|-> or -f <body.json>")
			}

			req := gamma.AuthzPolicyValidate{ID: policy, PolicyText: text}
			req.Name, _ = body["name"].(string)
			req.Targets, _ = stringList(body["targets"])

			raw, err := f.AI().ValidateAuthzPolicy(req)
			if err != nil {
				return validationOutcome(f, err)
			}

			res := object(raw)
			if err := printDoc(f, raw, ""); err != nil {
				return err
			}

			if valid, _ := res["valid"].(bool); !valid {
				return clierr.Findings("the policy is not valid for its targets")
			}

			return nil
		},
	}

	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body: policyText, and optionally name and targets")
	cmd.Flags().StringVar(&in.name, "name", "", "Policy name, to label violations")
	cmd.Flags().StringVar(&policy, "id", "", "Existing policy id, to label violations")
	in.addTextFlags(cmd)

	return roPost(read(cmd))
}

// validationOutcome turns a server 400 (a syntax error) into a not-valid
// result on stdout and exit 10; other errors pass through.
func validationOutcome(f *factory.Factory, err error) error {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
		return err
	}

	msg := str(object(apiErr.Body), "message")

	if perr := printValue(f, map[string]any{"valid": false, "errors": []string{serverText(msg)}}); perr != nil {
		return perr
	}

	e := clierr.Findings("the server refused the text as invalid")
	e.ServerMessage = msg
	e.HTTPStatus = apiErr.Status

	return e
}

// roPost marks a read leaf whose call is a non-persisting POST that the
// gctl-ro POST allow-list admits (client.ROPostAllowList): it checks a
// text the caller sends and stores nothing (proved live).
func roPost(cmd *cobra.Command) *cobra.Command {
	cmd.Long += " This read is a POST that stores nothing; gctl-ro allows it."

	return cmd
}

// roExcludedPost marks a read POST that stays out of gctl-ro: it is
// not on the gctl-ro POST allow-list, so the leaf is left out of the RO tree
// and `commands --json` reports availableInReadOnly: false.
func roExcludedPost(cmd *cobra.Command, why string) *cobra.Command {
	cmd.Long += " This read is a POST that is not in gctl-ro: " + why + "."
	cmdmeta.ExcludeFromRO(cmd)

	return cmd
}

func newPolicyCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		in                         policyInput
		deploy, noLint, allowBroad bool
		opts                       aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a GAPL policy",
		Long: "Create a GAPL policy (DRAFT). The text is linted first: an error-severity finding refuses the create " +
			"(--no-lint skips the rules, except GAPL-010). An unconditional permit is refused unless " +
			"--allow-broad-permit, which makes the command dangerous, as does --deploy. A policy with the same name " +
			"exits 6. The deprecated kind field is never sent.",
		Example: `  gctl ai authz policy create --name deny-nobody --type MCP --text-file policy.gapl --target my-pdp
  gctl ai authz policy create -f policy.json --dry-run -o json
  gctl ai authz policy create -f policy.json --deploy --confirm <token> -o id`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPolicyCreate(f, cmd, in, deploy, noLint, allowBroad, opts)
		},
	}

	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body: name, policyText, policyType, targets")
	cmd.Flags().StringVar(&in.name, "name", "", "Policy name")
	cmd.Flags().StringVar(&in.typ, "type", "", "Policy type: "+strings.Join(policyTypes, ", "))
	cmdmeta.FlagEnum(cmd, "type", policyTypes...)
	in.addTextFlags(cmd)
	cmd.Flags().BoolVar(&deploy, "deploy", false, "Deploy the policy after creating it (dangerous)")
	cmd.Flags().BoolVar(&noLint, "no-lint", false, "Skip the GAPL lint rules (GAPL-010 still applies)")
	cmd.Flags().BoolVar(&allowBroad, "allow-broad-permit", false, "Allow an unconditional permit (dangerous)")

	return write(cmd, &opts, cmdmeta.TierDangerous)
}

func runPolicyCreate(f *factory.Factory, cmd *cobra.Command, in policyInput, deploy, noLint, allowBroad bool, opts aicmd.ConfirmOpts) error {
	body, err := in.load(f, cmd)
	if err != nil {
		return err
	}

	req := gamma.AuthzPolicyCreate{}
	req.Name, _ = body["name"].(string)
	req.PolicyText, _ = body["policyText"].(string)
	req.PolicyType, _ = body["policyType"].(string)
	req.Targets, _ = stringList(body["targets"])

	if req.PolicyType != "" {
		if req.PolicyType, err = enumFlag("type", req.PolicyType, policyTypes...); err != nil {
			return err
		}
	}

	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.PolicyText) == "" {
		return clierr.Usage("a policy needs a name and a policy text").WithHint("pass --name and --text-file, or -f <body.json>")
	}

	broad, err := lintGate(f, req.PolicyText, noLint, allowBroad)
	if err != nil {
		return err
	}

	if id, ierr := policyIDByName(f, req.Name); ierr != nil {
		return ierr
	} else if id != "" {
		return clierr.Conflict("a policy named %q already exists", clierr.Sanitize(req.Name)).
			WithDetails(map[string]any{"id": id}).
			WithHint("change it with 'gctl ai authz policy update " + hintID(id, "<id from error.details>") + "'")
	}

	tier := cmdmeta.TierWrite
	plan := newPlan(f, cmd, tier)
	plan.Add(aicmd.PlanItem{Action: "create", Method: http.MethodPost, Path: planPath("policies"), Kind: "AuthzPolicy", ID: req.Name, BodyDigest: aicmd.BodyDigest(req)})

	var missing []string

	if deploy {
		missing = planCreateDeploy(f, plan, req)
	}

	if broad {
		plan.Tier = cmdmeta.TierDangerous
		plan.Note("the policy is an unconditional permit (GAPL-010), allowed by --allow-broad-permit")
	}

	if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
		return ierr
	}

	created, err := f.AI().CreateAuthzPolicy(req)
	if err != nil {
		return err
	}

	id := str(object(created), "id")
	want := statusDraft
	status := "created"

	var extra map[string]any

	if deploy {
		if _, err := f.AI().DeployAuthzPolicy(id); err != nil {
			return err
		}

		want, status = statusDeployed, "deployed"
		extra = warnUnserved(f, missing)
	}

	return policyReadBack(f, id, status, "status", want, extra)
}

// planCreateDeploy adds the deploy of create --deploy to the plan and
// returns the targets no PDP serves.
func planCreateDeploy(f *factory.Factory, plan *aicmd.Plan, req gamma.AuthzPolicyCreate) []string {
	plan.Tier = cmdmeta.TierDangerous
	plan.Add(aicmd.PlanItem{Action: "deploy", Method: http.MethodPost, Path: planPath("policies", "<new id>", "deploy"), Kind: "AuthzPolicy", ID: req.Name})
	plan.Note("--deploy publishes the policy to its PDPs: enforcement changes once the PDP commits (about 12-30 s)")

	missing := unservedTargets(f, map[string]any{"targets": req.Targets})
	if len(missing) > 0 {
		plan.Note(unservedNote(missing))
	}

	plan.Note(commitNote)

	return missing
}

// policyReadBack reads the policy after a write, checks one field and
// prints the observed state.
func policyReadBack(f *factory.Factory, id, status, field, want string, extra map[string]any) error {
	raw, err := f.AI().GetAuthzPolicy(id)
	if err != nil {
		return err
	}

	obs := object(raw)
	if got := str(obs, field); got != want {
		return readBackMismatch("policy "+field, want, got)
	}

	fields := map[string]any{
		"name": str(obs, "name"), "policyStatus": str(obs, "status"), "policyType": str(obs, "policyType"), "entityId": str(obs, "entityId"),
	}
	for k, v := range extra {
		fields[k] = v
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: status, Target: targetPtr(f), Fields: fields})
}

func targetPtr(f *factory.Factory) *aicmd.Target {
	t := aicmd.TargetOf(f)

	return &t
}

// policyIDByName returns the id of the policy with that name, or "".
func policyIDByName(f *factory.Factory, name string) (string, error) {
	all, err := f.AI().ListAuthzPolicies(gamma.ListOpts{All: true}, "")
	if err != nil {
		return "", err
	}

	for _, raw := range all.Items {
		if m := object(raw); str(m, "name") == name {
			return str(m, "id"), nil
		}
	}

	return "", nil
}

func newPolicyUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		in                 policyInput
		noLint, allowBroad bool
		opts               aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a GAPL policy",
		Long: "Change the name, text or targets of a GAPL policy (read, merge, then a full PUT). Updating a DEPLOYED " +
			"policy changes enforcement at once, so it is dangerous, as is --allow-broad-permit. Nothing changes " +
			"(and nothing is sent) when the result equals the stored policy. The policy type is fixed at creation.",
		Example: `  gctl ai authz policy update 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --text-file policy.gapl
  gctl ai authz policy update 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --target my-pdp --dry-run -o json`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPolicyUpdate(f, cmd, args[0], in, noLint, allowBroad, opts)
		},
	}

	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body: any of name, policyText, targets")
	cmd.Flags().StringVar(&in.name, "name", "", "New policy name")
	in.addTextFlags(cmd)
	cmd.Flags().BoolVar(&in.clearTargets, "clear-targets", false, "Remove every target")
	cmd.Flags().BoolVar(&noLint, "no-lint", false, "Skip the GAPL lint rules (GAPL-010 still applies)")
	cmd.Flags().BoolVar(&allowBroad, "allow-broad-permit", false, "Allow an unconditional permit (dangerous)")

	return write(cmd, &opts, cmdmeta.TierDangerous)
}

func runPolicyUpdate(f *factory.Factory, cmd *cobra.Command, id string, in policyInput, noLint, allowBroad bool, opts aicmd.ConfirmOpts) error {
	body, err := in.load(f, cmd)
	if err != nil {
		return err
	}

	if _, ok := body["policyType"]; ok {
		return clierr.Usage("the policy type is fixed at creation")
	}

	before, err := f.AI().GetAuthzPolicy(id)
	if err != nil {
		return err
	}

	cur := object(before)
	plan := newPlan(f, cmd, cmdmeta.TierWrite)

	patch, changed, err := policyChanges(f, plan, cur, body, noLint, allowBroad)
	if err != nil {
		return err
	}

	if len(changed) > 0 {
		if str(cur, "status") == statusDeployed {
			plan.Tier = cmdmeta.TierDangerous
			plan.Note("the policy is DEPLOYED: the change is enforced as soon as the PDP commits")
		}

		plan.Add(aicmd.PlanItem{Action: "update", Method: http.MethodPut, Path: planPath("policies", "="+id), Kind: "AuthzPolicy", ID: id,
			Description: "change " + strings.Join(changed, ", "), BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(body)})
	}

	if len(changed) == 0 && !opts.DryRun {
		return policyUnchanged(f, id, cur)
	}

	if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
		return ierr
	}

	if _, ierr := f.AI().UpdateAuthzPolicy(id, patch); ierr != nil {
		return ierr
	}

	after, err := f.AI().GetAuthzPolicy(id)
	if err != nil {
		return err
	}

	obs := object(after)
	if err := checkPolicyPatch(obs, patch); err != nil {
		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "updated", Target: targetPtr(f), Fields: map[string]any{
		"name": str(obs, "name"), "policyStatus": str(obs, "status"), "changed": changed,
	}})
}

func policyUnchanged(f *factory.Factory, id string, cur map[string]any) error {
	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "unchanged", Target: targetPtr(f), Fields: map[string]any{
		"name": str(cur, "name"), "policyStatus": str(cur, "status"),
	}})
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)

	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// policyTransition is deploy or disable: a POST that moves the policy to
// a status, skipped when it is there already.
type policyTransition struct {
	verb, status, want string
	call               func(f *factory.Factory, id string) ([]byte, error)
	notes              func(f *factory.Factory, cur map[string]any) []string
	// after, when set, runs after the transition's read-back succeeded
	// and returns extra output fields.
	after func(f *factory.Factory, cur map[string]any) map[string]any
	// refuse, when set, stops a transition the server would refuse
	// before the plan (exit 6, nothing sent).
	refuse func(id string, cur map[string]any) error
}

func newPolicyTransitionCmd(f *factory.Factory, t policyTransition, use, short, long, example string) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Long:    long,
		Example: example,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetAuthzPolicy(id)
			if err != nil {
				return err
			}

			cur := object(before)
			if str(cur, "status") == t.want && !opts.DryRun {
				return policyUnchanged(f, id, cur)
			}

			if t.refuse != nil {
				if err := t.refuse(id, cur); err != nil {
					return err
				}
			}

			plan := newPlan(f, cmd, cmdmeta.TierDangerous)
			if str(cur, "status") != t.want {
				plan.Add(aicmd.PlanItem{Action: t.verb, Method: http.MethodPost, Path: planPath("policies", "="+id, t.verb), Kind: "AuthzPolicy",
					ID: id, Description: str(cur, "status") + " -> " + t.want, BeforeDigest: aicmd.BeforeDigest(before)})
			}

			for _, n := range t.notes(f, cur) {
				plan.Note(n)
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if _, err := t.call(f, id); err != nil {
				return err
			}

			var extra map[string]any
			if t.after != nil {
				extra = t.after(f, cur)
			}

			return policyReadBack(f, id, t.status, "status", t.want, extra)
		},
	}

	return dangerous(cmd, &opts)
}

func newPolicyDeployCmd(f *factory.Factory) *cobra.Command {
	return newPolicyTransitionCmd(f, policyTransition{
		verb: "deploy", status: "deployed", want: statusDeployed,
		call: func(f *factory.Factory, id string) ([]byte, error) { return f.AI().DeployAuthzPolicy(id) },
		notes: func(f *factory.Factory, cur map[string]any) []string {
			n := []string{"deploying publishes the policy to its PDPs: enforcement changes once the PDP commits (about 12-30 s)"}
			if fs := lintStored(f, str(cur, "policyText")); gapl.HasErrors(fs) {
				n = append(n, "the stored text has GAPL lint errors: run 'gctl ai authz lint --policy "+str(cur, "id")+"'")
			}

			if missing := unservedTargets(f, cur); len(missing) > 0 {
				n = append(n, unservedNote(missing))
			}

			return append(n, commitNote)
		},
		after: func(f *factory.Factory, cur map[string]any) map[string]any {
			return warnUnserved(f, unservedTargets(f, cur))
		},
	}, "deploy <id>", "Deploy a GAPL policy",
		"Deploy a GAPL policy to its PDPs (DRAFT or DISABLED -> DEPLOYED). Dangerous: it changes enforcement. "+
			"A policy that is DEPLOYED already is reported as unchanged and nothing is sent. When no PDP serves one of "+
			"the policy's targets (a fresh install has no PDP, not even for 'default'), the plan says so and the deploy "+
			"warns \"deployed but not enforced\" and reports enforced: false and unservedTargets; create the PDP with "+
			"'gctl ai authz pdp create --name default --target-pdp-id default'. gctl cannot see when a gateway's PDP "+
			"commits the new generation; a gateway needs Gamma enabled (gravitee_gamma_enabled=true) to run a PDP.",
		`  gctl ai authz policy deploy 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --dry-run -o json
  gctl ai authz policy deploy 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --confirm <token>`)
}

func newPolicyDisableCmd(f *factory.Factory) *cobra.Command {
	return newPolicyTransitionCmd(f, policyTransition{
		verb: "disable", status: "disabled", want: statusDisabled,
		call: func(f *factory.Factory, id string) ([]byte, error) { return f.AI().DisableAuthzPolicy(id) },
		notes: func(_ *factory.Factory, cur map[string]any) []string {
			if strings.HasPrefix(strings.TrimSpace(stripAnnotations(str(cur, "policyText"))), "forbid") {
				return []string{"this is a forbid policy: disabling it can OPEN access"}
			}

			return []string{"disabling a policy changes enforcement once the PDP commits"}
		},
		refuse: func(id string, cur map[string]any) error {
			// The server answers 409 InvalidStatusTransition for a DRAFT:
			// refuse before the plan.
			if str(cur, "status") != statusDraft {
				return nil
			}

			return clierr.Conflict("policy %s is DRAFT: only a DEPLOYED policy can be disabled", clierr.Sanitize(id)).
				WithHint("a DRAFT policy is not enforced; remove it with 'gctl ai authz policy delete " + hintID(id, "<id>") + "'")
		},
	}, "disable <id>", "Disable a GAPL policy",
		"Disable a GAPL policy (DEPLOYED -> DISABLED). Dangerous: disabling a forbid policy can open access. A "+
			"policy that is DISABLED already is reported as unchanged and nothing is sent; a DRAFT policy exits 6 "+
			"(the server refuses that transition).",
		`  gctl ai authz policy disable 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --dry-run -o json
  gctl ai authz policy disable 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --confirm <token>`)
}

// stripAnnotations drops leading comment lines and @annotations.
func stripAnnotations(text string) string {
	var kept []string

	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "@") {
			continue
		}

		kept = append(kept, t)
	}

	return strings.Join(kept, "\n")
}

func newPolicyDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a GAPL policy",
		Long:  "Delete a GAPL policy. Dangerous: deleting a DEPLOYED policy changes enforcement. A missing policy exits 5.",
		Example: `  gctl ai authz policy delete 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --dry-run -o json
  gctl ai authz policy delete 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetAuthzPolicy(id)
			if err != nil {
				return err
			}

			cur := object(before)
			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{
				Action: "delete", Method: http.MethodDelete, Path: planPath("policies", "="+id), Kind: "AuthzPolicy", ID: id,
				Description: str(cur, "name") + " (" + str(cur, "status") + ")", BeforeDigest: aicmd.BeforeDigest(before),
			})

			if str(cur, "status") == statusDeployed {
				plan.Note("the policy is DEPLOYED: deleting it changes enforcement once the PDP commits")
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if err := f.AI().DeleteAuthzPolicy(id); err != nil {
				return err
			}

			return expectGone(f, id, func() error { _, err := f.AI().GetAuthzPolicy(id); return err }, map[string]any{"name": str(cur, "name")})
		},
	}

	return dangerous(cmd, &opts)
}

// expectGone reads an object back after a delete: it must be 404.
func expectGone(f *factory.Factory, id string, get func() error, fields map[string]any) error {
	err := get()

	switch {
	case err == nil:
		return readBackMismatch("the object", "gone (404)", "still present")
	case !isNotFound(err):
		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "deleted", Target: targetPtr(f), Fields: fields})
}

// policyChanges compares the wanted fields with the stored policy, lints a
// new text, and escalates the plan for a broad permit.
func policyChanges(f *factory.Factory, plan *aicmd.Plan, cur, body map[string]any, noLint, allowBroad bool) (gamma.AuthzPolicyPatch, []string, error) {
	var (
		patch   gamma.AuthzPolicyPatch
		changed []string
	)

	if v, ok := body["name"].(string); ok && v != str(cur, "name") {
		patch.Name = &v
		changed = append(changed, "name")
	}

	if v, ok := body["policyText"].(string); ok && v != str(cur, "policyText") {
		broad, err := lintGate(f, v, noLint, allowBroad)
		if err != nil {
			return patch, nil, err
		}

		if broad {
			plan.Tier = cmdmeta.TierDangerous
			plan.Note("the new text is an unconditional permit (GAPL-010), allowed by --allow-broad-permit")
		}

		patch.PolicyText = &v
		changed = append(changed, "policyText")
	}

	if v, ok := stringList(body["targets"]); ok {
		if curT, _ := stringList(cur["targets"]); !sameSet(v, curT) {
			patch.Targets = &v
			changed = append(changed, "targets")
		}
	}

	return patch, changed, nil
}

// checkPolicyPatch compares the read-back with what the patch wrote.
func checkPolicyPatch(obs map[string]any, patch gamma.AuthzPolicyPatch) error {
	if patch.Name != nil && str(obs, "name") != *patch.Name {
		return readBackMismatch("policy name", *patch.Name, str(obs, "name"))
	}

	if patch.PolicyText != nil && str(obs, "policyText") != *patch.PolicyText {
		return readBackMismatch("policy text", "the new text", "different text")
	}

	if patch.Targets != nil {
		if got, _ := stringList(obs["targets"]); !sameSet(got, *patch.Targets) {
			return readBackMismatch("policy targets", strings.Join(*patch.Targets, ","), strings.Join(got, ","))
		}
	}

	return nil
}
