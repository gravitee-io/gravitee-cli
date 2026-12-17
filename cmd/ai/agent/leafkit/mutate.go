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

package leafkit

import (
	"errors"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Step is one planned mutating request and the call that makes it.
type Step struct {
	Item aicmd.PlanItem
	// Run makes the call and returns the (redacted) response.
	Run func() ([]byte, error)
}

// Planned is what a mutating leaf is about to do.
type Planned struct {
	Steps []Step
	Notes []string
	// Dangerous lists why this run of a write leaf is dangerous (07 T7: a
	// write that can remove protection or grant open access is escalated at
	// run time from the computed plan). Any reason raises the plan's tier
	// to dangerous and becomes a plan note; the leaf's MaxTier must be
	// dangerous.
	Dangerous []string
	// Unchanged, set with no Steps, is the action printed when nothing needs
	// doing (an idempotent re-run): no confirmation, no mutating call.
	Unchanged *aicmd.Action
	// Result reads the outcome back after the calls (responses in step
	// order) and returns the action to print. Its error (e.g. exit 6 when
	// the observed state is not the intended one) is the command's.
	Result func(responses [][]byte) (aicmd.Action, error)
	// Output, when set, prints the result itself instead of an action
	// (T8 leaves whose answer is the server's response).
	Output func(responses [][]byte) error
}

// PlanFunc builds the plan of a mutating leaf. It validates every input
// before any call, then may read the before-state with GETs.
type PlanFunc func(svc gamma.Service, args []string) (*Planned, error)

// Mutate builds a write or dangerous leaf (SEC-05): it plans, confirms
// (--dry-run, --confirm, --yes on a TTY), runs the steps, reads back and
// prints the observed outcome. flags adds the leaf's own flags.
func Mutate(f *factory.Factory, spec Spec, flags func(cmd *cobra.Command), plan PlanFunc) *cobra.Command {
	cmd := newLeaf(spec)

	var copts aicmd.ConfirmOpts

	aicmd.AddConfirmFlags(cmd, &copts)

	if flags != nil {
		flags(cmd)
	}

	cmd.RunE = func(c *cobra.Command, args []string) error {
		planned, err := plan(Service(f), args)
		if err != nil {
			return err
		}

		return execute(f, c, copts, planned)
	}

	return cmd
}

func execute(f *factory.Factory, c *cobra.Command, copts aicmd.ConfirmOpts, planned *Planned) error {
	tier := cmdmeta.Tier(c)

	if len(planned.Dangerous) > 0 {
		if cmdmeta.MaxTierOf(c) != cmdmeta.TierDangerous {
			return clierr.New(clierr.CodeError, "internal: %s escalates to dangerous but its max tier is %s",
				cmdmeta.RelPath(c), cmdmeta.MaxTierOf(c))
		}

		tier = cmdmeta.TierDangerous
	}

	plan := aicmd.NewPlan(cmdmeta.RelPath(c), tier, aicmd.TargetOf(f))
	for _, s := range planned.Steps {
		plan.Add(s.Item)
	}

	for _, n := range planned.Notes {
		plan.Note(n)
	}

	for _, r := range planned.Dangerous {
		plan.Note("dangerous: " + r)
	}

	if len(planned.Steps) == 0 && !copts.DryRun {
		if planned.Unchanged == nil {
			return clierr.New(clierr.CodeError, "nothing to do")
		}

		return aicmd.PrintAction(f, *planned.Unchanged)
	}

	proceed, err := aicmd.Confirm(f, copts, plan)
	if !proceed || err != nil {
		return err
	}

	responses := make([][]byte, 0, len(planned.Steps))

	for _, s := range planned.Steps {
		resp, runErr := s.Run()
		if runErr != nil {
			return runErr
		}

		responses = append(responses, resp)
	}

	if planned.Output != nil {
		return planned.Output(responses)
	}

	if planned.Result == nil {
		return aicmd.PrintAction(f, aicmd.Action{Status: "done"})
	}

	action, err := planned.Result(responses)
	if err != nil {
		return err
	}

	return aicmd.PrintAction(f, action)
}

// Item builds a plan item.
func Item(action, method, path, kind, id, desc string) aicmd.PlanItem {
	return aicmd.PlanItem{Action: action, Method: method, Path: path, Kind: kind, ID: id, Description: desc}
}

// WithBefore sets the item's before-state digest.
func WithBefore(it aicmd.PlanItem, before []byte) aicmd.PlanItem {
	it.BeforeDigest = aicmd.BeforeDigest(before)

	return it
}

// WithBody sets the item's request-body digest.
func WithBody(it aicmd.PlanItem, body any) aicmd.PlanItem {
	it.BodyDigest = aicmd.BodyDigest(body)

	return it
}

// IsNotFound reports a 404 from the server.
func IsNotFound(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == 404
}

// ConfirmGone is the read-back of a delete: the GET must answer 404. A
// object still there is exit 6 (the observed state is not the intended one).
func ConfirmGone(kind, id string, get func() ([]byte, error)) (aicmd.Action, error) {
	_, err := get()

	switch {
	case IsNotFound(err):
		return aicmd.Action{ID: id, Status: "deleted", Fields: map[string]any{"kind": kind, "present": false}}, nil
	case err == nil:
		return aicmd.Action{}, clierr.Conflict("the %s is still present after the delete", kind).
			WithHint("read it again; another writer may have re-created it")
	default:
		return aicmd.Action{}, err
	}
}

// Expect checks an observed value against the intended one: a mismatch is
// exit 6 with both values in the details.
func Expect(field, observed, intended string) error {
	if observed == intended {
		return nil
	}

	return clierr.Conflict("the read-back %s is %q, not %q", field, clierr.Sanitize(observed), intended).
		WithDetails(map[string]any{"field": field, "observed": observed, "intended": intended})
}
