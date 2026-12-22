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
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		planID, appID string
		metadata      cmdutil.MetadataFlags
		confirm       aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Subscribe an application to a plan of an AI proxy",
		Long: "Subscribe an application to a plan of an LLM, MCP or A2A proxy (grants access). When the application " +
			"already holds a live subscription (PENDING, ACCEPTED or PAUSED) to that plan, nothing is sent and that " +
			"subscription is returned (status \"exists\"). On a plan that does not validate subscriptions " +
			"automatically the server accepts a subscription made by an API owner or admin at once, skipping the " +
			"approval: dangerous, needs --confirm. Find application ids with 'gctl ai application list'. " +
			"--metadata key=value (repeatable) and --metadata-file set the subscription metadata a policy reads as " +
			"#subscription.metadata[...] (the create then goes through the management v2 route, which takes it) " +
			"and are read back; an existing live subscription with other metadata is a conflict (exit 6).",
		Example: "  gctl ai subscription create --api " + exampleAPI + " --plan 2d07ee29-bb88-5b31-a90f-fd80fd5c2555" +
			" --application 76bcccff-b198-5f5e-ba5e-bdae70c21539\n" +
			"  gctl ai subscription create --api " + exampleAPI + " --plan 2d07ee29-bb88-5b31-a90f-fd80fd5c2555" +
			" --application 76bcccff-b198-5f5e-ba5e-bdae70c21539 --metadata team=payments --dry-run -o json",
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			md, err := metadata.Parse(cmd.InOrStdin())
			if err != nil {
				return err
			}

			return runCreate(f, cmd, planID, appID, md, confirm)
		},
	}

	cmd.Flags().StringVar(&planID, "plan", "", "Plan id (required)")
	cmd.Flags().StringVar(&appID, "application", "", "Application id (required)")
	cmdutil.AddMetadataFlags(cmd, &metadata, "subscription")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, true)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

func runCreate(f *factory.Factory, cmd *cobra.Command, planID, appID string, md map[string]string, confirm aicmd.ConfirmOpts) error {
	apiID := apiFlag(cmd)

	for _, id := range []struct{ name, v string }{{"plan", planID}, {"application", appID}} {
		if err := aiop.RequireID(id.name, id.v); err != nil {
			return err
		}
	}

	t, err := resolve(f, apiID)
	if err != nil {
		return err
	}

	all, err := f.AI().ListProxySubscriptions(t, apiID, gamma.ListOpts{All: true}, "")
	if err != nil {
		return err
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}

	live, err := liveSubscription(all.Items, planID, appID)
	if err != nil {
		return err
	}

	if live != nil {
		out, merr := existingFields(f, apiID, planID, appID, live, md)
		if merr != nil {
			return merr
		}

		w.Unchanged = aicmd.Action{ID: aiop.Str(live, "id"), Status: "exists", Fields: out}

		return w.Run(nil)
	}

	plan, err := planOpen(f, t, apiID, planID)
	if err != nil {
		return err
	}

	// The server accepts at once a subscription its API owner or an admin
	// makes, also on a MANUAL plan : gctl cannot tell who
	// the token belongs to, so a plan that is not AUTO makes the create
	// dangerous (the transfer rule).
	if !autoValidated(plan) {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "plan "+planID+" does not validate subscriptions automatically, but the server "+
			"accepts a subscription made by an API owner or admin at once: this plan's approval is skipped")
	}

	body := map[string]any{"applicationId": appID, "planId": planID}
	path := aiop.P(aiop.AIM, t.Collection(), apiID, "subscriptions")

	if len(md) > 0 {
		// The AIM route takes no metadata; the v2 route does.
		body["metadata"] = md
		path = aiop.P(aiop.V2, "apis", apiID, "subscriptions")
	}

	w.Items = []aicmd.PlanItem{{
		Action: "subscribe", Method: http.MethodPost, Path: path,
		Kind: "Subscription", Description: "application " + appID + " to plan " + planID, BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		return createSubscription(f, t, apiID, planID, appID, md)
	})
}

// existingFields are the result fields of a live subscription a create
// finds: with --metadata, the stored metadata must hold it (else a
// conflict, nothing sent).
func existingFields(f *factory.Factory, apiID, planID, appID string, live map[string]any, md map[string]string) (map[string]any, error) {
	out := fields(apiID, live)
	if len(md) == 0 {
		return out, nil
	}

	stored, err := v2Metadata(f, apiID, aiop.Str(live, "id"))
	if err != nil {
		return nil, err
	}

	if missing := cmdutil.MissingMetadata(md, stored); len(missing) > 0 {
		return nil, clierr.Conflict("application %s already holds live subscription %s to plan %s, with other "+
			"metadata (%s): nothing was sent", clierr.Sanitize(appID), clierr.Sanitize(aiop.Str(live, "id")),
			clierr.Sanitize(planID), clierr.Sanitize(strings.Join(missing, ", "))).
			WithHint("close that subscription first, or change its metadata with 'gctl apim subscription'")
	}

	out["metadata"] = redactedMetadata(stored)

	return out, nil
}

// createSubscription sends the create (the v2 route when there is metadata,
// which the AIM route does not take) and reads it back.
func createSubscription(f *factory.Factory, t gamma.ProxyType, apiID, planID, appID string, md map[string]string) (aicmd.Action, error) {
	var (
		created []byte
		err     error
	)

	if len(md) > 0 {
		created, err = f.APIM().CreateSubscription(apiID, apim.CreateSubscriptionBody{PlanID: planID, AppID: appID, Metadata: md})
	} else {
		created, err = f.AI().CreateProxySubscription(t, apiID, appID, planID)
	}

	if err != nil {
		return aicmd.Action{}, err
	}

	m, err := aiop.Decode(created)
	if err != nil {
		return aicmd.Action{}, err
	}

	s, err := readSub(f, t, apiID, aiop.Str(m, "id"))
	if err != nil {
		return aicmd.Action{}, err
	}

	if aiop.Str(s.m, "planId") != planID {
		return aicmd.Action{}, aiop.Mismatch("planId", planID, aiop.Str(s.m, "planId"))
	}

	out := fields(apiID, s.m)

	if len(md) > 0 {
		stored, err := v2Metadata(f, apiID, s.id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if missing := cmdutil.MissingMetadata(md, stored); len(missing) > 0 {
			return aicmd.Action{}, aiop.CreatedDiffers(aiop.ReadbackDiff("subscription "+s.id, nil,
				prefixed("metadata.", missing), "read it with 'gctl ai subscription get --api "+apiID+" "+s.id+"'"),
				"subscription", s.id)
		}

		out["metadata"] = redactedMetadata(stored)
	}

	return aicmd.Action{ID: s.id, Status: "created", Fields: out}, nil
}

// v2Metadata reads the metadata of a subscription from the management v2
// route (the AIM detail has none).
func v2Metadata(f *factory.Factory, apiID, subID string) (map[string]any, error) {
	data, err := f.APIM().GetSubscription(apiID, subID)
	if err != nil {
		return nil, err
	}

	var doc struct {
		Metadata map[string]any `json:"metadata"`
	}

	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, clierr.Invalid("failed to parse subscription %q", clierr.Sanitize(subID))
	}

	if doc.Metadata == nil {
		doc.Metadata = map[string]any{}
	}

	return doc.Metadata, nil
}

// redactedMetadata is the metadata as printed: subscription metadata often
// carries per-application credentials, and the management v2 answer is not
// redacted by the gamma service.
func redactedMetadata(md map[string]any) any {
	cp := make(map[string]any, len(md))
	for k, v := range md {
		cp[k] = v
	}

	return redact.Value(cp)
}

func prefixed(prefix string, keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = prefix + k
	}

	return out
}

// liveSubscription returns the PENDING, ACCEPTED or PAUSED subscription of
// appID to planID, or nil.
func liveSubscription(items []json.RawMessage, planID, appID string) (map[string]any, error) {
	for _, raw := range items {
		m, err := aiop.Decode(raw)
		if err != nil {
			return nil, err
		}

		st := aiop.Str(m, "status")
		if aiop.Str(m, "planId") == planID && aiop.Str(m, "applicationId") == appID &&
			(st == statusPending || st == statusAccepted || st == statusPaused) {
			return m, nil
		}
	}

	return nil, nil
}

// planOpen checks, before any write, that planID is a PUBLISHED plan of the
// API: 4.14.3 answers 400 plan.notPublished for a STAGING plan and a
// misleading 404 plan.notFound for a DEPRECATED or CLOSED one.
func planOpen(f *factory.Factory, t gamma.ProxyType, apiID, planID string) (map[string]any, error) {
	plans, err := proxyPlans(f, t, apiID)
	if err != nil {
		return nil, err
	}

	return publishedPlan(plans, apiID, planID, "takes new subscriptions")
}

// proxyPlans reads every plan of the API (one GET).
func proxyPlans(f *factory.Factory, t gamma.ProxyType, apiID string) ([]map[string]any, error) {
	data, err := f.AI().ListProxyPlans(t, apiID)
	if err != nil {
		return nil, err
	}

	return aiop.DecodeArray(data)
}

func planByID(plans []map[string]any, id string) map[string]any {
	for _, p := range plans {
		if aiop.Str(p, "id") == id {
			return p
		}
	}

	return nil
}

// publishedPlan returns planID from plans: not a plan of the API is exit 5,
// not PUBLISHED exit 6 ("only a PUBLISHED plan <what>").
func publishedPlan(plans []map[string]any, apiID, planID, what string) (map[string]any, error) {
	p := planByID(plans, planID)
	if p == nil {
		return nil, clierr.NotFound("plan %q is not a plan of API %q", clierr.Sanitize(planID), clierr.Sanitize(apiID)).
			WithHint("list the plans with 'gctl ai plan list --api " + clierr.Sanitize(apiID) + "'")
	}

	if st := aiop.Str(p, "status"); st != "PUBLISHED" {
		e := clierr.Conflict("plan %q is %s: only a PUBLISHED plan %s", clierr.Sanitize(planID), clierr.Sanitize(st), what)
		if st == "STAGING" {
			return nil, e.WithHint("publish it first with 'gctl ai plan publish'")
		}

		return nil, e
	}

	return p, nil
}

// transition is one status-changing leaf.
type transition struct {
	body             func(cmd *cobra.Command) (map[string]any, error)
	use, short, long string
	action, target   string
	verb, note, tier string
	from             []string
	// hint is the hint of the conflict, by current status.
	hint             map[string]string
	securityRelevant bool
}

var transitions = []transition{
	{
		use: "accept", short: "Accept a pending subscription", action: gamma.SubAccept, target: statusAccepted,
		verb: "accepted", from: []string{statusPending}, tier: cmdmeta.TierDangerous, securityRelevant: true,
		note: "accepting grants the application access to the API: it is the approval gate of a MANUAL plan",
		long: "Accept a PENDING subscription. This is dangerous: it grants the application access, and on a MANUAL " +
			"plan it is the human approval gate (like 'gctl ai approval decide --approve'). Already accepted: " +
			"nothing is sent.",
		body: reasonBody(false),
	},
	{
		use: "reject", short: "Reject a pending subscription", action: gamma.SubReject, target: statusRejected,
		verb: "rejected", from: []string{statusPending}, tier: cmdmeta.TierWrite,
		long: "Reject a PENDING subscription with a reason. Already rejected: nothing is sent. An ACCEPTED or " +
			"PAUSED subscription is ended with 'gctl ai subscription close'.",
		body: reasonBody(true),
		hint: map[string]string{
			statusAccepted: "an ACCEPTED subscription is closed, not rejected: use 'gctl ai subscription close'",
			statusPaused:   "a PAUSED subscription is closed, not rejected: use 'gctl ai subscription close'",
		},
	},
	{
		use: "pause", short: "Pause a subscription", action: gamma.SubPause, target: statusPaused,
		verb: "paused", from: []string{statusAccepted}, tier: cmdmeta.TierWrite,
		long: "Pause an ACCEPTED subscription: its calls are refused until it is resumed. Already paused: nothing is sent.",
		hint: map[string]string{statusPending: "a PENDING subscription has no access to pause: decide it with " +
			"'gctl ai subscription accept' or 'gctl ai subscription reject'"},
	},
	{
		use: "resume", short: "Resume a paused subscription", action: gamma.SubResume, target: statusAccepted,
		verb: "resumed", from: []string{statusPaused}, tier: cmdmeta.TierDangerous,
		note: "resuming restores access; it can undo an agent kill switch, which pauses subscriptions",
		long: "Resume a PAUSED subscription. This is dangerous: an agent kill switch works by pausing subscriptions, " +
			"so resuming one can undo it. Already accepted: nothing is sent.",
		hint: map[string]string{statusPending: "a PENDING subscription is accepted, not resumed: use 'gctl ai subscription accept'"},
	},
	{
		use: "close", short: "Close a subscription", action: gamma.SubClose, target: statusClosed,
		verb: "closed", from: []string{statusAccepted, statusPaused}, tier: cmdmeta.TierDangerous,
		note: "closing cannot be undone: the application loses access and its API keys stop working",
		long: "Close an ACCEPTED or PAUSED subscription. It cannot be reopened; the application loses access and " +
			"its API keys are revoked. A PENDING subscription is not closed: use 'gctl ai subscription reject'.",
		hint: map[string]string{statusPending: "a PENDING subscription is rejected, not closed: use 'gctl ai subscription reject'"},
	},
}

func reasonBody(required bool) func(cmd *cobra.Command) (map[string]any, error) {
	return func(cmd *cobra.Command) (map[string]any, error) {
		reason, _ := cmd.Flags().GetString("reason")
		if required {
			if err := aiop.RequireFlag("reason", reason); err != nil {
				return nil, err
			}
		}

		if reason == "" {
			return nil, nil
		}

		return map[string]any{"reason": reason}, nil
	}
}

func newTransitionCmds(f *factory.Factory) []*cobra.Command {
	out := make([]*cobra.Command, 0, len(transitions))

	for _, tr := range transitions {
		var confirm aicmd.ConfirmOpts

		example := "  gctl ai subscription " + tr.use + " --api " + exampleAPI + " " + exampleSub
		if tr.use == "reject" {
			example += " --reason rejected-by-policy"
		}

		if tr.tier == cmdmeta.TierDangerous {
			example += " --dry-run -o json"
		}

		cmd := &cobra.Command{
			Use: tr.use + " <subId>", Short: tr.short, Long: tr.long, Example: example,
			Args: aicmd.ExactArgs("subId"),
			RunE: func(cmd *cobra.Command, args []string) error {
				return runTransition(f, cmd, tr, args[0], confirm)
			},
		}

		if tr.body != nil {
			cmd.Flags().String("reason", "", "Reason sent with the decision")
		}

		writeLeaf(cmd, &confirm, tr.tier, true)

		if tr.securityRelevant {
			cmdmeta.SecurityRelevant(cmd)
		}

		out = append(out, cmd)
	}

	return out
}

func runTransition(f *factory.Factory, cmd *cobra.Command, tr transition, subID string, confirm aicmd.ConfirmOpts) error {
	var body map[string]any

	if tr.body != nil {
		var err error
		if body, err = tr.body(cmd); err != nil {
			return err
		}
	}

	apiID := apiFlag(cmd)

	s, err := loadSub(f, apiID, subID)
	if err != nil {
		return err
	}

	status := aiop.Str(s.m, "status")
	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: tr.tier,
		Unchanged: aicmd.Action{ID: subID, Status: "unchanged", Fields: fields(apiID, s.m)},
	}

	if status == tr.target {
		return w.Run(nil)
	}

	if !contains(tr.from, status) {
		e := clierr.Conflict("subscription %q is %s: it cannot be %s", clierr.Sanitize(subID), clierr.Sanitize(status), tr.verb)
		if h := tr.hint[status]; h != "" {
			return e.WithHint(h)
		}

		return e
	}

	if tr.note != "" {
		w.Notes = append(w.Notes, tr.note)
	}

	item := aicmd.PlanItem{
		Action: tr.use, Method: http.MethodPost, Path: s.path(tr.action), Kind: "Subscription", ID: subID,
		BeforeDigest: aicmd.BeforeDigest(s.raw),
	}
	if body != nil {
		item.BodyDigest = aicmd.BodyDigest(body)
	}

	w.Items = []aicmd.PlanItem{item}

	return w.Run(func() (aicmd.Action, error) {
		var send any
		if body != nil {
			send = body
		}

		if _, err := f.AI().ProxySubscriptionAction(s.t, apiID, subID, tr.action, send); err != nil {
			return aicmd.Action{}, err
		}

		after, err := readSub(f, s.t, apiID, subID)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(after.m, "status"); got != tr.target {
			return aicmd.Action{}, aiop.Mismatch("status", tr.target, got)
		}

		return aicmd.Action{ID: subID, Status: tr.verb, Fields: fields(apiID, after.m)}, nil
	})
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}

func newChangeEndDateCmd(f *factory.Factory) *cobra.Command {
	var (
		at      string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "change-end-date <subId>",
		Short: "Change the end date of a subscription",
		Long: "Set when a subscription ends (RFC 3339, in the future; to end access now use 'subscription close'). " +
			"Moving an end date later extends access that was set to end, so it is dangerous and needs --confirm. " +
			"A CLOSED or REJECTED subscription cannot change. Already that date: nothing is sent.",
		Example: "  gctl ai subscription change-end-date --api " + exampleAPI + " " + exampleSub + " --at 2030-01-31T00:00:00Z",
		Args:    aicmd.ExactArgs("subId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			ts, err := parseFutureAt(at, "to end access now use 'gctl ai subscription close'")
			if err != nil {
				return err
			}

			return runField(f, cmd, args[0], confirm, fieldChange{
				closed: []string{statusClosed, statusRejected},
				use:    "change-end-date", action: gamma.SubChangeEndDate, field: "endingAt", want: ts,
				body: map[string]any{"endingAt": ts}, verb: "updated", instant: true,
			})
		},
	}

	cmd.Flags().StringVar(&at, "at", "", "New end date, RFC 3339 (required)")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, true)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)

	return cmd
}

// parseAt validates an RFC 3339 instant and normalises it to UTC.
func parseAt(at string) (string, error) {
	if err := aiop.RequireFlag("at", at); err != nil {
		return "", err
	}

	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return "", clierr.Usage("invalid --at %q: use RFC 3339, e.g. 2030-01-31T00:00:00Z", clierr.Sanitize(at))
	}

	return t.UTC().Format(time.RFC3339), nil
}

// parseFutureAt is parseAt for a date that must be in the future: 4.14.3
// stores a past end date on a subscription that stays ACCEPTED, and a past
// key expiry expires the key at once, for good.
func parseFutureAt(at, hint string) (string, error) {
	ts, err := parseAt(at)
	if err != nil {
		return "", err
	}

	if t, _ := time.Parse(time.RFC3339, ts); !t.After(time.Now()) {
		return "", clierr.Usage("--at %s is not in the future", ts).WithHint(hint)
	}

	return ts, nil
}

// movesLater reports whether want is after a set current instant: an end
// date or key expiry moved later extends access that was set to end. A
// first date (current empty) only shortens access.
func movesLater(current, want string) bool {
	if current == "" {
		return false
	}

	tc, errC := time.Parse(time.RFC3339Nano, current)
	tw, errW := time.Parse(time.RFC3339Nano, want)

	// An unreadable current date cannot be compared: treat it as a move later.
	return errC != nil || (errW == nil && tw.After(tc))
}

// sameInstant compares two RFC 3339 instants (any precision).
func sameInstant(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)

	return errA == nil && errB == nil && ta.Equal(tb)
}

// fieldChange is a leaf that sets one field of a subscription.
type fieldChange struct {
	body                     map[string]any
	use, action, field, want string
	verb                     string
	// closed are the statuses in which the field cannot change.
	closed  []string
	instant bool
}

func (c fieldChange) equal(got string) bool {
	if c.instant {
		return sameInstant(got, c.want)
	}

	return got == c.want
}

func runField(f *factory.Factory, cmd *cobra.Command, subID string, confirm aicmd.ConfirmOpts, c fieldChange) error {
	apiID := apiFlag(cmd)

	s, err := loadSub(f, apiID, subID)
	if err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: subID, Status: "unchanged", Fields: fields(apiID, s.m)},
	}

	if c.equal(aiop.Str(s.m, c.field)) {
		return w.Run(nil)
	}

	if st := aiop.Str(s.m, "status"); contains(c.closed, st) {
		return clierr.Conflict("subscription %q is %s: its %s cannot change", clierr.Sanitize(subID), clierr.Sanitize(st), c.field)
	}

	if c.instant && movesLater(aiop.Str(s.m, c.field), c.want) {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, c.field+" moves later, from "+aiop.Str(s.m, c.field)+" to "+c.want+
			": access that was set to end is extended")
	}

	w.Items = []aicmd.PlanItem{{
		Action: c.use, Method: http.MethodPost, Path: s.path(c.action), Kind: "Subscription", ID: subID,
		Description: c.field + " " + c.want, BeforeDigest: aicmd.BeforeDigest(s.raw), BodyDigest: aicmd.BodyDigest(c.body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().ProxySubscriptionAction(s.t, apiID, subID, c.action, c.body); err != nil {
			return aicmd.Action{}, err
		}

		after, err := readSub(f, s.t, apiID, subID)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(after.m, c.field); !c.equal(got) {
			return aicmd.Action{}, aiop.Mismatch(c.field, c.want, got)
		}

		return aicmd.Action{ID: subID, Status: c.verb, Fields: fields(apiID, after.m)}, nil
	})
}
