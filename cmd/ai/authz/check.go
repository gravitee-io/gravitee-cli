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
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// Decisions the evaluate API returns (default-deny is FORBID too, with
// no reason). The gateway's decision log records a default deny as
// NOT_APPLICABLE.
const (
	decisionPermit        = "PERMIT"
	decisionForbid        = "FORBID"
	decisionNotApplicable = "NOT_APPLICABLE"
)

// defaultDenyDetail explains a default deny in the table.
const defaultDenyDetail = "default deny: no policy applies (the gateway decision log records NOT_APPLICABLE)"

// checkResult is one evaluated request: the request echoed and the server
// verdict.
type checkResult struct {
	Principal string   `json:"principal"`
	Action    string   `json:"action"`
	Resource  string   `json:"resource"`
	Decision  string   `json:"decision,omitempty"`
	Reasons   []string `json:"reasons"`
	Errors    []string `json:"errors"`
	// DefaultDeny marks a deny that no policy decided: FORBID with no
	// reason, or NOT_APPLICABLE.
	DefaultDeny bool `json:"defaultDeny,omitempty"`
}

// isDefaultDeny reports a deny no policy decided.
func (r checkResult) isDefaultDeny() bool {
	return r.Decision == decisionNotApplicable || (r.Decision == decisionForbid && len(r.Reasons) == 0 && len(r.Errors) == 0)
}

// checkOutput is the `authz check -o json` document.
type checkOutput struct {
	Results       []checkResult `json:"results"`
	IncludeDrafts bool          `json:"includeDrafts"`
	Expect        string        `json:"expect,omitempty"`
}

var intRE = regexp.MustCompile(`^-?[0-9]{1,18}$`)

// contextValue types a --context-attr value: true/false → bool, an integer →
// number, anything else → string. GAPL compares numbers only with numbers,
// so a numeric value is sent as a JSON number.
func contextValue(v string) any {
	switch {
	case v == "true" || v == "false":
		return v == "true"
	case intRE.MatchString(v):
		n, _ := strconv.ParseInt(v, 10, 64)

		return n
	}

	return v
}

// actionRef accepts Action::"x" or a bare action name (wrapped).
func actionRef(a string) (string, error) {
	if !strings.Contains(a, "::") {
		data, _ := json.Marshal(a)

		return "Action::" + string(data), nil
	}

	if _, err := parseRef("action", a); err != nil {
		return "", err
	}

	return a, nil
}

func newCheckCmd(f *factory.Factory) *cobra.Command {
	var (
		in            checkInput
		expect        string
		includeDrafts bool
	)

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Evaluate an authorization request (dry decision)",
		Long: "Ask the authz module for a decision on one request (or a batch with -f), without enforcing anything. " +
			"References are Type::\"id\"; the principal may have an empty id (User::\"\"), the shape the gateway " +
			"sends for an API-key or keyless caller, which has no subject; a bare --action is sent as Action::\"<name>\" (an MCP tool call's action " +
			"is the server-prefixed tool name). --context-attr k=v (repeatable) sends true/false as booleans and integers as numbers. " +
			"(--context is the global config-context flag.) --include-drafts also evaluates DRAFT policies. --expect PERMIT|FORBID (DENY is FORBID: default-deny " +
			"answers FORBID) exits 10 on any other decision; a request the server could not evaluate also exits 10. " +
			"A deny that no policy decided (default deny: FORBID with no reason, or NOT_APPLICABLE) reads " +
			"'FORBID (default deny)' in the table and defaultDeny: true in -o json; the gateway's decision log " +
			"('gctl ai observe decisions') records the same live call as NOT_APPLICABLE, and both answer 403. " +
			"--expect FORBID matches NOT_APPLICABLE too.",
		Example: `  gctl ai authz check --principal 'User::"8c1f…"' --action github.list_issues --resource 'MCPTool::"github.list_issues"'
  gctl ai authz check --principal 'User::"u1"' --action 'Action::"github.list_issues"' --resource 'MCPTool::"github.list_issues"' --context-attr page_size=30 --expect FORBID
  gctl ai authz check -f requests.json --include-drafts -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			want, err := enumFlag("expect", expect, decisionPermit, decisionForbid, "DENY")
			if err != nil {
				return err
			}

			if want == "DENY" {
				want = decisionForbid
			}

			req, err := checkRequests(f, in)
			if err != nil {
				return err
			}

			req.IncludeDrafts = req.IncludeDrafts || includeDrafts

			raw, err := f.AI().EvaluateAuthz(req)
			if err != nil {
				return err
			}

			out := checkOutput{IncludeDrafts: req.IncludeDrafts, Expect: want, Results: mergeResults(req, raw)}

			if err := printCheck(f, out); err != nil {
				return err
			}

			return checkVerdict(out, want)
		},
	}

	cmd.Flags().StringVar(&in.principal, "principal", "", `Principal reference, for example 'User::"<sub>"' ('User::""' for an API-key or keyless caller)`)
	cmd.Flags().StringVar(&in.action, "action", "", `Action: 'Action::"<server>.<tool>"' or the bare name`)
	cmd.Flags().StringVar(&in.resource, "resource", "", `Resource reference, for example 'MCPTool::"<server>.<tool>"'`)
	cmd.Flags().StringArrayVar(&in.contextKV, "context-attr", nil, "Request context attribute key=value (repeatable)")
	cmd.Flags().StringVar(&in.contextFile, "context-file", "", "JSON object of context attributes")
	cmd.Flags().BoolVar(&includeDrafts, "include-drafts", false, "Also evaluate DRAFT policies")
	cmd.Flags().StringVar(&expect, "expect", "", "Expected decision: PERMIT or FORBID (DENY); exit 10 otherwise")
	cmd.Flags().StringVarP(&in.file, "file", "f", "", `JSON batch: [{principal, action, resource, context}] or {"requests": [...], "includeDrafts": bool}`)
	cmdmeta.FlagEnum(cmd, "expect", decisionPermit, decisionForbid, "DENY")

	return roExcludedPost(read(cmd), "it answers a decision for any principal and resource you name")
}

// checkInput holds the request flags of check.
type checkInput struct {
	principal, action, resource, contextFile, file string
	contextKV                                      []string
}

func checkRequests(f *factory.Factory, in checkInput) (gamma.AuthzEvaluateRequest, error) {
	var (
		req gamma.AuthzEvaluateRequest
		err error
	)

	if in.file != "" {
		req, err = batchRequests(f, in)
	} else {
		req, err = singleRequest(f, in)
	}

	if err != nil {
		return req, err
	}

	if len(req.Requests) == 0 {
		return req, clierr.Usage("no requests to evaluate")
	}

	for i := range req.Requests {
		if err := normaliseCell(&req.Requests[i]); err != nil {
			return req, err
		}
	}

	return req, nil
}

func batchRequests(f *factory.Factory, in checkInput) (gamma.AuthzEvaluateRequest, error) {
	var req gamma.AuthzEvaluateRequest

	if in.principal != "" || in.action != "" || in.resource != "" {
		return req, clierr.Usage("pass either -f or --principal/--action/--resource, not both")
	}

	raw, err := readJSON(f, in.file)
	if err != nil {
		return req, err
	}

	if json.Unmarshal(raw, &req.Requests) == nil {
		return req, nil
	}

	if json.Unmarshal(raw, &req) != nil {
		return req, clierr.Usage(`-f must hold [{principal, action, resource}] or {"requests": [...]}`)
	}

	return req, nil
}

func singleRequest(f *factory.Factory, in checkInput) (gamma.AuthzEvaluateRequest, error) {
	var req gamma.AuthzEvaluateRequest

	if in.principal == "" || in.action == "" || in.resource == "" {
		return req, clierr.Usage("--principal, --action and --resource are required (or -f for a batch)")
	}

	ctx := map[string]any{}

	if in.contextFile != "" {
		m, err := readJSONObject(f, in.contextFile)
		if err != nil {
			return req, err
		}

		ctx = m
	}

	for _, p := range in.contextKV {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return req, clierr.Usage("invalid --context-attr %q: want key=value", clierr.Sanitize(p))
		}

		ctx[k] = contextValue(v)
	}

	cell := gamma.AuthzEvaluateCell{Principal: in.principal, Action: in.action, Resource: in.resource}
	if len(ctx) > 0 {
		cell.Context = ctx
	}

	req.Requests = []gamma.AuthzEvaluateCell{cell}

	return req, nil
}

// normaliseCell validates the references and wraps a bare action.
func normaliseCell(c *gamma.AuthzEvaluateCell) error {
	if _, err := parsePrincipalRef(c.Principal); err != nil {
		return err
	}

	if _, err := parseRef("resource", c.Resource); err != nil {
		return err
	}

	a, err := actionRef(c.Action)
	if err != nil {
		return err
	}

	c.Action = a

	return nil
}

func mergeResults(req gamma.AuthzEvaluateRequest, raw []byte) []checkResult {
	var res struct {
		Results []struct {
			Decision string   `json:"decision"`
			Reasons  []string `json:"reasons"`
			Errors   []string `json:"errors"`
		} `json:"results"`
	}

	_ = json.Unmarshal(raw, &res)

	out := make([]checkResult, len(req.Requests))

	for i, c := range req.Requests {
		out[i] = checkResult{Principal: c.Principal, Action: c.Action, Resource: c.Resource, Reasons: []string{}, Errors: []string{}}

		if i < len(res.Results) {
			r := res.Results[i]
			out[i].Decision = r.Decision

			if r.Reasons != nil {
				out[i].Reasons = r.Reasons
			}

			if r.Errors != nil {
				out[i].Errors = r.Errors
			}

			out[i].DefaultDeny = out[i].isDefaultDeny()
		} else {
			out[i].Errors = []string{"the server returned no result for this request"}
		}
	}

	return out
}

func printCheck(f *factory.Factory, out checkOutput) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(out)
	case printer.FormatID:
		return clierr.Usage("-o id is not supported by check: a decision has no id").WithHint("use -o table, json or yaml")
	}

	if f.Quiet {
		return nil
	}

	var b strings.Builder

	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)

	if !f.NoHeaders {
		_, _ = fmt.Fprintln(w, "PRINCIPAL\tACTION\tRESOURCE\tDECISION\tDETAIL")
	}

	for _, r := range out.Results {
		detail := strings.Join(r.Reasons, ",")
		if len(r.Errors) > 0 {
			detail = strings.Join(r.Errors, "; ")
		}

		decision := r.Decision
		switch {
		case decision == "":
			decision = "ERROR"
		case r.DefaultDeny:
			decision += " (default deny)"
			if detail == "" {
				detail = defaultDenyDetail
			}
		}

		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", aicmd.Cell(r.Principal), aicmd.Cell(r.Action), aicmd.Cell(r.Resource),
			aicmd.Cell(decision), aicmd.Cell(detail))
	}

	_ = w.Flush()

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}

func checkVerdict(out checkOutput, want string) error {
	failed, mismatched := 0, 0

	for _, r := range out.Results {
		switch {
		case r.Decision == "":
			failed++
		case want != "" && r.Decision != want && (want != decisionForbid || r.Decision != decisionNotApplicable):
			mismatched++
		}
	}

	switch {
	case failed > 0:
		return clierr.Findings("%d request(s) could not be evaluated", failed).
			WithHint(`check the references: each must be Type::"id"`)
	case mismatched > 0:
		return clierr.Findings("%d of %d decision(s) differ from --expect %s", mismatched, len(out.Results), want)
	}

	return nil
}
