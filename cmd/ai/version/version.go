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

package version

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// NewCommands returns `ai version` and `ai capabilities`.
func NewCommands(f *factory.Factory) []*cobra.Command {
	return []*cobra.Command{newVersionCmd(f), newCapabilitiesCmd(f)}
}

// Output is the `ai version -o json` document (01 §5.4).
type Output struct {
	CLI struct {
		Version string `json:"version"`
	} `json:"cli"`
	Server struct {
		APIM    string            `json:"apim"`
		Modules map[string]string `json:"modules"`
	} `json:"server"`
	Verified bool `json:"verified"`
}

func newVersionCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show CLI and server versions and the verified-matrix verdict",
		Long: "Show the CLI version, the APIM version and every Gamma module version reported by the server, " +
			"and whether that combination is the verified matrix (APIM 4.14.3, aim 6.0.0, authz 3.25.3, edge 3.0.1).",
		Example: `  gctl ai version
  gctl ai version -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runVersion(f)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runVersion(f *factory.Factory) error {
	// The version document has no id to print; refuse -o id before any
	// call instead of silently printing the table (review F8).
	if aicmd.NewPrinter(f).Format() == printer.FormatID {
		return clierr.Usage("-o id is not supported by %q: it has no id", "ai version").
			WithHint("use -o table, json or yaml")
	}

	caps, err := f.AI().Capabilities()
	if err != nil {
		return err
	}

	var out Output

	out.CLI.Version = f.Version
	out.Server.APIM = caps.APIM
	out.Server.Modules = caps.Modules
	out.Verified = caps.Verified

	p := aicmd.NewPrinter(f)
	if p.Format() == printer.FormatJSON || p.Format() == printer.FormatYAML {
		return p.Value(out)
	}

	return printVersionTable(f, out)
}

func printVersionTable(f *factory.Factory, out Output) error {
	if f.Quiet {
		return nil
	}

	var b strings.Builder

	// Both cells are untrusted: a module id (the label) comes from the
	// server as much as its version does (SEC-10).
	row := func(label, value string) {
		fmt.Fprintf(&b, "%-10s %s\n", aicmd.Cell(label), aicmd.Cell(value))
	}

	row("CLI", out.CLI.Version)
	row("APIM", out.Server.APIM)

	ids := make([]string, 0, len(out.Server.Modules))
	for id := range out.Server.Modules {
		if id != "apim" {
			ids = append(ids, id)
		}
	}

	sort.Strings(ids)

	for _, id := range ids {
		row(id, out.Server.Modules[id])
	}

	verified := "no"
	if out.Verified {
		verified = "yes"
	}

	row("VERIFIED", verified)

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}
