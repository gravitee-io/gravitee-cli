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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/deploy"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// listItem is one `template list` row: the template plus its known issue.
type listItem struct {
	deploy.Template
	KnownIssue []string `json:"knownIssue,omitempty"`
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var version, kind, product, category string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the documented Compose and Helm values templates",
		Long: "List every Docker Compose and Helm values snippet of the official Gravitee documentation at the " +
			"pinned docs commit: id, docs version, kind, category (install, hybrid, configuration), page title " +
			"and docs link. Templates whose docs version is not published yet show published: false. A template " +
			"with a recorded documentation issue lists the rule ids it fails.",
		Example: `  gctl deploy template list --version 4.14 --kind compose
  gctl deploy template list --product am --kind helm -o json
  gctl deploy template list --category install -o id`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			for _, err := range []error{validVersion(version), validKind(kind), validProduct(product), validCategory(category)} {
				if err != nil {
					return err
				}
			}

			return runList(f, version, kind, product, category)
		},
	}

	cmd.Flags().StringVar(&version, "version", "", "Docs version (4.14, 4.15)")
	cmd.Flags().StringVar(&kind, "kind", "", "compose or helm")
	cmd.Flags().StringVar(&product, "product", "", "apim or am")
	cmd.Flags().StringVar(&category, "category", "", "install, hybrid or configuration")
	cmdmeta.FlagEnum(cmd, "kind", deploy.KindCompose, deploy.KindHelm)
	cmdmeta.FlagEnum(cmd, "product", deploy.ProductAPIM, deploy.ProductAM)
	cmdmeta.FlagEnum(cmd, "category", "install", "hybrid", "configuration")

	return read(cmd)
}

func validCategory(c string) error {
	switch c {
	case "", "install", "hybrid", "configuration":
		return nil
	default:
		return clierr.Usage("--category must be install, hybrid or configuration, got %q", clierr.Sanitize(c))
	}
}

func runList(f *factory.Factory, version, kind, product, category string) error {
	idx, err := catalog()
	if err != nil {
		return err
	}

	tpls := idx.Filter(product, version, kind, category)
	items := make([]json.RawMessage, 0, len(tpls))

	for _, t := range tpls {
		it := listItem{Template: t}
		if k, ok := deploy.KnownIssueFor(t.ID); ok {
			it.KnownIssue = k.Rules
		}

		raw, err := json.Marshal(it)
		if err != nil {
			return err
		}

		items = append(items, raw)
	}

	env := aicmd.NewListEnvelope(items, 1, max(len(items), 1), len(items), false)

	if err := aicmd.PrintList(f, env, listColumns); err != nil {
		return err
	}

	if len(items) == 0 {
		aicmd.NewPrinter(f).Hint("No templates match; the catalogue covers versions %s.", strings.Join(idx.Versions, ", "))
	}

	return nil
}

var listColumns = []aicmd.Column{
	{Name: "ID", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
	{Name: "KIND", Value: func(m map[string]any) string { return aicmd.Field(m, "kind") }},
	{Name: "CATEGORY", Value: func(m map[string]any) string { return aicmd.Field(m, "category") }},
	{Name: "TITLE", Value: func(m map[string]any) string {
		t, h := aicmd.Field(m, "title"), aicmd.Field(m, "heading")
		if h != "" && h != t {
			return t + " > " + h
		}

		return t
	}},
	{Name: "ISSUES", Value: func(m map[string]any) string {
		if v, ok := m["knownIssue"].([]any); ok {
			parts := make([]string, 0, len(v))
			for _, r := range v {
				parts = append(parts, fmt.Sprint(r))
			}

			return strings.Join(parts, ",")
		}

		return ""
	}},
}

// getOutput is the `template get -o json` document.
type getOutput struct {
	Template   deploy.Template    `json:"template"`
	Source     deploy.Source      `json:"source"`
	KnownIssue *deploy.KnownIssue `json:"knownIssue,omitempty"`
	Content    string             `json:"content"`
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	var (
		out   string
		force bool
	)

	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Print a documented template verbatim, with a provenance header",
		Long: "Print the template exactly as the documentation publishes it, preceded by comment lines naming the " +
			"docs page, heading, URL and pinned docs commit (and any recorded documentation issue). -o json " +
			"returns the provenance and the verbatim content as fields. --out writes the same text to a new file " +
			"(it never overwrites unless --force).",
		Example: `  gctl deploy template get apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1
  gctl deploy template get apim-4.14-helm-getting-started-vanilla-kubernetes --out values.yaml
  gctl deploy template get am-4.14-helm-deploy-in-kubernetes-1 -o json`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			return runGet(f, args[0], out, force)
		},
	}

	cmd.Flags().StringVar(&out, "out", "", "Write the template (with its provenance header) to this new file")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite the --out file if it exists")

	return read(cmd)
}

func runGet(f *factory.Factory, id, out string, force bool) error {
	idx, err := catalog()
	if err != nil {
		return err
	}

	t, err := findTemplate(idx, id)
	if err != nil {
		return err
	}

	body, err := deploy.Body(t)
	if err != nil {
		return clierr.New(clierr.CodeError, "%s", err.Error())
	}

	var known *deploy.KnownIssue
	if k, ok := deploy.KnownIssueFor(t.ID); ok {
		known = &k
	}

	text := provenanceHeader(idx.Source, t, known) + string(body)

	if out != "" {
		if werr := writeNew(out, []byte(text), force); werr != nil {
			return werr
		}

		aicmd.NewPrinter(f).Hint("Wrote %s (%d lines) to %s.", t.ID, t.Lines, out)

		return nil
	}

	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(getOutput{Template: t, Source: idx.Source, KnownIssue: known, Content: string(body)})
	case printer.FormatID:
		_, err = fmt.Fprintln(f.IOStreams.Out, t.ID)

		return err
	}

	if f.Quiet {
		return nil
	}

	_, err = f.IOStreams.Out.Write([]byte(text))

	return err
}

// provenanceHeader is the comment block `template get` puts before a
// template. YAML comments, so the output stays a valid file.
func provenanceHeader(src deploy.Source, t deploy.Template, known *deploy.KnownIssue) string {
	commit := src.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}

	lines := []string{
		"# gctl deploy template " + t.ID,
		fmt.Sprintf("# Source: Gravitee documentation, %s line %d", t.DocsPath, t.DocsLine),
		"# Section: " + oneLine(t.Title+" > "+t.Heading),
		"# Docs: " + t.DocsURL,
		fmt.Sprintf("# Pinned docs commit: %s (%s, %s), %s", commit, src.Repo, src.CommitDate, src.License),
	}

	if !t.Published {
		lines = append(lines, "# Note: docs version "+t.Version+" is not published on the docs site yet")
	}

	if len(t.Redactions) > 0 {
		lines = append(lines, fmt.Sprintf("# Note: %d credential-shaped value(s) of the docs block are replaced by <redacted-by-gctl-…> (%s); the docs link has the original",
			len(t.Redactions), strings.Join(t.Redactions, ", ")))
	}

	if t.Fragment {
		lines = append(lines, "# Note: a fragment, to merge into a full file (check it with --fragment)")
	}

	if known != nil {
		lines = append(lines, "# Known documentation issue ("+strings.Join(known.Rules, ", ")+"): "+oneLine(known.Note))
	}

	lines = append(lines, "# Verbatim below this line (except any redaction noted above).", "")

	return strings.Join(lines, "\n")
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// writeNew writes a file that must not exist yet (unless force), refusing
// to follow a symlink.
func writeNew(path string, data []byte, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
			return clierr.Usage("%s is a symlink; refusing to write through it", clierr.Sanitize(path))
		}

		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}

	fh, err := os.OpenFile(path, flags, 0o644) //nolint:gosec // a public documentation template, not a secret
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return clierr.Conflict("%s already exists", clierr.Sanitize(path)).WithHint("pass --force to overwrite it")
		}

		return clierr.Usage("cannot write %s: %s", clierr.Sanitize(path), clierr.Sanitize(errText(err)))
	}

	if _, err := fh.Write(data); err != nil {
		_ = fh.Close()

		return clierr.Wrap(err, "failed to write %s", clierr.Sanitize(path))
	}

	return fh.Close()
}
