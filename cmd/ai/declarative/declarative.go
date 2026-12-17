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

// Package declarative holds `gctl ai schema|apply|diff|export|delete` and
// `gctl ai bundle`.
package declarative

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// NewCommands returns the top-level ai commands owned by this package.
func NewCommands(f *factory.Factory) []*cobra.Command {
	return []*cobra.Command{
		newSchemaCmd(f),
		newApplyCmd(f),
		newDiffCmd(f),
		newExportCmd(f),
		newDeleteCmd(f),
		newBundleCmd(f),
	}
}

// commandPath is the plan's command name, e.g. "ai apply".
func commandPath(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
}

// addFileFlag registers the repeatable -f.
func addFileFlag(cmd *cobra.Command, files *[]string) {
	cmd.Flags().StringArrayVarP(files, "filename", "f", nil,
		"Manifest file, directory (non-recursive *.yaml|*.yml|*.json) or - for stdin; repeatable")
}

// addRecursiveFileFlags adds -f and --no-recursive (apply and diff).
func addRecursiveFileFlags(cmd *cobra.Command, files *[]string, noRecursive *bool) {
	cmd.Flags().StringArrayVarP(files, "filename", "f", nil,
		"Manifest file, directory (*.yaml|*.yml|*.json, sub-directories included, sorted by path) or - for stdin; repeatable")
	cmd.Flags().BoolVar(noRecursive, "no-recursive", false, "Read only the files directly in each -f directory")
}

// Usage of --lint: apply stops before any request on a lint error; diff
// still plans and reads every item, then exits 7.
const (
	applyLintUsage = "How client lint errors count: error (stop before any request) or warn (report them as warnings; " +
		"an item created or updated despite one is dangerous)"
	diffLintUsage = "How client lint errors count: error (every item is still planned and read, no server dry run is " +
		"sent, then exit 7) or warn (report them as warnings)"
)

// addLintFlag adds --lint (apply and diff) with the command's usage.
func addLintFlag(cmd *cobra.Command, mode *string, usage string) {
	cmd.Flags().StringVar(mode, "lint", apply.LintModeError, usage)
}

// lintWarn reads --lint.
func lintWarn(mode string) (bool, error) {
	switch mode {
	case apply.LintModeError:
		return false, nil
	case apply.LintModeWarn:
		return true, nil
	default:
		return false, clierr.Usage("--lint is error or warn, not %q", mode)
	}
}

// withToken issues the plan's confirm token without printing the plan, so
// a dry run can return it inside the ApplyResult (the token is
// always shown with the plan it confirms).
func withToken(f *factory.Factory, plan *aicmd.Plan) error {
	quiet := *f
	quiet.Quiet = true

	_, err := aicmd.Confirm(&quiet, aicmd.ConfirmOpts{DryRun: true}, plan)

	return err
}

// printResult prints an ApplyResult: the envelope for json/yaml, one hrid
// per line for id, otherwise one line per item and a summary, with every
// finding, lint result and note on stderr.
func printResult(f *factory.Factory, res *apply.Result) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(res)
	case printer.FormatID:
		if f.Quiet {
			return nil
		}

		var b strings.Builder
		for _, it := range res.Items {
			// An id is printed raw, one per line, only when it is safe to:
			// reconcile natural keys come from the manifest.
			if client.ValidatePrintableID(it.Hrid) != nil {
				p.Warn("%s %s: the key is not printable as an id; use -o json", aicmd.Cell(it.Kind), aicmd.Cell(it.Source))

				continue
			}

			b.WriteString(it.Hrid + "\n")
		}

		_, err := f.IOStreams.Out.Write([]byte(b.String()))

		return err
	}

	printSideNotes(p, res)

	if f.Quiet {
		return nil
	}

	_, err := f.IOStreams.Out.Write([]byte(resultTable(res, f.NoHeaders)))

	return err
}

func resultTable(res *apply.Result, noHeaders bool) string {
	var b strings.Builder

	rows := [][]string{}
	if !noHeaders {
		rows = append(rows, []string{"ACTION", "KIND", "HRID", "TIER", "STATUS"})
	}

	for _, it := range res.Items {
		rows = append(rows, []string{it.Action, it.Kind, it.Hrid, it.Tier, it.Status})
	}

	widths := make([]int, 5)

	for _, r := range rows {
		for i, c := range r {
			widths[i] = max(widths[i], len([]rune(aicmd.Cell(c))))
		}
	}

	for _, r := range rows {
		for i, c := range r {
			cell := aicmd.Cell(c)
			if i < len(r)-1 {
				cell += strings.Repeat(" ", widths[i]-len([]rune(cell))+2)
			}

			b.WriteString(cell)
		}

		b.WriteString("\n")
	}

	s := res.Summary
	fmt.Fprintf(&b, "%d to create, %d to update, %d unchanged, %d to delete, %d absent, %d failed (tier %s)\n",
		s.Create, s.Update, s.Noop, s.Delete, s.Absent, s.Failed, res.Tier)

	if res.Plan != nil && res.Plan.ConfirmToken != "" {
		fmt.Fprintf(&b, "Confirm token: %s (expires %s)\n", res.Plan.ConfirmToken, res.Plan.ExpiresAt)
	}

	return b.String()
}

func printSideNotes(p *aicmd.Printer, res *apply.Result) {
	for _, w := range res.Warnings {
		p.Warn("%s %s: %s", w.Rule, aicmd.Cell(w.Source), aicmd.Cell(w.Message))
	}

	for _, it := range res.Items {
		for _, l := range it.Lint {
			p.Warn("%s %s %s: %s", l.Rule, l.Severity, aicmd.Cell(it.Source), aicmd.Cell(l.Message))
		}

		for _, s := range it.Findings.Severe {
			p.Warn("severe %s/%s: %s", aicmd.Cell(it.Kind), aicmd.Cell(it.Hrid), aicmd.Cell(s))
		}

		for _, s := range it.Findings.Warning {
			p.Warn("%s/%s: %s", aicmd.Cell(it.Kind), aicmd.Cell(it.Hrid), aicmd.Cell(s))
		}

		if it.Error != "" {
			p.Warn("%s/%s failed: %s", aicmd.Cell(it.Kind), aicmd.Cell(it.Hrid), aicmd.Cell(it.Error))
		}
	}

	for _, n := range res.Notes {
		p.Hint("Note: %s", aicmd.Cell(n))
	}
}

// outcome maps a finished result to the exit code: 7 when a severe finding
// or a lint error is present, the first failure's class when an item
// failed, 10 with --exit-code when changes are planned or the server keeps
// a security-relevant field the manifests omit, else 0.
func outcome(res *apply.Result, exitCode bool, firstErr error) error {
	if res.Summary.Severe > 0 {
		return clierr.Invalid("%d item(s) have severe server findings", res.Summary.Severe).
			WithHint("see findings.severe on each item (also in error.details.findings)").
			WithDetails(map[string]any{"findings": res.BlockingFindings()})
	}

	if res.Summary.Failed > 0 {
		ce := clierr.Classify(firstErr)
		if firstErr == nil {
			ce = clierr.New(clierr.CodeError, "an item failed")
		}

		return clierr.New(ce.Code, "%d item(s) failed; see each item's error", res.Summary.Failed).
			WithHint("fix the cause and re-run: apply is idempotent and skips what is already applied")
	}

	if exitCode && res.Changes() {
		return clierr.Findings("changes are planned").WithHint("--exit-code returns 10 when there are changes")
	}

	// The server still enforces a security-relevant field the manifests
	// omit (a plan's selectionRule, a flow): that is drift a CI gate must
	// see, even when nothing else changes.
	if sec := res.SecurityUnmanaged(); exitCode && len(sec) > 0 {
		return clierr.Findings("the server keeps %d security-relevant field(s) the manifests omit", len(sec)).
			WithHint("declare them, or apply --prune-fields; --exit-code returns 10 on them too").
			WithDetails(map[string]any{"unmanaged": sec})
	}

	return nil
}
