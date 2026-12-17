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

// Package deploy is `gctl deploy`: a navigable catalogue of the Docker
// Compose and Helm values templates of the official Gravitee documentation
// (pinned docs commit, provenance per template), a linter for real
// deployment files and a structural diff against a documented template.
// Every leaf is read-only and local: none calls a Gravitee server, opens a
// network connection, or runs docker compose or helm.
package deploy

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/deploy"
	"gravitee.io/gctl/internal/factory"
)

// maxInput bounds a file read by check and diff.
const maxInput = 4 << 20

// NewDeployCmd builds the deploy subtree for gctl.
func NewDeployCmd(f *factory.Factory) *cobra.Command {
	return newDeployCmd(f)
}

// NewDeployCmdRO builds the deploy subtree for gctl-ro. Every leaf is
// read-only, so the tree is the same.
func NewDeployCmdRO(f *factory.Factory) *cobra.Command {
	return aicmd.ReadOnlyTree(newDeployCmd(f))
}

func newDeployCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("deploy", "Documented Docker Compose and Helm templates: browse, lint and diff (local only)")
	cmd.Long = "Browse the Docker Compose and Helm values templates published in the official Gravitee documentation " +
		"(pinned docs commit, with provenance), lint a real deployment file for structural errors, version " +
		"mismatches and known field pitfalls, and diff a file against a documented template to see what it " +
		"changes. Every command runs locally: none calls a Gravitee server, and gctl never runs docker compose " +
		"or helm. Commands follow the agent contract: stable exit codes and a JSON error envelope with -o json."

	cmd.PersistentPreRunE = func(c *cobra.Command, _ []string) error {
		return setup(f, c)
	}

	aicmd.AddOutputFlags(cmd, f)

	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return clierr.Usage("%s", clierr.Sanitize(err.Error())).WithHint("run the command with --help for usage")
	})

	tpl := aicmd.GroupCmd("template", "List and print the documented templates")
	tpl.AddCommand(newListCmd(f), newGetCmd(f))
	cmd.AddCommand(tpl, newCheckCmd(f), newDiffCmd(f))

	return cmd
}

// setup validates the output format and scrubs both streams. No context
// and no client: deploy never calls a server.
func setup(f *factory.Factory, cmd *cobra.Command) error {
	if cmd.HasSubCommands() {
		return nil
	}

	if err := aicmd.ValidateOutput(f.OutputFormat); err != nil {
		return err
	}

	f.LeafTier = cmdmeta.Tier(cmd)
	f.IOStreams.Out = aicmd.NewScrubWriter(f.IOStreams.Out)
	f.IOStreams.Err = aicmd.NewScrubWriter(f.IOStreams.Err)

	return nil
}

// read marks a leaf read-only, idempotent and local.
func read(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)

	return cmd
}

func catalog() (*deploy.Index, error) {
	idx, err := deploy.Catalog()
	if err != nil {
		return nil, clierr.New(clierr.CodeError, "%s", err.Error())
	}

	return idx, nil
}

// findTemplate returns a template by id, or NOT_FOUND with the closest ids.
func findTemplate(idx *deploy.Index, id string) (deploy.Template, error) {
	if t, ok := idx.Find(id); ok {
		return t, nil
	}

	var near []string

	for _, t := range idx.Templates {
		if len(near) < 5 && (strings.Contains(t.ID, id) || strings.Contains(id, t.ID)) {
			near = append(near, t.ID)
		}
	}

	hint := "run 'gctl deploy template list' to see the ids"
	if len(near) > 0 {
		hint = "did you mean: " + strings.Join(near, ", ")
	}

	return deploy.Template{}, clierr.NotFound("no documented template with id %q", clierr.Sanitize(id)).WithHint(hint)
}

// readInput reads -f (a path, or - for stdin) and returns the data and the
// directory relative paths of the file resolve against ("" for stdin).
func readInput(f *factory.Factory, path string) ([]byte, string, error) {
	if path == "-" {
		data, err := io.ReadAll(io.LimitReader(f.IOStreams.In, maxInput+1))
		if err != nil {
			return nil, "", clierr.Wrap(err, "failed to read stdin")
		}

		if len(data) > maxInput {
			return nil, "", clierr.Usage("stdin is larger than %d bytes", maxInput)
		}

		return data, "", nil
	}

	st, err := os.Stat(path)
	if err != nil {
		return nil, "", clierr.Usage("cannot read %s: %s", clierr.Sanitize(path), clierr.Sanitize(errText(err)))
	}

	if !st.Mode().IsRegular() {
		return nil, "", clierr.Usage("%s is not a regular file", clierr.Sanitize(path))
	}

	if st.Size() > maxInput {
		return nil, "", clierr.Usage("%s is larger than %d bytes", clierr.Sanitize(path), maxInput)
	}

	data, err := os.ReadFile(path) //nolint:gosec // the file the user asked to check
	if err != nil {
		return nil, "", clierr.Usage("cannot read %s: %s", clierr.Sanitize(path), clierr.Sanitize(errText(err)))
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return data, "", nil //nolint:nilerr // without a base dir the licence check is skipped, nothing else
	}

	return data, filepath.Dir(abs), nil
}

// errText drops the path from an os error (the caller names it).
func errText(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}

	return err.Error()
}

func validKind(kind string) error {
	switch kind {
	case "", deploy.KindCompose, deploy.KindHelm:
		return nil
	default:
		return clierr.Usage("--kind must be compose or helm, got %q", clierr.Sanitize(kind))
	}
}

func validProduct(product string) error {
	switch product {
	case "", deploy.ProductAPIM, deploy.ProductAM:
		return nil
	default:
		return clierr.Usage("--product must be apim or am, got %q", clierr.Sanitize(product))
	}
}

func validVersion(v string) error {
	if v == "" {
		return nil
	}

	var major, minor int
	if n, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil || n != 2 || fmt.Sprintf("%d.%d", major, minor) != v {
		return clierr.Usage("--version must be a major.minor docs version such as 4.14, got %q", clierr.Sanitize(v))
	}

	return nil
}
