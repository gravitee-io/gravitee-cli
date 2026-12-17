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
	"strconv"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// transition is one plan lifecycle leaf.
type transition struct {
	use, short, long, action, target, verb, note string
	from                                         []string
	tier, maxTier                                string
	securityRelevant                             bool
}

var transitions = []transition{
	{
		use: "publish", short: "Publish a plan of an AI proxy", action: gamma.PlanPublish, target: statusPublished,
		verb: "published", from: []string{statusStaging}, tier: cmdmeta.TierWrite, maxTier: cmdmeta.TierDangerous,
		securityRelevant: true,
		long: "Publish a STAGING plan so applications can subscribe to it (grants access). Publishing a keyless plan " +
			"lets anyone call the API without credentials, so it is dangerous and needs --confirm. Already published: " +
			"nothing is sent. The publish leaves a DEPLOYED proxy NEED_REDEPLOY: the gateway serves the plan only " +
			"after a deploy. --deploy deploys the proxy afterwards, but only when it was DEPLOYED before the publish " +
			"(so no earlier pending change goes out with it); otherwise the result and a warning name the deploy " +
			"command. The result carries the proxy's deploymentState.",
	},
	{
		use: "deprecate", short: "Deprecate a plan of an AI proxy", action: gamma.PlanDeprecate, target: statusDeprecated,
		verb: "deprecated", from: []string{statusPublished}, tier: cmdmeta.TierDangerous,
		note: "deprecation cannot be undone: the plan accepts no new subscriptions",
		long: "Deprecate a PUBLISHED plan: existing subscriptions keep working, new ones are refused. It cannot be undone.",
	},
	{
		use: "close", short: "Close a plan of an AI proxy", action: gamma.PlanClose, target: statusClosed,
		verb: "closed", from: []string{statusStaging, statusPublished, statusDeprecated}, tier: cmdmeta.TierDangerous,
		note: "closing cannot be undone: consumers of this plan lose access",
		long: "Close a plan. It cannot be reopened, and applications subscribed to it lose access.",
	},
}

func newLifecycleCmds(f *factory.Factory) []*cobra.Command {
	out := make([]*cobra.Command, 0, len(transitions))

	for _, tr := range transitions {
		out = append(out, newTransitionCmd(f, tr))
	}

	return out
}

func newTransitionCmd(f *factory.Factory, tr transition) *cobra.Command {
	var (
		apiID   string
		deploy  bool
		confirm aicmd.ConfirmOpts
	)

	example := "  gctl ai plan " + tr.use + " --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 2d07ee29-bb88-5b31-a90f-fd80fd5c2555"
	if tr.tier == cmdmeta.TierDangerous {
		example += " --dry-run -o json"
	}

	if tr.action == gamma.PlanPublish {
		example += "\n  gctl ai plan " + tr.use + " --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 2d07ee29-bb88-5b31-a90f-fd80fd5c2555 --deploy"
	}

	cmd := &cobra.Command{
		Use:     tr.use + " <planId>",
		Short:   tr.short,
		Long:    tr.long,
		Example: example,
		Args:    aicmd.ExactArgs("planId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTransition(f, cmd, tr, apiID, args[0], deploy, confirm)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")

	if tr.action == gamma.PlanPublish {
		cmd.Flags().BoolVar(&deploy, "deploy", false, "Deploy the proxy after the publish (only when it was DEPLOYED before)")
	}
	aiop.AddFlags(cmd, &confirm)

	if tr.tier == cmdmeta.TierDangerous {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	} else {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	}

	maxTier := tr.tier
	if tr.maxTier != "" {
		maxTier = tr.maxTier
	}

	cmdmeta.MaxTier(cmd, maxTier)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	if tr.securityRelevant {
		cmdmeta.SecurityRelevant(cmd)
	}

	return cmd
}

func runTransition(f *factory.Factory, cmd *cobra.Command, tr transition, apiID, planID string, deploy bool,
	confirm aicmd.ConfirmOpts,
) error {
	p, err := loadPlans(f, apiID)
	if err != nil {
		return err
	}

	current, raw, err := p.find(planID)
	if err != nil {
		return err
	}

	status := aiop.Str(current, "status")
	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: tr.tier,
		Unchanged: aicmd.Action{ID: planID, Status: "unchanged", Fields: planFields(apiID, current)},
	}

	var rd *redeploy

	if tr.action == gamma.PlanPublish {
		if rd, err = newRedeploy(f, p, deploy); err != nil {
			return err
		}

		w.Unchanged.Fields["deploymentState"] = rd.before
	}

	if status == tr.target {
		if rd != nil {
			rd.warn(rd.before)
		}

		return w.Run(nil)
	}

	if !contains(tr.from, status) {
		return clierr.Conflict("plan %q is %s: it cannot be %s", clierr.Sanitize(planID), clierr.Sanitize(status), tr.verb)
	}

	if tr.note != "" {
		w.Notes = append(w.Notes, tr.note)
	}

	if tr.action == gamma.PlanPublish && gamma.IsKeyless(aiop.Str(current, "security.type")) {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "keyless plan: once published, anyone can call the API without credentials")
	}

	w.Items = []aicmd.PlanItem{{
		Action: tr.use, Method: http.MethodPost, Path: p.path(planID, tr.action), Kind: "Plan", ID: planID,
		BeforeDigest: aicmd.BeforeDigest(raw),
	}}

	if rd != nil {
		w.Items = append(w.Items, rd.items()...)
		w.Notes = append(w.Notes, rd.notes()...)
	}

	return w.Run(func() (aicmd.Action, error) { return applyTransition(f, p, tr, planID, rd) })
}

// applyTransition sends the transition, reads the plan back and, for a
// publish, reads (and when planned deploys) the proxy's deployment state.
func applyTransition(f *factory.Factory, p *proxyPlans, tr transition, planID string, rd *redeploy) (aicmd.Action, error) {
	if _, err := f.AI().ProxyPlanAction(p.t, p.apiID, planID, tr.action, nil); err != nil {
		return aicmd.Action{}, err
	}

	plan, err := reread(f, p, planID)
	if err != nil {
		return aicmd.Action{}, err
	}

	if got := aiop.Str(plan, "status"); got != tr.target {
		return aicmd.Action{}, aiop.Mismatch("status", tr.target, got)
	}

	fields := planFields(p.apiID, plan)

	if rd != nil {
		if fields["deploymentState"], err = rd.after(); err != nil {
			return aicmd.Action{}, err
		}
	}

	return aicmd.Action{ID: planID, Status: tr.verb, Fields: fields}, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}

func newReorderCmd(f *factory.Factory) *cobra.Command {
	var (
		apiID   string
		order   int
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "reorder <planId>",
		Short: "Change the display order of a plan of an AI proxy",
		Long: "Move a PUBLISHED plan to a new position among the published plans (1 is first); the other published " +
			"plans move to make room. Only published plans have a position. Already there: nothing is sent.",
		Example: "  gctl ai plan reorder --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 2d07ee29-bb88-5b31-a90f-fd80fd5c2555 --order 1",
		Args:    aicmd.ExactArgs("planId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if order < 1 {
				return clierr.Usage("--order must be 1 or more")
			}

			return runReorder(f, cmd, apiID, args[0], order, confirm)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	cmd.Flags().IntVar(&order, "order", 0, "New position, 1 is first (required)")
	aiop.AddFlags(cmd, &confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierWrite)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

func runReorder(f *factory.Factory, cmd *cobra.Command, apiID, planID string, order int, confirm aicmd.ConfirmOpts) error {
	p, err := loadPlans(f, apiID)
	if err != nil {
		return err
	}

	current, raw, err := p.find(planID)
	if err != nil {
		return err
	}

	want := strconv.Itoa(order)
	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: planID, Status: "unchanged", Fields: planFields(apiID, current)},
	}

	if aiop.Str(current, "order") == want {
		return w.Run(nil)
	}

	// 4.14.3: 400 "Only published plans can be reordered", and an order past
	// the last published plan answers 200 and changes nothing (spikes.md
	// WP11-C5): both stop here, before any write.
	if st := aiop.Str(current, "status"); st != statusPublished {
		return clierr.Conflict("plan %q is %s: only a PUBLISHED plan can be reordered", clierr.Sanitize(planID), clierr.Sanitize(st))
	}

	published := 0

	for _, it := range p.items {
		if aiop.Str(it, "status") == statusPublished {
			published++
		}
	}

	if order > published {
		return clierr.Usage("--order %d is past the last published plan (the API has %d)", order, published)
	}

	w.Notes = append(w.Notes, "the other published plans move to make room")
	body := map[string]int{"order": order}
	w.Items = []aicmd.PlanItem{{
		Action: "reorder", Method: http.MethodPost, Path: p.path(planID, gamma.PlanReorder), Kind: "Plan", ID: planID,
		Description: "order " + want, BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().ProxyPlanAction(p.t, apiID, planID, gamma.PlanReorder, body); err != nil {
			return aicmd.Action{}, err
		}

		plan, err := reread(f, p, planID)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(plan, "order"); got != want {
			return aicmd.Action{}, aiop.Mismatch("order", want, got)
		}

		return aicmd.Action{ID: planID, Status: "reordered", Fields: planFields(apiID, plan)}, nil
	})
}
