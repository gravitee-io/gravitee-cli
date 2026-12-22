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
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/gapl"
	"gravitee.io/gctl/internal/printer"
)

// lintFinding is one finding with its source (a file or a policy id).
type lintFinding struct {
	Source   string `json:"source"`
	PolicyID string `json:"policyId,omitempty"`
	Name     string `json:"name,omitempty"`
	gapl.Finding
}

// lintOutput is the `authz lint -o json` document.
type lintOutput struct {
	Findings []lintFinding `json:"findings"`
	Checked  int           `json:"checked"`
	Errors   int           `json:"errors"`
	Warnings int           `json:"warnings"`
}

// lintSource is one text to lint.
type lintSource struct {
	source, policyID, name, text string
}

func newLintCmd(f *factory.Factory) *cobra.Command {
	var (
		policies    []string
		allDeployed bool
		rules       []string
	)

	cmd := &cobra.Command{
		Use:   "lint [file|-]",
		Short: "Lint GAPL policy text locally",
		Long: "Lint GAPL policy text with the gctl rules GAPL-001…010 (a tokenizer plus pattern rules; each rule " +
			"names the server version it was verified on). Lint a file or stdin offline, stored policies with " +
			"--policy <id> (repeatable), or every DEPLOYED policy with --all-deployed. --rules keeps only the " +
			"listed rule ids. Exits 10 when an error-severity finding remains. With --all-deployed, GAPL-007 is " +
			"reported only when an AGENT policy is deployed.",
		Example: `  gctl ai authz lint policy.gapl
  gctl ai authz policy get 3f6304a1-0630-4cd7-a6f3-4c93dbb82bd7 --text | gctl ai authz lint -
  gctl ai authz lint --all-deployed -o json`,
		Args: aicmd.MaximumArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runLint(f, args, policies, allDeployed, rules)
		},
	}

	cmd.Flags().StringArrayVar(&policies, "policy", nil, "Lint the stored text of this policy id (repeatable)")
	cmd.Flags().BoolVar(&allDeployed, "all-deployed", false, "Lint every DEPLOYED policy")
	cmd.Flags().StringSliceVar(&rules, "rules", nil, "Report only these rule ids (comma-separated)")

	// The file form calls nothing, so it needs no context; the stored
	// forms read policies through the usual setup.
	cmdmeta.LocalUnless(cmd, "policy", "all-deployed")

	return read(cmd)
}

func lintSources(f *factory.Factory, args, policies []string, allDeployed bool) ([]lintSource, bool, error) {
	modes := 0

	for _, on := range []bool{len(args) == 1, len(policies) > 0, allDeployed} {
		if on {
			modes++
		}
	}

	if modes != 1 {
		return nil, false, clierr.Usage("lint one of: a file (or - for stdin), --policy <id>, or --all-deployed")
	}

	switch {
	case len(args) == 1:
		data, err := readInput(f, args[0], "the file")
		if err != nil {
			return nil, false, err
		}

		name := args[0]
		if name == "-" {
			name = "stdin"
		}

		return []lintSource{{source: name, text: string(data)}}, false, nil
	case len(policies) > 0:
		var out []lintSource

		for _, id := range policies {
			raw, err := f.AI().GetAuthzPolicy(id)
			if err != nil {
				return nil, false, err
			}

			m := object(raw)
			out = append(out, lintSource{source: "policy " + id, policyID: id, name: str(m, "name"), text: str(m, "policyText")})
		}

		return out, false, nil
	}

	all, err := f.AI().ListAuthzPolicies(gamma.ListOpts{All: true}, statusDeployed)
	if err != nil {
		return nil, false, err
	}

	agent := false
	out := make([]lintSource, 0, len(all.Items))

	for _, raw := range all.Items {
		m := object(raw)
		if str(m, "status") != statusDeployed {
			continue
		}

		if str(m, "policyType") == "AGENT" {
			agent = true
		}

		out = append(out, lintSource{source: "policy " + str(m, "id"), policyID: str(m, "id"), name: str(m, "name"), text: str(m, "policyText")})
	}

	return out, agent, nil
}

func printLint(f *factory.Factory, out lintOutput) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(out)
	case printer.FormatID:
		return clierr.Usage("-o id is not supported by lint").WithHint("use -o table, json or yaml")
	}

	if f.Quiet {
		return nil
	}

	var b strings.Builder

	if len(out.Findings) == 0 {
		fmt.Fprintf(&b, "No findings in %d text(s).\n", out.Checked)
	} else {
		w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)

		if !f.NoHeaders {
			_, _ = fmt.Fprintln(w, "SOURCE\tPOSITION\tSEVERITY\tRULE\tMESSAGE")
		}

		for _, fd := range out.Findings {
			_, _ = fmt.Fprintf(w, "%s\t%d:%d\t%s\t%s\t%s\n", aicmd.Cell(fd.Source), fd.Line, fd.Col, fd.Severity, fd.Rule, aicmd.Cell(fd.Message))
		}

		_ = w.Flush()
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))
	if err == nil && len(out.Findings) > 0 {
		p.Hint("%d error(s), %d warning(s) in %d text(s).", out.Errors, out.Warnings, out.Checked)
	}

	return err
}

func runLint(f *factory.Factory, args, policies []string, allDeployed bool, rules []string) error {
	sources, agentDeployed, err := lintSources(f, args, policies, allDeployed)
	if err != nil {
		return err
	}

	out := lintOutput{Findings: []lintFinding{}, Checked: len(sources)}

	for _, src := range sources {
		findings := gapl.Lint(src.text)
		if src.policyID != "" { // a stored policy: the server knows its groups
			findings = lintStored(f, src.text)
		}

		for _, fd := range findings {
			if len(rules) > 0 && !slices.Contains(rules, fd.Rule) {
				continue
			}

			if allDeployed && fd.Rule == gapl.RuleBroadGroupPermit && !agentDeployed {
				continue
			}

			out.Findings = append(out.Findings, lintFinding{Source: src.source, PolicyID: src.policyID, Name: src.name, Finding: fd})

			if fd.Severity == gapl.SeverityError {
				out.Errors++
			} else {
				out.Warnings++
			}
		}
	}

	if err := printLint(f, out); err != nil {
		return err
	}

	if out.Errors > 0 {
		return clierr.Findings("%d GAPL lint error(s) in %d text(s)", out.Errors, out.Checked)
	}

	return nil
}
