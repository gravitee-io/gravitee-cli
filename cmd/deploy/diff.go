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
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/deploy"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// diffOutput is the `deploy diff -o json` document.
type diffOutput struct {
	Template string          `json:"template"`
	DocsURL  string          `json:"docsUrl"`
	Source   string          `json:"source"`
	Changes  []deploy.Change `json:"changes"`
	Added    int             `json:"added"`
	Removed  int             `json:"removed"`
	Changed  int             `json:"changed"`
	Upgrades []string        `json:"upgradeTemplates,omitempty"`
}

func newDiffCmd(f *factory.Factory) *cobra.Command {
	var (
		file, template string
		exitCode       bool
	)

	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Show what a deployment file changes relative to a documented template",
		Long: "Compare a Compose or Helm values file with a documented template, structurally: keys added, " +
			"removed and changed (environment lists compared by variable name, named lists by name, other lists " +
			"as sets). Values under secret keys and passwords in URIs are masked. This is the maintenance view: " +
			"to upgrade, diff the file against the same template id of the new docs version. --exit-code exits 10 " +
			"when there is any difference.",
		Example: `  gctl deploy diff -f docker-compose.yml --template apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1
  gctl deploy diff -f values.yaml --template apim-4.15-helm-getting-started-vanilla-kubernetes -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if file == "" || template == "" {
				return clierr.Usage("diff needs -f <file> (or - for stdin) and --template <id>")
			}

			return runDiff(f, file, template, exitCode)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The file to compare; - reads stdin")
	cmd.Flags().StringVar(&template, "template", "", "The documented template id (see 'gctl deploy template list')")
	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "Exit 10 when the file differs from the template")

	return read(cmd)
}

func runDiff(f *factory.Factory, file, id string, exitCode bool) error {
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

	data, _, err := readInput(f, file)
	if err != nil {
		return err
	}

	changes, err := deploy.Diff(body, data)
	if err != nil {
		return clierr.Invalid("cannot compare: %s", clierr.Sanitize(err.Error()))
	}

	out := diffOutput{Template: t.ID, DocsURL: t.DocsURL, Source: file, Changes: changes, Upgrades: upgradeIDs(idx, t)}
	if file == "-" {
		out.Source = "stdin"
	}

	for _, c := range changes {
		switch c.Op {
		case deploy.OpAdded:
			out.Added++
		case deploy.OpRemoved:
			out.Removed++
		default:
			out.Changed++
		}
	}

	if err := printDiff(f, out); err != nil {
		return err
	}

	if exitCode && len(changes) > 0 {
		return clierr.Findings("%d difference(s) from %s", len(changes), t.ID)
	}

	return nil
}

// upgradeIDs returns the same template in the other catalogued versions.
func upgradeIDs(idx *deploy.Index, t deploy.Template) []string {
	var out []string

	for _, v := range idx.Versions {
		if v == t.Version {
			continue
		}

		id := strings.Replace(t.ID, "-"+t.Version+"-", "-"+v+"-", 1)
		if _, ok := idx.Find(id); ok {
			out = append(out, id)
		}
	}

	return out
}

func printDiff(f *factory.Factory, out diffOutput) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(out)
	case printer.FormatID:
		return clierr.Usage("-o id is not supported by diff").WithHint("use -o table, json or yaml")
	}

	if f.Quiet {
		return nil
	}

	var b strings.Builder

	if len(out.Changes) == 0 {
		fmt.Fprintf(&b, "%s matches %s.\n", aicmd.Cell(out.Source), out.Template)
	} else {
		w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		if !f.NoHeaders {
			_, _ = fmt.Fprintln(w, "OP\tPATH\tTEMPLATE\tFILE")
		}

		for _, c := range out.Changes {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", c.Op, aicmd.Cell(c.Path), aicmd.Cell(c.From), aicmd.Cell(c.To))
		}

		_ = w.Flush()
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))
	if err != nil {
		return err
	}

	p.Hint("%d added, %d removed, %d changed against %s (%s).", out.Added, out.Removed, out.Changed, out.Template, out.DocsURL)

	for _, u := range out.Upgrades {
		p.Hint("Upgrade check: gctl deploy diff -f %s --template %s", out.Source, u)
	}

	return nil
}
