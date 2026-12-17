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

package portal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// maxFormFileBytes caps a -f form file.
const maxFormFileBytes = 1 << 20

func commandPath(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
}

// v2Path builds a management v2 path of the context's org and env, for the
// plan (the service builds the same path for the call).
func v2Path(f *factory.Factory, lits []string, ids ...string) string {
	p := client.NewPath("/management/v2/organizations").ID(f.Resolved.Org).Lit("environments").ID(f.Resolved.Env)

	for i, l := range lits {
		p = p.Lit(l)
		if i < len(ids) {
			p = p.ID(ids[i])
		}
	}

	path, err := p.Build()
	if err != nil {
		return ""
	}

	return path
}

func decodeMap(body []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return map[string]any{}
	}

	return m
}

// confirmAndRun asks for confirmation (SEC-05) and reports whether to run.
func confirmAndRun(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan) (bool, error) {
	return aicmd.Confirm(f, opts, plan)
}

type navAddOpts struct {
	confirm    aicmd.ConfirmOpts
	api        string
	parent     string
	title      string
	area       string
	visibility string
	categories []string
}

func newNavAddAPICmd(f *factory.Factory) *cobra.Command {
	opts := &navAddOpts{}

	cmd := &cobra.Command{
		Use:   "add-api <portalId>",
		Short: "Publish an API in a developer portal navigation",
		Long: `Add an API navigation item to a portal (T6: it publishes an AI proxy to the developer portal).
The item is created unpublished (server rule). The title defaults to the API's name. --parent is required:
the server refuses an API item at the root ("The parentId field is required"), so pick a FOLDER item,
for example the portal's "APIs" folder, from 'gctl ai portal nav list <portalId>'.`,
		Example: `gctl ai portal nav list DEFAULT -o json
gctl ai portal nav add-api DEFAULT --api 6c530064-0b2c-4004-9300-640b2ca00499 --parent 00f8c9e7-78fc-4907-b8c9-e778fc790750 --dry-run
gctl ai portal nav add-api DEFAULT --api 6c530064-0b2c-4004-9300-640b2ca00499 --parent 00f8c9e7-78fc-4907-b8c9-e778fc790750 --title "Support LLM"`,
		Args: aicmd.ExactArgs("portalId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runNavAdd(f, cmd, opts, args[0])
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmd.Flags().StringVar(&opts.api, "api", "", "Id of the API to publish (required)")
	cmd.Flags().StringVar(&opts.parent, "parent", "", "Parent FOLDER navigation item id (required; see 'portal nav list')")
	cmd.Flags().StringVar(&opts.title, "title", "", "Navigation title (default: the API name)")
	cmd.Flags().StringVar(&opts.area, "area", "TOP_NAVBAR", "Portal area: TOP_NAVBAR or HOMEPAGE")
	cmd.Flags().StringVar(&opts.visibility, "visibility", "PUBLIC", "PUBLIC or PRIVATE")
	cmd.Flags().StringArrayVar(&opts.categories, "category", nil, "Portal category id (repeatable)")
	_ = cmd.MarkFlagRequired("api")
	cmdmeta.FlagEnum(cmd, "area", "TOP_NAVBAR", "HOMEPAGE")
	cmdmeta.FlagEnum(cmd, "visibility", "PUBLIC", "PRIVATE")

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func navBody(opts *navAddOpts) (map[string]any, error) {
	if opts.area != "TOP_NAVBAR" && opts.area != "HOMEPAGE" {
		return nil, clierr.Usage("--area must be TOP_NAVBAR or HOMEPAGE")
	}

	if opts.visibility != "PUBLIC" && opts.visibility != "PRIVATE" {
		return nil, clierr.Usage("--visibility must be PUBLIC or PRIVATE")
	}

	if err := client.ValidateID(opts.api); err != nil {
		return nil, clierr.Usage("invalid --api id")
	}

	// The server refuses an API item without a parent (400 "The parentId
	// field is required and cannot be blank", portals 4.14.3): refused here,
	// before any request.
	if opts.parent == "" {
		return nil, clierr.Usage("--parent is required: the server refuses an API item at the root of the navigation").
			WithHint("pick a FOLDER id from 'gctl ai portal nav list <portalId>' (for example the \"APIs\" folder)")
	}

	if err := client.ValidateUUID(opts.parent); err != nil {
		return nil, clierr.Usage("--parent must be a navigation item UUID")
	}

	body := map[string]any{"type": "API", "apiId": opts.api, "area": opts.area, "visibility": opts.visibility, "parentId": opts.parent}

	if len(opts.categories) > 0 {
		cats := make([]any, 0, len(opts.categories))
		for _, c := range opts.categories {
			if err := client.ValidateUUID(c); err != nil {
				return nil, clierr.Usage("--category must be a category UUID")
			}

			cats = append(cats, c)
		}

		body["categoryIds"] = cats
	}

	return body, nil
}

func runNavAdd(f *factory.Factory, cmd *cobra.Command, opts *navAddOpts, portalID string) error {
	body, err := navBody(opts)
	if err != nil {
		return err
	}

	if err = client.ValidateID(portalID); err != nil {
		return clierr.Usage("invalid portal id")
	}

	svc := f.AI()

	api, err := svc.APIDefinition(opts.api)
	if err != nil {
		return err
	}

	title := opts.title
	if title == "" {
		title, _ = decodeMap(api)["name"].(string)
	}

	if title == "" {
		return clierr.Usage("the API has no name: pass --title")
	}

	body["title"] = title

	plan := aicmd.NewPlan(commandPath(cmd), cmdmeta.TierWrite, aicmd.TargetOf(f))
	plan.Add(aicmd.PlanItem{Action: "add-api", Method: "POST", Path: v2Path(f, []string{"portals", "navigation-items"}, portalID),
		Kind: "PortalNavigationItem", ID: opts.api, BodyDigest: aicmd.BodyDigest(body),
		Description: "publishes the API in the portal navigation (created unpublished)"})

	proceed, err := confirmAndRun(f, opts.confirm, plan)
	if err != nil || !proceed {
		return err
	}

	resp, err := svc.AddPortalNavItem(portalID, body)
	if err != nil {
		return err
	}

	item := decodeMap(resp)
	id, _ := item["id"].(string)

	// Portals 4.14.3 names an API item after the API whatever title is sent
	// (drift check, scratch stack): say so instead of implying --title won.
	if got, _ := item["title"].(string); opts.title != "" && got != "" && got != opts.title {
		aicmd.NewPrinter(f).Warn("the server named the item %q (the API name); --title was not applied", got)
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "added", Target: &plan.Target, Fields: map[string]any{
		"apiId": item["apiId"], "title": item["title"], "published": item["published"], "area": item["area"],
	}})
}

func newNavRemoveCmd(f *factory.Factory) *cobra.Command {
	opts := &aicmd.ConfirmOpts{}

	cmd := &cobra.Command{
		Use:     "remove <portalId> <navId>",
		Short:   "Remove a portal navigation item",
		Example: "gctl ai portal nav remove DEFAULT 00f8c9e7-78fc-4907-b8c9-e778fc790750 --dry-run",
		Args:    aicmd.ExactArgs("portalId", "navId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runNavRemove(f, cmd, *opts, args[0], args[1])
		},
	}

	aicmd.AddConfirmFlags(cmd, opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func findNav(f *factory.Factory, portalID, navID string) (json.RawMessage, error) {
	items, err := f.AI().ListPortalNav(portalID, "")
	if err != nil {
		return nil, err
	}

	for _, raw := range items {
		if id, _ := decodeMap(raw)["id"].(string); id == navID {
			return raw, nil
		}
	}

	return nil, nil
}

func runNavRemove(f *factory.Factory, cmd *cobra.Command, opts aicmd.ConfirmOpts, portalID, navID string) error {
	if err := client.ValidateUUID(navID); err != nil {
		return clierr.Usage("the navigation item id must be a UUID")
	}

	before, err := findNav(f, portalID, navID)
	if err != nil {
		return err
	}

	if before == nil {
		return clierr.NotFound("navigation item %s not found in portal %s", navID, clierr.Sanitize(portalID))
	}

	plan := aicmd.NewPlan(commandPath(cmd), cmdmeta.TierDangerous, aicmd.TargetOf(f))
	plan.Add(aicmd.PlanItem{Action: "remove", Method: "DELETE",
		Path: v2Path(f, []string{"portals", "navigation-items"}, portalID, navID), Kind: "PortalNavigationItem",
		ID: navID, BeforeDigest: aicmd.BeforeDigest(before), Description: "removes the item and its children from the portal"})

	proceed, err := confirmAndRun(f, opts, plan)
	if err != nil || !proceed {
		return err
	}

	if err = f.AI().RemovePortalNavItem(portalID, navID); err != nil {
		return err
	}

	after, err := findNav(f, portalID, navID)
	if err != nil {
		return err
	}

	if after != nil {
		return clierr.Conflict("the navigation item is still present after the delete")
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: navID, Status: "removed", Target: &plan.Target,
		Fields: map[string]any{"present": false}})
}

// readFormFile reads a subscription form from a JSON or YAML file (or -):
// {name, gmdContent, apiIds}.
func readFormFile(f *factory.Factory, path string) (map[string]any, error) {
	r := f.IOStreams.In

	if path != "-" {
		fd, err := os.Open(path) //nolint:gosec // the user names the form file
		if err != nil {
			return nil, clierr.Usage("cannot read %s", path)
		}
		defer fd.Close()

		r = fd
	}

	data, err := io.ReadAll(io.LimitReader(r, maxFormFileBytes+1))
	if err != nil || len(data) > maxFormFileBytes {
		return nil, clierr.Usage("the form file is unreadable or over 1 MiB")
	}

	var raw any
	if err = yaml.Unmarshal(data, &raw); err != nil {
		return nil, clierr.Usage("the form file is not valid YAML or JSON")
	}

	enc, err := json.Marshal(raw)
	if err != nil {
		return nil, clierr.Usage("the form file must be a mapping")
	}

	m := decodeMap(enc)
	if name, _ := m["name"].(string); name == "" {
		return nil, clierr.Usage("the form needs a name")
	}

	if gmd, _ := m["gmdContent"].(string); gmd == "" {
		return nil, clierr.Usage("the form needs gmdContent")
	}

	body := map[string]any{"name": m["name"], "gmdContent": m["gmdContent"]}
	if ids, ok := m["apiIds"]; ok {
		body["apiIds"] = ids
	}

	return body, nil
}

type formWriteOpts struct {
	confirm aicmd.ConfirmOpts
	file    string
}

func newFormCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &formWriteOpts{}

	cmd := &cobra.Command{
		Use:   "create -f <file>",
		Short: "Create a subscription form",
		Long: `Add a form to the environment's catalog from a JSON or YAML file {name, gmdContent, apiIds}.
The form is created disabled (server rule); 'subscription-form enable' shows it to consumers.`,
		Example: "gctl ai portal subscription-form create -f form.yaml",
		Args:    aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runFormCreate(f, cmd, opts)
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmd.Flags().StringVarP(&opts.file, "filename", "f", "", "Form file (JSON or YAML; - for stdin)")
	_ = cmd.MarkFlagRequired("filename")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func runFormCreate(f *factory.Factory, cmd *cobra.Command, opts *formWriteOpts) error {
	body, err := readFormFile(f, opts.file)
	if err != nil {
		return err
	}

	plan := aicmd.NewPlan(commandPath(cmd), cmdmeta.TierWrite, aicmd.TargetOf(f))
	plan.Add(aicmd.PlanItem{Action: "create", Method: "POST", Path: v2Path(f, []string{"subscription-forms"}),
		Kind: "SubscriptionForm", BodyDigest: aicmd.BodyDigest(body), Description: "created disabled"})

	proceed, err := confirmAndRun(f, opts.confirm, plan)
	if err != nil || !proceed {
		return err
	}

	resp, err := f.AI().CreateSubscriptionForm(body)
	if err != nil {
		return err
	}

	id, _ := decodeMap(resp)["id"].(string)

	return printFormAction(f, plan, id, "created")
}

// printFormAction reads the form back and reports the observed state.
func printFormAction(f *factory.Factory, plan *aicmd.Plan, id, status string) error {
	if client.ValidateUUID(id) != nil {
		return clierr.New(clierr.CodeError, "the server answer has no valid form id")
	}

	after, err := f.AI().GetSubscriptionForm(id)
	if err != nil {
		return err
	}

	m := decodeMap(after)

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: status, Target: &plan.Target, Fields: map[string]any{
		"name": m["name"], "enabled": m["enabled"], "apiIds": m["apiIds"],
	}})
}

func newFormUpdateCmd(f *factory.Factory) *cobra.Command {
	opts := &formWriteOpts{}

	cmd := &cobra.Command{
		Use:   "update <id> -f <file>",
		Short: "Update a subscription form",
		Long: `Replace a form's name, definition and API mapping from a file. When the file has no apiIds, the
form keeps its current APIs (the server would otherwise unmap every API). The enabled state is
unchanged.`,
		Example: "gctl ai portal subscription-form update 550e8400-e29b-41d4-a716-446655440000 -f form.yaml",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFormUpdate(f, cmd, opts, args[0])
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmd.Flags().StringVarP(&opts.file, "filename", "f", "", "Form file (JSON or YAML; - for stdin)")
	_ = cmd.MarkFlagRequired("filename")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func runFormUpdate(f *factory.Factory, cmd *cobra.Command, opts *formWriteOpts, id string) error {
	if err := client.ValidateUUID(id); err != nil {
		return clierr.Usage("the subscription form id must be a UUID")
	}

	body, err := readFormFile(f, opts.file)
	if err != nil {
		return err
	}

	before, err := f.AI().GetSubscriptionForm(id)
	if err != nil {
		return err
	}

	if _, ok := body["apiIds"]; !ok {
		ids, _ := decodeMap(before)["apiIds"].([]any)
		if ids == nil {
			ids = []any{}
		}

		body["apiIds"] = ids
	}

	plan := aicmd.NewPlan(commandPath(cmd), cmdmeta.TierWrite, aicmd.TargetOf(f))

	// The stored form already holds the file: nothing is sent.
	if formHolds(decodeMap(before), body) {
		return printFormAction(f, plan, id, "unchanged")
	}

	plan.Add(aicmd.PlanItem{Action: "update", Method: "PUT", Path: v2Path(f, []string{"subscription-forms"}, id),
		Kind: "SubscriptionForm", ID: id, BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(body)})

	proceed, err := confirmAndRun(f, opts.confirm, plan)
	if err != nil || !proceed {
		return err
	}

	if _, err = f.AI().UpdateSubscriptionForm(id, body); err != nil {
		return err
	}

	after, err := f.AI().GetSubscriptionForm(id)
	if err != nil {
		return err
	}

	if !formHolds(decodeMap(after), body) {
		return clierr.Conflict("read-back of subscription form %s differs from the file", id)
	}

	return printFormAction(f, plan, id, "updated")
}

// formHolds reports whether the stored form has every field of body, with
// apiIds compared as a set (the server does not keep their order).
func formHolds(stored, body map[string]any) bool {
	for k, v := range body {
		if k == "apiIds" {
			if !sameIDSet(stored[k], v) {
				return false
			}

			continue
		}

		if !reflect.DeepEqual(stored[k], v) {
			return false
		}
	}

	return true
}

func sameIDSet(a, b any) bool {
	as, _ := a.([]any)
	bs, _ := b.([]any)

	if len(as) != len(bs) {
		return false
	}

	left := map[string]int{}
	for _, x := range as {
		left[fmt.Sprint(x)]++
	}

	for _, x := range bs {
		k := fmt.Sprint(x)
		if left[k] == 0 {
			return false
		}

		left[k]--
	}

	return true
}

func newFormEnableCmd(f *factory.Factory, enable bool) *cobra.Command {
	opts := &aicmd.ConfirmOpts{}

	verb, short := "enable", "Enable a subscription form"
	if !enable {
		verb, short = "disable", "Disable a subscription form"
	}

	cmd := &cobra.Command{
		Use:     verb + " <id>",
		Short:   short,
		Example: "gctl ai portal subscription-form " + verb + " 550e8400-e29b-41d4-a716-446655440000 --dry-run",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFormEnable(f, cmd, *opts, args[0], enable)
		},
	}

	aicmd.AddConfirmFlags(cmd, opts)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	if enable {
		// T6: it shows the form to API consumers in the developer portal.
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
		cmdmeta.SecurityRelevant(cmd)
	} else {
		// T2: turning a control off.
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.Idempotent(cmd, true)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func runFormEnable(f *factory.Factory, cmd *cobra.Command, opts aicmd.ConfirmOpts, id string, enable bool) error {
	if err := client.ValidateUUID(id); err != nil {
		return clierr.Usage("the subscription form id must be a UUID")
	}

	before, err := f.AI().GetSubscriptionForm(id)
	if err != nil {
		return err
	}

	action, tier := "_enable", cmdmeta.TierWrite
	if !enable {
		action, tier = "_disable", cmdmeta.TierDangerous
	}

	plan := aicmd.NewPlan(commandPath(cmd), tier, aicmd.TargetOf(f))

	// Already in the asked state: nothing is sent (and nothing to confirm).
	if got, _ := decodeMap(before)["enabled"].(bool); got == enable {
		return printFormAction(f, plan, id, "unchanged")
	}

	plan.Add(aicmd.PlanItem{Action: strings.TrimPrefix(action, "_"), Method: "POST",
		Path: v2Path(f, []string{"subscription-forms", action}, id), Kind: "SubscriptionForm", ID: id,
		BeforeDigest: aicmd.BeforeDigest(before)})

	proceed, err := confirmAndRun(f, opts, plan)
	if err != nil || !proceed {
		return err
	}

	if _, err = f.AI().SetSubscriptionFormEnabled(id, enable); err != nil {
		return err
	}

	after, err := f.AI().GetSubscriptionForm(id)
	if err != nil {
		return err
	}

	if got, _ := decodeMap(after)["enabled"].(bool); got != enable {
		return clierr.Conflict("read-back shows enabled=%v after %s", got, strings.TrimPrefix(action, "_"))
	}

	return printFormAction(f, plan, id, strings.TrimPrefix(action, "_")+"d")
}

func newFormDeleteCmd(f *factory.Factory) *cobra.Command {
	opts := &aicmd.ConfirmOpts{}

	cmd := &cobra.Command{
		Use:     "delete <id>",
		Short:   "Delete a subscription form",
		Long:    "Remove a form from the catalog with its API mappings: its APIs then have no subscription form.",
		Example: "gctl ai portal subscription-form delete 550e8400-e29b-41d4-a716-446655440000 --dry-run",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFormDelete(f, cmd, *opts, args[0])
		},
	}

	aicmd.AddConfirmFlags(cmd, opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func runFormDelete(f *factory.Factory, cmd *cobra.Command, opts aicmd.ConfirmOpts, id string) error {
	if err := client.ValidateUUID(id); err != nil {
		return clierr.Usage("the subscription form id must be a UUID")
	}

	before, err := f.AI().GetSubscriptionForm(id)
	if err != nil {
		return err
	}

	plan := aicmd.NewPlan(commandPath(cmd), cmdmeta.TierDangerous, aicmd.TargetOf(f))
	plan.Add(aicmd.PlanItem{Action: "delete", Method: "DELETE", Path: v2Path(f, []string{"subscription-forms"}, id),
		Kind: "SubscriptionForm", ID: id, BeforeDigest: aicmd.BeforeDigest(before),
		Description: "its APIs no longer have a subscription form"})

	proceed, err := confirmAndRun(f, opts, plan)
	if err != nil || !proceed {
		return err
	}

	if err = f.AI().DeleteSubscriptionForm(id); err != nil {
		return err
	}

	_, err = f.AI().GetSubscriptionForm(id)
	if err == nil {
		return clierr.Conflict("the form is still readable after the delete")
	}

	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 404 {
		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "deleted", Target: &plan.Target,
		Fields: map[string]any{"present": false}})
}
