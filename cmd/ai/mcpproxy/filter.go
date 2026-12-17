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

package mcpproxy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// identityPlanTypes are the plan security types whose calls carry a user
// the authz PEP can use as subject. An API key or keyless call has none:
// the PEP sees an empty subject and every call is denied by default
// (rough2 acceptance MCP-09, R2-C16).
var identityPlanTypes = []string{"JWT", "OAUTH2"}

// planTypes lists the security types of the API's plans that are not
// closed, sorted and without repeats, and the ids of those plans whose
// calls carry no user (not JWT or OAuth2).
func planTypes(f *factory.Factory, id string) ([]string, []string, error) {
	raw, err := f.AI().APIPlans(id)
	if err != nil {
		return nil, nil, err
	}

	var page struct {
		Data []struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			Security struct {
				Type string `json:"type"`
			} `json:"security"`
		} `json:"data"`
	}

	if err = json.Unmarshal(raw, &page); err != nil {
		return nil, nil, clierr.Invalid("cannot read the plans of %s", aicmd.Cell(id))
	}

	types, userless := []string{}, []string{}

	for _, p := range page.Data {
		t := strings.ToUpper(p.Security.Type)
		if strings.EqualFold(p.Status, "CLOSED") || t == "" {
			continue
		}

		if !slices.Contains(identityPlanTypes, t) && p.ID != "" {
			userless = append(userless, p.ID)
		}

		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}

	slices.Sort(types)

	return types, userless, nil
}

// userlessSubscriptions counts the live subscriptions (accepted, paused or
// pending) of the plans whose calls carry no user. ok is false when the
// count could not be read.
func userlessSubscriptions(f *factory.Factory, id string, planIDs []string) (int, bool) {
	if len(planIDs) == 0 {
		return 0, true
	}

	resp, err := f.APIM().ListSubscriptions(id, apim.ListSubscriptionsParams{
		Statuses: []string{"ACCEPTED", "PAUSED", "PENDING"}, PlanID: strings.Join(planIDs, ","), Page: 1, PerPage: 1,
	})
	if err != nil {
		return 0, false
	}

	return resp.Pagination.TotalCount, true
}

// fgaPlanNotes are the notes of an FGA change, and the ones worth a warning
// on stderr: enabling FGA on a studio whose plans carry no user, and
// disabling it while the tools/list filter is on (AIM turns it off too,
// spike WP3-R2-1).
func fgaPlanNotes(f *factory.Factory, id string, proxy map[string]any, enable bool) ([]string, []string, error) {
	if !enable {
		if mcpcli.Bool(proxy, "filterToolsList") {
			return []string{"the tools/list filter is turned off too: AIM keeps it only while FGA is on"}, nil, nil
		}

		return nil, nil, nil
	}

	types, userless, err := planTypes(f, id)
	if err != nil {
		return nil, nil, err
	}

	for _, t := range types {
		if slices.Contains(identityPlanTypes, t) {
			return subscriberNotes(f, id, userless)
		}
	}

	// The types come from the server: Cell strips control and bidi
	// characters and newlines before they reach stderr (SEC-10, review
	// SEC-WP3R2-02).
	cells := make([]string, 0, len(types))
	for _, t := range types {
		cells = append(cells, aicmd.Cell(t))
	}

	shown := strings.Join(cells, ", ")
	if shown == "" {
		shown = "none"
	}

	warn := fmt.Sprintf("no plan of this studio identifies a user (plans: %s): with an API key or keyless plan the "+
		"authz PEP sees an empty subject, so every call is denied by default; add a JWT or OAuth2 plan "+
		"('gctl ai plan create') and subscribe the callers to it", shown)

	return []string{warn}, []string{warn}, nil
}

// subscriberNotes warns, when a studio with a user-carrying plan also has
// plans without one (API key, keyless, mTLS), how many live subscriptions
// FGA will lock out: their calls carry no user, so the PEP denies every
// one by default (tools/list answers [], tools/call 403).
func subscriberNotes(f *factory.Factory, id string, userless []string) ([]string, []string, error) {
	if len(userless) == 0 {
		return nil, nil, nil
	}

	n, ok := userlessSubscriptions(f, id, userless)

	var warn string

	switch {
	case !ok:
		warn = fmt.Sprintf("%d plan(s) of this studio carry no user (API key, keyless or mTLS) and their subscriptions "+
			"could not be counted: once FGA is on, every call through them is denied by default (tools/list answers [], "+
			"tools/call 403); check with 'gctl ai subscription list'", len(userless))
	case n == 0:
		return []string{fmt.Sprintf("%d plan(s) without a user (API key, keyless or mTLS) have no live subscription; "+
			"calls through them would be denied by default once FGA is on", len(userless))}, nil, nil
	default:
		warn = fmt.Sprintf("%d live subscription(s) on the plan(s) of this studio that carry no user (API key, keyless "+
			"or mTLS) lose access once FGA is on: every call they make is denied by default (tools/list answers [], "+
			"tools/call 403); move those subscribers to the JWT or OAuth2 plan first ('gctl ai subscription list')", n)
	}

	return []string{warn}, []string{warn}, nil
}

func newFilterToolsListGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("filter-tools-list", "Filter an MCP studio's tools/list by what each caller may call")
	cmd.AddCommand(newFilterToolsListCmd(f, true), newFilterToolsListCmd(f, false))

	return cmd
}

func newFilterToolsListCmd(f *factory.Factory, enable bool) *cobra.Command {
	var (
		opts     aicmd.ConfirmOpts
		noDeploy bool
		label    string
	)

	verb, short, status := "enable", "Hide from tools/list the tools a caller may not call, and redeploy", "filter-enabled"
	if !enable {
		verb, short, status = "disable", "List every tool to every caller again, and redeploy", "filter-disabled"
	}

	cmd := &cobra.Command{
		Use:   verb + " <apiId>",
		Short: short,
		Long: "Turn the tools/list filter of an MCP studio on or off, then redeploy it. With the filter on, the " +
			"gateway asks the authorization engine about every tool of a tools/list answer and drops the ones the " +
			"caller may not call; calls are enforced by FGA either way. The filter needs FGA: enable on a studio " +
			"whose FGA is off exits 6 without any change (run 'gctl ai mcp-proxy fga enable' first), and disabling " +
			"FGA turns the filter off too. Disable shows every tool name to every subscriber again, so it is " +
			"dangerous. Until the redeploy, calls are not governed by the new setting (--no-deploy). A PROXY-mode " +
			"proxy has no filter: exit 8 without any change.",
		Example: fmt.Sprintf(`  gctl ai mcp-proxy filter-tools-list %s 2f1c0e5a-0000-4000-8000-000000000001 --dry-run -o json
  gctl ai mcp-proxy filter-tools-list %s 2f1c0e5a-0000-4000-8000-000000000001 --confirm <token>`, verb, verb),
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			data, proxy, err := getProxy(f, id)
			if err != nil {
				return err
			}

			if err = mcpcli.RequireMode(proxy, "STUDIO"); err != nil {
				return err
			}

			fga := mcpcli.Bool(proxy, "fgaEnabled")
			if enable && !fga {
				return clierr.Conflict("FGA is off on studio %s: AIM keeps the tools/list filter off while FGA is off", aicmd.Cell(id)).
					WithHint("run 'gctl ai mcp-proxy fga enable " + mcpcli.HintID(id, "<apiId>") + "' first")
			}

			state, err := f.AI().DeploymentState(id)
			if err != nil {
				return err
			}

			body := map[string]bool{"enabled": true, "filterToolsList": enable}
			items := []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("mcp-studios", id, "fga"), ID: id,
				BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(body)}}
			notes := []string{"FGA stays on; only the tools/list filter changes"}

			if !noDeploy {
				items = append(items, mcpcli.DeployItem(id))
				notes = append(notes, mcpcli.DeploymentStateNote(state))
			}

			// With FGA off the filter is off already: nothing to disable.
			same := mcpcli.Bool(proxy, "filterToolsList") == enable
			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Items: items, Notes: notes,
				Unchanged: (!enable && !fga) || (same && (state == "DEPLOYED" || noDeploy))}

			return w.Run(func() (aicmd.Action, error) { return applyFilter(f, id, enable, noDeploy, label, status) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Change the setting without redeploying (governed stays false)")
	cmd.Flags().StringVar(&label, "label", defaultLabel+" filter", "Deployment label (cut to 32 characters)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	if enable {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
		cmdmeta.SecurityRelevant(cmd)
	} else {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.Idempotent(cmd, true)

	return cmd
}

func applyFilter(f *factory.Factory, id string, enable, noDeploy bool, label, status string) (aicmd.Action, error) {
	if _, err := f.AI().SetMCPStudioFilterToolsList(id, enable); err != nil {
		return aicmd.Action{}, err
	}

	after, err := redeploy(f, id, noDeploy, label)
	if err != nil {
		return aicmd.Action{}, err
	}

	_, observed, err := getProxy(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	filter, fga := mcpcli.Bool(observed, "filterToolsList"), mcpcli.Bool(observed, "fgaEnabled")
	if filter != enable || !fga {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("filterToolsList is %t and fgaEnabled %t", filter, fga)
	}

	if noDeploy {
		aicmd.NewPrinter(f).Warn("not redeployed: the gateway still runs the previous setting until 'gctl ai mcp-proxy deploy %s'", id)
	}

	return aicmd.Action{ID: id, Status: status, Fields: map[string]any{
		"filterToolsList": filter, "fgaEnabled": fga, "deploymentState": after, "governed": after == "DEPLOYED"}}, nil
}
