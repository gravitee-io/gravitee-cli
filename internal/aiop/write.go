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

package aiop

import (
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

func clientValidPrintable(id string) error { return client.ValidatePrintableID(id) }

// Write is one planned write or dangerous operation (SEC-05). Build it with
// the before-state already read, then call Run.
type Write struct {
	F    *factory.Factory
	Cmd  *cobra.Command
	Opts aicmd.ConfirmOpts
	// Tier is the plan tier: the leaf's base tier, or the escalated tier
	// a runtime check computed (T7). Confirm never lets it fall below the
	// leaf's base tier.
	Tier  string
	Items []aicmd.PlanItem
	Notes []string
	// Unchanged is printed when Items is empty: the object is already in
	// the requested state, so nothing is sent (idempotent re-run).
	Unchanged aicmd.Action
	// Target overrides the plan and result target when the write goes to
	// another install or environment than the command's context (a
	// promotion): the plan, the confirm token and the protected check then
	// name the install that receives the write (SEC-07). Nil means the
	// command's context.
	Target *aicmd.Target
}

// Run prints the plan for --dry-run, refuses without a valid confirmation
// when the tier needs one (exit 2, zero mutating calls), else runs exec and
// prints its observed result with the target.
func (w *Write) Run(exec func() (aicmd.Action, error)) error {
	target := aicmd.TargetOf(w.F)
	if w.Target != nil {
		target = *w.Target
	}

	plan := aicmd.NewPlan(LeafPath(w.Cmd), w.Tier, target)
	for _, it := range w.Items {
		plan.Add(it)
	}

	for _, n := range w.Notes {
		plan.Note(n)
	}

	if len(w.Items) == 0 && !w.Opts.DryRun {
		act := w.Unchanged
		if act.Status == "" {
			act.Status = "unchanged"
		}

		act.Target = &target

		return aicmd.PrintAction(w.F, act)
	}

	proceed, err := aicmd.Confirm(w.F, w.Opts, plan)
	if err != nil || !proceed {
		return err
	}

	act, err := exec()
	if err != nil {
		return err
	}

	act.Target = &target

	return aicmd.PrintAction(w.F, act)
}

// AddFlags registers --dry-run, --confirm and --yes.
func AddFlags(cmd *cobra.Command, opts *aicmd.ConfirmOpts) {
	aicmd.AddConfirmFlags(cmd, opts)
}

// Mismatch is the exit-6 read-back failure: the observed state after the
// write differs from the intended state (05 §4.2 Read-back).
func Mismatch(what string, want, got any) error {
	return clierr.Conflict("read-back mismatch: %s is %q after the write, expected %q",
		what, clierr.Sanitize(fmt.Sprint(got)), clierr.Sanitize(fmt.Sprint(want))).
		WithHint("another writer may have changed the object; read it again before retrying")
}
