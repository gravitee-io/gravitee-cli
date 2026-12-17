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
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

func newPdpGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("pdp", "Manage policy decision points", "pdps")
	aicmd.ROHelp(cmd, "Browse policy decision points", "")

	endpoint := aicmd.GroupCmd("endpoint", "Manage PDP decision endpoints", "endpoints")
	aicmd.ROHelp(endpoint, "Browse PDP decision endpoints", "")
	endpoint.AddCommand(newPdpEndpointListCmd(f), newPdpEndpointAddCmd(f), newPdpEndpointRemoveCmd(f))

	cmd.AddCommand(newPdpListCmd(f), newPdpGetCmd(f), newPdpCreateCmd(f), newPdpDeleteCmd(f), newPdpSetStrictCmd(f),
		newPdpShardingTagsCmd(f), endpoint)

	return cmd
}

var pdpColumns = []aicmd.Column{
	col("name", "name"), col("status", "status"), col("strict", "strict"), col("target", "targetPdpId"), col("tag", "tag"), col("id", "id"),
}

func newPdpListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List PDPs",
		Long:    "List the policy decision points of the environment (the server returns them all at once).",
		Example: "  gctl ai authz pdp list\n  gctl ai authz pdp list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			page, err := f.AI().ListAuthzPDPs()
			if err != nil {
				return err
			}

			return printPage(f, page, "id", pdpColumns)
		},
	}

	return read(cmd)
}

var problemColumns = []aicmd.Column{
	col("kind", "kind"), col("name", "name"), col("target", "target"), col("message", "message"), col("id", "id"),
}

func newPdpGetCmd(f *factory.Factory) *cobra.Command {
	var (
		problems, draft bool
		po              aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show a PDP",
		Long: "Show a PDP. --problems lists what breaks its schema among stored objects (paged); --problems --draft " +
			"lists the problems of draft policies instead.",
		Example: `  gctl ai authz pdp get 870ceb01-a3be-4402-8a30-9f342083f6c1 -o json
  gctl ai authz pdp get 870ceb01-a3be-4402-8a30-9f342083f6c1 --problems
  gctl ai authz pdp get 870ceb01-a3be-4402-8a30-9f342083f6c1 --problems --draft -o json`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if draft && !problems {
				return clierr.Usage("--draft needs --problems")
			}

			if !problems {
				raw, err := f.AI().GetAuthzPDP(args[0])
				if err != nil {
					return err
				}

				return printDoc(f, raw, "id")
			}

			if draft {
				page, err := f.AI().AuthzPDPDraftPolicyProblems(args[0])
				if err != nil {
					return err
				}

				return printPage(f, page, "id", problemColumns)
			}

			opts, err := pageOpts(po)
			if err != nil {
				return err
			}

			page, err := f.AI().AuthzPDPSchemaProblems(args[0], opts)
			if err != nil {
				return err
			}

			return printPage(f, page, "id", problemColumns)
		},
	}

	cmd.Flags().BoolVar(&problems, "problems", false, "List the schema problems of the PDP")
	cmd.Flags().BoolVar(&draft, "draft", false, "With --problems: list the problems of draft policies")
	aicmd.AddPageFlags(cmd, &po)

	return read(cmd)
}

// pdpByName returns the stored PDP with that name, or nil.
func pdpByName(f *factory.Factory, name string) (map[string]any, error) {
	page, err := f.AI().ListAuthzPDPs()
	if err != nil {
		return nil, err
	}

	for _, raw := range page.Items {
		if m := object(raw); str(m, "name") == name {
			return m, nil
		}
	}

	return nil, nil
}

func newPdpCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		name, tag, target string
		strict            bool
		opts              aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a PDP",
		Long: "Create a policy decision point. Its targetPdpId and tag pair must be free; a PDP joining a " +
			"targetPdpId that has PDPs already takes their strict value. A PDP with the same name exits 6.",
		Example: `  gctl ai authz pdp create --name team-pdp --target-pdp-id team-pdp
  gctl ai authz pdp create --name team-pdp --target-pdp-id team-pdp --strict --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return clierr.Usage("--name is required")
			}

			if dup, err := pdpByName(f, name); err != nil {
				return err
			} else if dup != nil {
				return clierr.Conflict("a PDP named %q already exists", clierr.Sanitize(name)).
					WithDetails(map[string]any{"id": str(dup, "id")})
			}

			body := gamma.AuthzPDPCreate{Name: name, Tag: tag, TargetPdpID: target}
			if cmd.Flags().Changed("strict") {
				body.Strict = &strict
			}

			plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "create", Method: http.MethodPost, Path: planPath("pdps"),
				Kind: "AuthzPdp", ID: name, BodyDigest: aicmd.BodyDigest(body)})

			if strict {
				plan.Note("a strict PDP refuses entity and policy writes that break its schema")
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			created, err := f.AI().CreateAuthzPDP(body)
			if err != nil {
				return err
			}

			return pdpReadBack(f, str(object(created), "id"), "created", nil)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "PDP name (required)")
	cmd.Flags().StringVar(&target, "target-pdp-id", "", "Routing scope the PDP serves (policies and schemas target it)")
	cmd.Flags().StringVar(&tag, "tag", "", "Sharding tag of the gateways that serve it")
	cmd.Flags().BoolVar(&strict, "strict", false, "Check writes against the PDP's schema")

	return write(cmd, &opts, cmdmeta.TierWrite)
}

// pdpReadBack reads a PDP after a write; wantStrict, when set, must match.
func pdpReadBack(f *factory.Factory, id, status string, wantStrict *bool) error {
	raw, err := f.AI().GetAuthzPDP(id)
	if err != nil {
		return err
	}

	obs := object(raw)
	got, _ := obs["strict"].(bool)

	if wantStrict != nil && got != *wantStrict {
		return readBackMismatch("pdp strict", strconv.FormatBool(*wantStrict), strconv.FormatBool(got))
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: status, Target: targetPtr(f), Fields: map[string]any{
		"name": str(obs, "name"), "pdpStatus": str(obs, "status"), "strict": got, "targetPdpId": str(obs, "targetPdpId"),
	}})
}

func newPdpDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a PDP",
		Long: "Delete a PDP and its decision endpoints. The server refuses (exit 6) while a policy has the PDP as its " +
			"only target. The plan lists the endpoints and the policies that target the PDP. A missing PDP exits 5.",
		Example: `  gctl ai authz pdp delete 870ceb01-a3be-4402-8a30-9f342083f6c1 --dry-run -o json
  gctl ai authz pdp delete 870ceb01-a3be-4402-8a30-9f342083f6c1 --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetAuthzPDP(id)
			if err != nil {
				return err
			}

			cur := object(before)
			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "delete", Method: http.MethodDelete,
				Path: planPath("pdps", "="+id), Kind: "AuthzPdp", ID: id, Description: str(cur, "name"), BeforeDigest: aicmd.BeforeDigest(before)})

			if err := notePdpDependents(f, plan, id, str(cur, "targetPdpId")); err != nil {
				return err
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if err := f.AI().DeleteAuthzPDP(id); err != nil {
				return err
			}

			return expectGone(f, id, func() error { _, err := f.AI().GetAuthzPDP(id); return err }, map[string]any{"name": str(cur, "name")})
		},
	}

	return dangerous(cmd, &opts)
}

// notePdpDependents notes the endpoints removed with a PDP and the policies
// that target its scope.
func notePdpDependents(f *factory.Factory, plan *aicmd.Plan, id, target string) error {
	eps, err := f.AI().ListAuthzPDPEndpoints(id)
	if err != nil {
		return err
	}

	if n := len(eps.Items); n > 0 {
		plan.Note(fmt.Sprintf("%d decision endpoint(s) are removed with the PDP", n))
	}

	if target == "" {
		return nil
	}

	all, err := f.AI().ListAuthzPolicies(gamma.ListOpts{All: true}, "")
	if err != nil {
		return err
	}

	var names []string

	for _, raw := range all.Items {
		m := object(raw)
		if t, _ := stringList(m["targets"]); containsString(t, target) {
			names = append(names, str(m, "name"))
		}
	}

	if len(names) > 0 {
		plan.Note(fmt.Sprintf("%d policy(ies) target %s (%s): the server refuses the delete while it is their only target",
			len(names), target, strings.Join(names, ", ")))
	}

	return nil
}

func containsString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}

	return false
}

func newPdpSetStrictCmd(f *factory.Factory) *cobra.Command {
	var (
		strictF string
		opts    aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "set-strict <id>",
		Short: "Turn strict mode on or off for a PDP",
		Long: "Turn strict mode on (--strict=true) or off (--strict=false). The value applies to every PDP with the " +
			"same targetPdpId. Turning it off removes a protection, so --strict=false is dangerous. Nothing is " +
			"sent when the PDP already has the value.",
		Example: `  gctl ai authz pdp set-strict 870ceb01-a3be-4402-8a30-9f342083f6c1 --strict=true
  gctl ai authz pdp set-strict 870ceb01-a3be-4402-8a30-9f342083f6c1 --strict=false --dry-run -o json`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			strict, err := strconv.ParseBool(strictF)
			if err != nil {
				return clierr.Usage("--strict=true or --strict=false is required")
			}

			before, err := f.AI().GetAuthzPDP(id)
			if err != nil {
				return err
			}

			cur := object(before)
			curStrict, _ := cur["strict"].(bool)

			if curStrict == strict && !opts.DryRun {
				return pdpReadBack(f, id, "unchanged", &strict)
			}

			tier := cmdmeta.TierWrite
			if !strict {
				tier = cmdmeta.TierDangerous
			}

			plan := newPlan(f, cmd, tier)
			if curStrict != strict {
				plan.Add(aicmd.PlanItem{Action: "set-strict", Method: http.MethodPut, Path: planPath("pdps", "="+id, "strict"), Kind: "AuthzPdp",
					ID: id, Description: fmt.Sprintf("strict %t -> %t", curStrict, strict), BeforeDigest: aicmd.BeforeDigest(before)})
				plan.Note("strict applies to every PDP with targetPdpId " + str(cur, "targetPdpId"))
			}

			if !strict {
				plan.Note("turning strict off stops the PDP from refusing writes that break its schema")
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if _, err := f.AI().SetAuthzPDPStrict(id, strict); err != nil {
				return err
			}

			return pdpReadBack(f, id, "updated", &strict)
		},
	}

	cmd.Flags().StringVar(&strictF, "strict", "", "true or false (required)")

	return write(cmd, &opts, cmdmeta.TierDangerous)
}

func newPdpShardingTagsCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sharding-tags",
		Short: "List PDP sharding tags",
		Long: "List the sharding tag keys the caller may use for a PDP. Each item of the JSON output is {\"tag\": key}; " +
			"-o id prints the keys.",
		Example: "  gctl ai authz pdp sharding-tags\n  gctl ai authz pdp sharding-tags -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			page, err := f.AI().AuthzShardingTags()
			if err != nil {
				return err
			}

			items := make([]json.RawMessage, 0, len(page.Items))

			for _, raw := range page.Items {
				var tag string
				if json.Unmarshal(raw, &tag) != nil {
					continue
				}

				item, _ := json.Marshal(map[string]string{"tag": tag})
				items = append(items, item)
			}

			page.Items, page.PerPage, page.TotalCount = items, len(items), len(items)

			return printPage(f, page, "tag", []aicmd.Column{col("tag", "tag")})
		},
	}

	return read(cmd)
}

var endpointColumns = []aicmd.Column{
	col("name", "name"), col("path", "path"), col("well-known", "wellKnownPath"), col("target", "targetPdpId"), col("id", "id"),
}

func newPdpEndpointListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list <pdpId>",
		Short:   "List PDP decision endpoints",
		Long:    "List the AuthZEN decision endpoints a PDP answers on.",
		Example: "  gctl ai authz pdp endpoint list 870ceb01-a3be-4402-8a30-9f342083f6c1\n  gctl ai authz pdp endpoint list 870ceb01-a3be-4402-8a30-9f342083f6c1 -o json",
		Args:    aicmd.ExactArgs("pdpId"),
		RunE: func(_ *cobra.Command, args []string) error {
			page, err := f.AI().ListAuthzPDPEndpoints(args[0])
			if err != nil {
				return err
			}

			return printPage(f, page, "id", endpointColumns)
		},
	}

	return read(cmd)
}

func newPdpEndpointAddCmd(f *factory.Factory) *cobra.Command {
	var (
		path, name string
		opts       aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "add <pdpId>",
		Short: "Add a PDP decision endpoint",
		Long: "Expose an AuthZEN decision endpoint for a PDP (it grants callers a decision API, so it is " +
			"security-relevant). One endpoint per targetPdpId and tag: a second one exits 6.",
		Example: `  gctl ai authz pdp endpoint add 870ceb01-a3be-4402-8a30-9f342083f6c1 --path /team-decisions
  gctl ai authz pdp endpoint add 870ceb01-a3be-4402-8a30-9f342083f6c1 --path /team-decisions --name team --dry-run -o json`,
		Args: aicmd.ExactArgs("pdpId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			pdpID := args[0]
			if strings.TrimSpace(path) == "" {
				return clierr.Usage("--path is required")
			}

			if _, err := f.AI().GetAuthzPDP(pdpID); err != nil {
				return err
			}

			// The server keeps one endpoint per targetPdpId and tag (409
			// EndpointAlreadyExists, spikes SB-AZ-2): refuse before the write.
			existing, lerr := f.AI().ListAuthzPDPEndpoints(pdpID)
			if lerr != nil {
				return lerr
			}

			if len(existing.Items) > 0 {
				ep := object(existing.Items[0])

				return clierr.Conflict("the PDP already has a decision endpoint; a PDP takes one per targetPdpId and tag").
					WithDetails(map[string]any{"endpointId": str(ep, "id"), "path": str(ep, "path")}).
					WithHint("see it with 'gctl ai authz pdp endpoint list <pdpId>'; remove it first to change the path")
			}

			body := gamma.AuthzEndpointCreate{Path: path, Name: name}
			plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "create", Method: http.MethodPost,
				Path: planPath("pdps", "="+pdpID, "endpoints"), Kind: "AuthzEndpoint", ID: path, BodyDigest: aicmd.BodyDigest(body)})
			plan.Note("the endpoint answers AuthZEN decision requests for the PDP")

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			created, err := f.AI().AddAuthzPDPEndpoint(pdpID, body)
			if err != nil {
				return err
			}

			id := str(object(created), "id")

			page, err := f.AI().ListAuthzPDPEndpoints(pdpID)
			if err != nil {
				return err
			}

			for _, raw := range page.Items {
				if m := object(raw); str(m, "id") == id {
					return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "created", Target: targetPtr(f), Fields: map[string]any{
						"pdpId": pdpID, "path": str(m, "path"), "wellKnownPath": str(m, "wellKnownPath"),
					}})
				}
			}

			return readBackMismatch("endpoint", "listed on the PDP", "absent")
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "Endpoint path, for example /team-decisions (required)")
	cmd.Flags().StringVar(&name, "name", "", "Endpoint name")
	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierWrite)
}

func newPdpEndpointRemoveCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "remove <pdpId> <endpointId>",
		Short: "Remove a PDP decision endpoint",
		Long:  "Remove an AuthZEN decision endpoint from a PDP. Callers of it lose their decision API. A missing endpoint exits 5.",
		Example: `  gctl ai authz pdp endpoint remove 870ceb01-a3be-4402-8a30-9f342083f6c1 bd3589e4-3afa-48f6-b589-e43afaf8f693 --dry-run -o json
  gctl ai authz pdp endpoint remove 870ceb01-a3be-4402-8a30-9f342083f6c1 bd3589e4-3afa-48f6-b589-e43afaf8f693 --confirm <token>`,
		Args: aicmd.ExactArgs("pdpId", "endpointId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			pdpID, id := args[0], args[1]

			ep, err := findEndpoint(f, pdpID, id)
			if err != nil {
				return err
			}

			if ep == nil {
				return clierr.NotFound("endpoint %q is not bound to PDP %q", clierr.Sanitize(id), clierr.Sanitize(pdpID))
			}

			before, _ := json.Marshal(ep)
			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "delete", Method: http.MethodDelete,
				Path: planPath("pdps", "="+pdpID, "endpoints", "="+id), Kind: "AuthzEndpoint", ID: id, Description: str(ep, "path"),
				BeforeDigest: aicmd.BeforeDigest(before)})

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			if ierr := f.AI().RemoveAuthzPDPEndpoint(pdpID, id); ierr != nil {
				return ierr
			}

			after, err := findEndpoint(f, pdpID, id)
			if err != nil {
				return err
			}

			if after != nil {
				return readBackMismatch("endpoint", "gone", "still listed")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "deleted", Target: targetPtr(f), Fields: map[string]any{
				"pdpId": pdpID, "path": str(ep, "path"),
			}})
		},
	}

	return dangerous(cmd, &opts)
}

func findEndpoint(f *factory.Factory, pdpID, id string) (map[string]any, error) {
	// Endpoint ids are server UUIDs (SR-WP2-11), like the PDP id the list
	// route validates.
	if err := client.ValidateUUID(id); err != nil {
		return nil, err
	}

	page, err := f.AI().ListAuthzPDPEndpoints(pdpID)
	if err != nil {
		return nil, err
	}

	for _, raw := range page.Items {
		if m := object(raw); str(m, "id") == id {
			return m, nil
		}
	}

	return nil, nil
}
