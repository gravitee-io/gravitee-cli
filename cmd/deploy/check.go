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

package deploy

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/deploy"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type checkOpts struct {
	file, template, kind, version, product string
	fragment, strict, listRules            bool
	rules                                  []string
}

// checkOutput is the `deploy check -o json` document.
type checkOutput struct {
	deploy.Report
	Template   string             `json:"template,omitempty"`
	KnownIssue *deploy.KnownIssue `json:"knownIssue,omitempty"`
}

func newCheckCmd(f *factory.Factory) *cobra.Command {
	o := &checkOpts{}

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Lint a Docker Compose or Helm values file (structure, versions, known pitfalls)",
		Long: "Lint a deployment file locally. Rules (see --list-rules): Compose structure (the specification's " +
			"keys, undefined services, networks and volumes, ports, interpolation), Helm values against the known " +
			"keys of the pinned official chart for the version, version consistency (every Gravitee component on " +
			"one version, the target version, plugin releases known to break on a core) and field pitfalls (licence " +
			"mounts, management API heap for the AIM workflow engine, the AIM private-endpoint opt-out, " +
			"AIM_WORKFLOW_GATEWAY_ORIGIN, localhost targets inside containers, inline secrets, default admin " +
			"credentials, unpinned tags, datastore healthchecks and volumes, Gamma enabled on the management API and " +
			"every gateway when the file uses Gamma, the Gamma console origin in the CORS list, the AM data plane " +
			"MongoDB and AM gateway URL). Each finding has a rule id, severity, " +
			"message, fix and docs link. Exits 10 when an error remains (--strict: a warning too). The kind, " +
			"product and version are inferred when not given. --template checks a catalogued template instead of " +
			"a file. A licence file the Compose file mounts by relative path is read to tell base64 text from the " +
			"decoded binary; its content is never printed.",
		Example: `  gctl deploy check -f docker-compose.yml --version 4.14
  gctl deploy check -f values.yaml --kind helm -o json
  gctl deploy check --template apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1
  gctl deploy check --list-rules -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runCheck(f, o)
		},
	}

	cmd.Flags().StringVarP(&o.file, "file", "f", "", "The file to check; - reads stdin")
	cmd.Flags().StringVar(&o.template, "template", "", "Check a catalogued template instead of a file")
	cmd.Flags().StringVar(&o.kind, "kind", "", "compose or helm (inferred when empty)")
	cmd.Flags().StringVar(&o.version, "version", "", "Target version (major.minor, e.g. 4.14): picks the chart and flags other versions")
	cmd.Flags().StringVar(&o.product, "product", "", "apim or am (inferred when empty)")
	cmd.Flags().BoolVar(&o.fragment, "fragment", false, "The file is an override or partial file: skip completeness rules")
	cmd.Flags().BoolVar(&o.strict, "strict", false, "Exit 10 on warnings too")
	cmd.Flags().StringSliceVar(&o.rules, "rules", nil, "Report only these rule ids (comma-separated)")
	cmd.Flags().BoolVar(&o.listRules, "list-rules", false, "List every rule and exit")

	return read(cmd)
}

func (o *checkOpts) validate() error {
	for _, err := range []error{validKind(o.kind), validProduct(o.product), validVersion(o.version)} {
		if err != nil {
			return err
		}
	}

	if o.listRules {
		return nil
	}

	if (o.file == "") == (o.template == "") {
		return clierr.Usage("check one of: -f <file> (or - for stdin), or --template <id>")
	}

	for _, r := range o.rules {
		if _, ok := deploy.RuleByID(r); !ok {
			return clierr.Usage("unknown rule %q", clierr.Sanitize(r)).WithHint("run 'gctl deploy check --list-rules'")
		}
	}

	return nil
}

func runCheck(f *factory.Factory, o *checkOpts) error {
	if err := o.validate(); err != nil {
		return err
	}

	if o.listRules {
		return printRules(f)
	}

	out, err := checkSource(f, o)
	if err != nil {
		return err
	}

	if len(o.rules) > 0 {
		out.Report = filterRules(out.Report, o.rules)
	}

	if err := printCheck(f, out); err != nil {
		return err
	}

	if out.Errors > 0 || (o.strict && out.Warnings > 0) {
		return clierr.Findings("%d error(s), %d warning(s) in %s", out.Errors, out.Warnings, clierr.Sanitize(out.Source))
	}

	return nil
}

func checkSource(f *factory.Factory, o *checkOpts) (checkOutput, error) {
	opts := deploy.CheckOptions{Kind: o.kind, Version: o.version, Product: o.product, Fragment: o.fragment}

	if o.template != "" {
		idx, err := catalog()
		if err != nil {
			return checkOutput{}, err
		}

		t, err := findTemplate(idx, o.template)
		if err != nil {
			return checkOutput{}, err
		}

		body, err := deploy.Body(t)
		if err != nil {
			return checkOutput{}, clierr.New(clierr.CodeError, "%s", err.Error())
		}

		opts = templateOpts(opts, t)
		out := checkOutput{Report: deploy.Check(t.DocsPath, body, opts), Template: t.ID}

		if k, ok := deploy.KnownIssueFor(t.ID); ok {
			out.KnownIssue = &k
		}

		return out, nil
	}

	data, base, err := readInput(f, o.file)
	if err != nil {
		return checkOutput{}, err
	}

	opts.BaseDir = base
	source := o.file
	if source == "-" {
		source = "stdin"
	}

	return checkOutput{Report: deploy.Check(source, data, opts)}, nil
}

// templateOpts fills what the flags leave empty from the template.
func templateOpts(opts deploy.CheckOptions, t deploy.Template) deploy.CheckOptions {
	if opts.Kind == "" {
		opts.Kind = t.Kind
	}

	if opts.Version == "" {
		opts.Version = t.Version
	}

	if opts.Product == "" {
		opts.Product = t.Product
	}

	opts.Fragment = opts.Fragment || t.Fragment

	return opts
}

func filterRules(r deploy.Report, keep []string) deploy.Report {
	var out []deploy.Finding

	r.Errors, r.Warnings, r.Infos = 0, 0, 0

	for _, fd := range r.Findings {
		if !slices.Contains(keep, fd.Rule) {
			continue
		}

		out = append(out, fd)

		switch fd.Severity {
		case deploy.SeverityError:
			r.Errors++
		case deploy.SeverityWarning:
			r.Warnings++
		default:
			r.Infos++
		}
	}

	if out == nil {
		out = []deploy.Finding{}
	}

	r.Findings = out

	return r
}

func printCheck(f *factory.Factory, out checkOutput) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(out)
	case printer.FormatID:
		return clierr.Usage("-o id is not supported by check").WithHint("use -o table, json or yaml")
	}

	if f.Quiet {
		return nil
	}

	var b strings.Builder

	fmt.Fprintf(&b, "%s: %s, %s", aicmd.Cell(out.Source), out.Kind, out.Product)

	if out.Version != "" {
		fmt.Fprintf(&b, " %s", out.Version)
	}

	if out.Chart != "" {
		fmt.Fprintf(&b, " (chart %s)", out.Chart)
	}

	b.WriteString("\n")

	if len(out.Findings) == 0 {
		b.WriteString("No findings.\n")
	} else {
		writeFindings(&b, f.NoHeaders, out.Findings)
	}

	if out.KnownIssue != nil {
		fmt.Fprintf(&b, "\nKnown documentation issue (%s): %s\n", strings.Join(out.KnownIssue.Rules, ", "), oneLine(out.KnownIssue.Note))
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))
	if err == nil {
		p.Hint("%d error(s), %d warning(s), %d info.", out.Errors, out.Warnings, out.Infos)
	}

	return err
}

func writeFindings(b *strings.Builder, noHeaders bool, findings []deploy.Finding) {
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)

	if !noHeaders {
		_, _ = fmt.Fprintln(w, "LINE\tSEVERITY\tRULE\tMESSAGE")
	}

	seen := map[string]deploy.Finding{}

	var order []string

	for _, fd := range findings {
		line := "-"
		if fd.Line > 0 {
			line = fmt.Sprint(fd.Line)
		}

		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", line, fd.Severity, fd.Rule, aicmd.Cell(fd.Message))

		if _, ok := seen[fd.Rule]; !ok {
			seen[fd.Rule] = fd
			order = append(order, fd.Rule)
		}
	}

	_ = w.Flush()

	b.WriteString("\nFixes:\n")

	for _, id := range order {
		fd := seen[id]
		fmt.Fprintf(b, "  %s  %s (%s)\n", id, fd.Fix, fd.Docs)
	}
}

func printRules(f *factory.Factory) error {
	rules := deploy.Rules()
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(map[string]any{"rules": rules})
	case printer.FormatID:
		var b strings.Builder
		for _, r := range rules {
			b.WriteString(r.ID + "\n")
		}

		_, err := f.IOStreams.Out.Write([]byte(b.String()))

		return err
	}

	var b strings.Builder

	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	if !f.NoHeaders {
		_, _ = fmt.Fprintln(w, "RULE\tSEVERITY\tKIND\tTITLE")
	}

	for _, r := range rules {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.ID, r.Severity, r.Kind, r.Title)
	}

	_ = w.Flush()
	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}
