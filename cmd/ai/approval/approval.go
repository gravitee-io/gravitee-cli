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
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

const approvalsPath = "{AIM}/approvals"

// statuses are the stored approval statuses (spec ApprovalStatus).
var statuses = []string{"PENDING", "APPROVED", "EXECUTING", "EXECUTED", "REJECTED", "EXPIRED"}

var approvalColumns = []aicmd.Column{
	leaf.Col("id", "id"),
	leaf.Col("status", "status"),
	leaf.Col("api", "apiName"),
	leaf.Col("tool", "toolName"),
	leaf.Col("rule", "rule.name"),
	leaf.Col("application", "caller.applicationName"),
	leaf.Col("verdict", "decision.verdict"),
	leaf.Col("decided by", "decision.decidedByName"),
	leaf.Col("expires", "expiresAt"),
	leaf.Col("can decide", "canDecide"),
}

// queryFlags narrow the approval list and export.
type queryFlags struct {
	q gamma.ApprovalQuery
}

func (qf *queryFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringSliceVar(&qf.q.Status, "status", nil, "Only these statuses: "+strings.Join(statuses, ", "))
	cmdmeta.FlagEnum(cmd, "status", statuses...)
	cmd.Flags().StringVar(&qf.q.APIID, "api", "", "Only the approvals of this API id")
	cmd.Flags().StringVar(&qf.q.RuleID, "rule", "", "Only the approvals of this rule id")
	cmd.Flags().StringVar(&qf.q.Tool, "tool", "", "Only the approvals of this tool name")
	cmd.Flags().StringVar(&qf.q.Search, "search", "", "Free-text search")
	cmd.Flags().BoolVar(&qf.q.Decidable, "decidable", false, "Only the approvals you can decide now")
	cmd.Flags().BoolVar(&qf.q.ActiveGrant, "active-grant", false, "Only the time-based approvals still letting calls through")
}

func (qf *queryFlags) validate() error {
	for _, s := range qf.q.Status {
		if !contains(statuses, s) {
			return clierr.Usage("invalid --status %q", clierr.Sanitize(s)).WithHint("allowed values are " + strings.Join(statuses, ", "))
		}
	}

	if qf.q.Decidable && qf.q.ActiveGrant {
		return clierr.Usage("--decidable and --active-grant cannot be combined")
	}

	return nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}

func readLeaf(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var (
		qf   queryFlags
		page aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List approval requests",
		Long: "List the approval requests you may see, newest first (with --decidable, the least time left first). " +
			"Each item carries the same fields as 'approval get' (caller, rule, decision with verdict and decidedBy/" +
			"decidedByName; the requester is caller.applicationId/applicationName); the table shows the verdict and " +
			"who decided. The status moves while an approved call runs (APPROVED -> EXECUTING -> EXECUTED), so two " +
			"reads a moment apart can differ: read 'approval get' for the current one.",
		Example: `  gctl ai approval list --status PENDING
  gctl ai approval list --decidable -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := qf.validate(); err != nil {
				return err
			}

			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().ListApprovals(qf.q, leaf.PageFlags(page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, p, approvalColumns)
		},
	}

	qf.add(cmd)
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show an approval request",
		Long: "Show one approval request: the tool call, its caller, the rule and who may decide it. Arguments " +
			"are shown while the server keeps them, redacted.",
		Example: `  gctl ai approval get <id> -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetApproval(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	cmdmeta.UntrustedOutputFields(cmd, "arguments", "toolName", "caller")

	return readLeaf(cmd)
}

// validityRE is "once" or a number of minutes ("30", "30m").
var validityRE = regexp.MustCompile(`^(once|ONCE|(\d{1,4})m?)$`)

// parseValidity returns the ValidityRequest of --validity.
func parseValidity(s string) (map[string]any, error) {
	m := validityRE.FindStringSubmatch(s)
	if m == nil {
		return nil, clierr.Usage("invalid --validity %q: use once or a number of minutes (1-1440), e.g. 30m", clierr.Sanitize(s))
	}

	if m[2] == "" {
		return map[string]any{"scope": "ONCE"}, nil
	}

	n, _ := strconv.Atoi(m[2])
	if n < 1 || n > 1440 {
		return nil, clierr.Usage("--validity must be between 1 and 1440 minutes, got %d", n)
	}

	return map[string]any{"scope": "TIMED", "minutes": n}, nil
}
