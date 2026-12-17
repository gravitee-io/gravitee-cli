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

package approval

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// approvedStatuses are the statuses an approved call can be in right after
// the decision (it may already run or have run).
var approvedStatuses = []string{"APPROVED", "EXECUTING", "EXECUTED"}

type decideFlags struct {
	opts     aicmd.ConfirmOpts
	reason   string
	validity string
	approve  bool
	deny     bool
}

// body validates the flags and returns the decision body and its tier:
// --deny is a write, --approve dangerous (07 T6a: an injected agent
// approving its own request is a direct bypass).
func (d *decideFlags) body() (map[string]any, string, error) {
	if d.approve == d.deny {
		return nil, "", clierr.Usage("pass exactly one of --approve or --deny")
	}

	if d.deny {
		if strings.TrimSpace(d.reason) == "" {
			return nil, "", clierr.Usage("--deny needs a --reason")
		}

		if len(d.reason) > 1000 {
			return nil, "", clierr.Usage("--reason is longer than 1000 characters")
		}

		return map[string]any{"verdict": "REJECT", "reason": d.reason}, cmdmeta.TierWrite, nil
	}

	validity, err := parseValidity(d.validity)
	if err != nil {
		return nil, "", err
	}

	body := map[string]any{"verdict": "APPROVE", "validity": validity}
	if d.reason != "" {
		body["reason"] = d.reason
	}

	return body, cmdmeta.TierDangerous, nil
}

func newDecideCmd(f *factory.Factory) *cobra.Command {
	d := &decideFlags{}

	cmd := &cobra.Command{
		Use:   "decide <id>",
		Short: "Approve or deny an approval request",
		Long: "Decide a pending approval request. --deny (with --reason) is a write; --approve is dangerous and " +
			"always needs the confirm token of its plan, because approving lets a held tool call run. " +
			"--validity once (default) approves this call only; --validity 30m lets identical calls of the same " +
			"caller through for 30 minutes.\n\n" +
			"The confirm token binds the whole decision it was planned for: --approve, --validity and --reason " +
			"(the reason is sent with the verdict). Plan with the exact flags you will confirm with: a token from " +
			"a dry run without --reason (or with another reason or validity) is refused with exit 6 and nothing " +
			"is sent; plan again to get a token for the new flags.",
		Example: `  gctl ai approval decide <id> --deny --reason "not during the freeze"
  gctl ai approval decide <id> --approve --dry-run
  gctl ai approval decide <id> --approve --validity 30m --confirm <token>

  # With a reason: pass the same --reason on the dry run and on the confirmed run
  gctl ai approval decide <id> --approve --reason "change ticket approved" --dry-run
  gctl ai approval decide <id> --approve --reason "change ticket approved" --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			body, tier, err := d.body()
			if err != nil {
				return err
			}

			return runDecide(f, c, d.opts, args[0], body, tier)
		},
	}

	cmd.Flags().BoolVar(&d.approve, "approve", false, "Approve the call (dangerous)")
	cmd.Flags().BoolVar(&d.deny, "deny", false, "Reject the call (needs --reason)")
	cmd.Flags().StringVar(&d.reason, "reason", "", "Why (required with --deny, at most 1000 characters)")
	cmd.Flags().StringVar(&d.validity, "validity", "once", "With --approve: once, or a number of minutes (1-1440) such as 30m")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.SecurityRelevant(cmd)

	return leaf.MarkWrite(cmd, cmdmeta.TierDangerous, &d.opts)
}

func runDecide(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, id string, body map[string]any, tier string) error {
	before, err := f.AI().GetApproval(id)
	if err != nil {
		return err
	}

	state := leaf.Observed(before, "status", "canDecide")
	if st, _ := state["status"].(string); st != "PENDING" {
		return clierr.Conflict("the approval is not pending (status %s): nothing to decide", clierr.Sanitize(st))
	}

	verdict, _ := body["verdict"].(string)

	return leaf.Run(f, leaf.Mutation{
		Cmd: c, Opts: opts, Tier: tier, Body: body,
		Items: []aicmd.PlanItem{leaf.Item(strings.ToLower(verdict), http.MethodPost, approvalsPath+"/"+id+"/_decide", "approval", id, body, stable(before))},
		Notes: decideNotes(verdict, state),
		Do: func() (aicmd.Action, error) {
			if _, err := f.AI().DecideApproval(id, body); err != nil {
				return aicmd.Action{}, err
			}

			back, err := f.AI().GetApproval(id)
			if err != nil {
				return aicmd.Action{}, err
			}

			observed := leaf.Observed(back, "status", "decision", "grant")
			st, _ := observed["status"].(string)

			if (verdict == "REJECT" && st != "REJECTED") || (verdict == "APPROVE" && !contains(approvedStatuses, st)) {
				return aicmd.Action{}, clierr.Conflict("the approval is %s after the decision", clierr.Sanitize(st))
			}

			return aicmd.Action{ID: id, Status: map[string]string{"APPROVE": "approved", "REJECT": "rejected"}[verdict], Fields: observed}, nil
		},
	})
}

func decideNotes(verdict string, state map[string]any) []string {
	notes := []string{}

	if verdict == "APPROVE" {
		notes = append(notes, "approving lets the held tool call run on the gateway")
	}

	if can, ok := state["canDecide"].(bool); ok && !can {
		notes = append(notes, "the server reports canDecide=false for this token: the decision will be refused")
	}

	return notes
}

func newEndCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "end <id>",
		Short: "End an approved tool session",
		Long: "End a time-based approval before its minutes are over: gateways let no more identical calls " +
			"through on it (within 5 to 10 seconds). The read-back must show the grant ended (grant.endedAt), else " +
			"exit 6. A grant that already ended is reported unchanged and nothing is sent. Dangerous.",
		Example: `  gctl ai approval end <id> --dry-run`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetApproval(id)
			if err != nil {
				return err
			}

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous,
				Items: []aicmd.PlanItem{leaf.Item("end", http.MethodPost, approvalsPath+"/"+id+"/_end", "approval", id, nil, stable(before))},
				Do: func() (aicmd.Action, error) {
					if _, err := f.AI().EndApproval(id); err != nil {
						return aicmd.Action{}, err
					}

					back, err := f.AI().GetApproval(id)
					if err != nil {
						return aicmd.Action{}, err
					}

					observed := leaf.Observed(back, "status", "grant")
					if ended, _ := leaf.Dig(observed, "grant.endedAt").(string); ended == "" {
						return aicmd.Action{}, clierr.Conflict("the approval's grant is not ended after the end (no grant.endedAt in the read-back)").
							WithHint("re-read it with `gctl ai approval get " + clierr.Sanitize(id) + "`")
					}

					return aicmd.Action{ID: id, Status: "ended", Fields: observed}, nil
				},
			}

			// A grant that already ended needs nothing: a re-run sends no
			// POST (status unchanged).
			current := leaf.Observed(before, "status", "grant")
			if ended, _ := leaf.Dig(current, "grant.endedAt").(string); ended != "" {
				return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: current})
			}

			return leaf.Run(f, m)
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}

// stable drops the per-response serverTime of an approval, so the plan's
// before-digest changes only when the approval does (a confirm token from
// --dry-run must still match on the next run).
func stable(approval []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(approval, &m) != nil {
		return approval
	}

	delete(m, "serverTime")

	out, err := json.Marshal(m)
	if err != nil {
		return approval
	}

	return out
}
