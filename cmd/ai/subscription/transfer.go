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

package subscription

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
)

func newTransferCmd(f *factory.Factory) *cobra.Command {
	var (
		planID  string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "transfer <subId>",
		Short: "Move a subscription to another plan of the same AI proxy",
		Long: "Move a subscription to another PUBLISHED plan of the same proxy with the same security type (the " +
			"target plan's limits then apply; the API keys stay). An ACCEPTED or PAUSED subscription keeps its " +
			"access on the new plan, so moving it to a plan with MANUAL validation skips that plan's approval: " +
			"dangerous, needs --confirm. A CLOSED or REJECTED subscription does not move, and neither does one whose " +
			"application already has a PENDING, ACCEPTED or PAUSED subscription on the target plan. Already on " +
			"that plan: nothing is sent.",
		Example: "  gctl ai subscription transfer --api " + exampleAPI + " " + exampleSub + " --plan 2d07ee29-bb88-5b31-a90f-fd80fd5c2555",
		Args:    aicmd.ExactArgs("subId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := aiop.RequireID("plan", planID); err != nil {
				return err
			}

			return runTransfer(f, cmd, args[0], planID, confirm)
		},
	}

	cmd.Flags().StringVar(&planID, "plan", "", "Target plan id (required)")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, true)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

// securityType is a plan's security type in one spelling (KEY_LESS and
// KEYLESS are the same type).
func securityType(p map[string]any) string {
	t := aiop.Str(p, "security.type")
	if gamma.IsKeyless(t) {
		return "KEYLESS"
	}

	return strings.ToUpper(t)
}

// autoValidated reports whether plan p accepts subscriptions without an
// approval. Only an explicit AUTO counts: a missing or unknown validation
// is treated as MANUAL (the server stores a plan created without one as
// MANUAL), so the approval escalations fail closed (WP11-SEC-R1-05).
func autoValidated(p map[string]any) bool {
	return strings.EqualFold(aiop.Str(p, "validation"), "AUTO")
}

// runTransfer moves a subscription to planID. Every 4.14.3 refusal is
// checked first (transferTarget).
func runTransfer(f *factory.Factory, cmd *cobra.Command, subID, planID string, confirm aicmd.ConfirmOpts) error {
	apiID := apiFlag(cmd)

	s, err := loadSub(f, apiID, subID)
	if err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: subID, Status: "unchanged", Fields: fields(apiID, s.m)},
	}

	current, status := aiop.Str(s.m, "planId"), aiop.Str(s.m, "status")
	if current == planID {
		return w.Run(nil)
	}

	target, err := transferTarget(f, s, planID)
	if err != nil {
		return err
	}

	if (status == statusAccepted || status == statusPaused) && !autoValidated(target) {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "plan "+planID+" does not validate subscriptions automatically, but this "+status+
			" subscription keeps its access when it moves: the plan's approval is skipped")
	}

	body := map[string]any{"planId": planID}
	w.Items = []aicmd.PlanItem{{
		Action: "transfer", Method: http.MethodPost, Path: s.path(gamma.SubTransfer), Kind: "Subscription", ID: subID,
		Description: "planId " + current + " -> " + planID, BeforeDigest: aicmd.BeforeDigest(s.raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) { return applyTransfer(f, s, planID, body) })
}

// transferTarget returns the target plan once every 4.14.3 refusal is ruled
// out (spikes.md WP11-C6, WP11-R2S6): a plan that is not PUBLISHED, of
// another security type or of another API is 400 plan.transferNotAllowed,
// an unknown one 404, a plan the application already holds (PENDING,
// ACCEPTED or PAUSED there) 400 plan.subscribed; a CLOSED or REJECTED
// subscription is moved (200), which gctl refuses.
func transferTarget(f *factory.Factory, s *sub, planID string) (map[string]any, error) {
	if status := aiop.Str(s.m, "status"); status == statusClosed || status == statusRejected {
		return nil, clierr.Conflict("subscription %q is %s: it cannot move to another plan", clierr.Sanitize(s.id), clierr.Sanitize(status)).
			WithHint("subscribe the application to that plan with 'gctl ai subscription create'")
	}

	plans, err := proxyPlans(f, s.t, s.apiID)
	if err != nil {
		return nil, err
	}

	target, err := publishedPlan(plans, s.apiID, planID, "takes a transferred subscription")
	if err != nil {
		return nil, err
	}

	if from := planByID(plans, aiop.Str(s.m, "planId")); from != nil && securityType(from) != securityType(target) {
		return nil, clierr.Conflict("plan %q uses %s security and the subscription's plan uses %s: a subscription moves "+
			"only between plans of the same security type", clierr.Sanitize(planID), clierr.Sanitize(securityType(target)),
			clierr.Sanitize(securityType(from)))
	}

	return target, notHeld(f, s, planID)
}

// applyTransfer sends the transfer and reads it back: planId moved, status
// unchanged.
func applyTransfer(f *factory.Factory, s *sub, planID string, body map[string]any) (aicmd.Action, error) {
	if _, err := f.AI().ProxySubscriptionAction(s.t, s.apiID, s.id, gamma.SubTransfer, body); err != nil {
		// Held since the check (a race): the server refuses, nothing moved.
		if ce := clierr.Classify(err); ce.TechnicalCode == techPlanSubscribed {
			return aicmd.Action{}, heldConflict(s, planID, "")
		}

		return aicmd.Action{}, err
	}

	after, err := readSub(f, s.t, s.apiID, s.id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if got := aiop.Str(after.m, "planId"); got != planID {
		return aicmd.Action{}, aiop.Mismatch("planId", planID, got)
	}

	if want, got := aiop.Str(s.m, "status"), aiop.Str(after.m, "status"); got != want {
		return aicmd.Action{}, aiop.Mismatch("status", want, got)
	}

	return aicmd.Action{ID: s.id, Status: "transferred", Fields: fields(s.apiID, after.m)}, nil
}

// techPlanSubscribed is the 4.14.3 refusal of a transfer (and a subscribe)
// onto a plan the application already holds.
const techPlanSubscribed = "plan.subscribed"

// notHeld refuses (exit 6, before any write) a transfer onto a plan the
// subscription's application already holds: 4.14.3 answers 400
// plan.subscribed when it has a PENDING, ACCEPTED or PAUSED subscription
// there and moves the subscription when the one there is CLOSED or
// REJECTED (spikes.md WP11-R2S6). One list read (every page).
func notHeld(f *factory.Factory, s *sub, planID string) error {
	all, err := f.AI().ListProxySubscriptions(s.t, s.apiID, gamma.ListOpts{All: true}, "")
	if err != nil {
		return err
	}

	held, err := liveSubscription(all.Items, planID, aiop.Str(s.m, "applicationId"))
	if err != nil || held == nil {
		return err
	}

	return heldConflict(s, planID, aiop.Str(held, "id"))
}

// heldConflict is the exit-6 refusal of a transfer onto a held plan.
func heldConflict(s *sub, planID, heldID string) error {
	app := clierr.Sanitize(aiop.Str(s.m, "applicationId"))
	msg := "application " + app + " already has a subscription on plan " + clierr.Sanitize(planID)

	if heldID != "" {
		msg = "application " + app + " already has subscription " + clierr.Sanitize(heldID) + " on plan " + clierr.Sanitize(planID)
	}

	return clierr.Conflict("%s: subscription %q cannot move there", msg, clierr.Sanitize(s.id)).
		WithHint("keep the subscription on that plan, or close one of the two first with 'gctl ai subscription close'")
}
