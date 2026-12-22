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
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// NewCommands returns `ai version` and `ai capabilities`.
func NewCommands(f *factory.Factory) []*cobra.Command {
	return []*cobra.Command{newVersionCmd(f), newCapabilitiesCmd(f)}
}

// Output is the `ai version -o json` document. server.apim is the version
// of the Gamma "apim" module (kept for compatibility); the gateways report
// their own APIM version.
type Output struct {
	CLI struct {
		Version string `json:"version"`
	} `json:"cli"`
	Server struct {
		APIM    string            `json:"apim"`
		Modules map[string]string `json:"modules"`
		// Gateways are the running gateway instances and the APIM version
		// each reports (GET {V1ENV}/instances); omitted when unreadable.
		Gateways []Gateway `json:"gateways,omitempty"`
	} `json:"server"`
	Verified   bool `json:"verified"`
	Compatible bool `json:"compatible"`
}

// Gateway is one running gateway instance.
type Gateway struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	Version  string `json:"version"`
	State    string `json:"state"`
}

func newVersionCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show CLI and server versions and the verified-matrix verdict",
		Long: "Show the CLI version, every Gamma module version reported by the server (the 'apim module' row is " +
			"the Gamma apim module, which an image can bundle at a newer patch than the APIM node), the APIM " +
			"version of each running gateway, and the verdict against the verified matrix (apim module 4.14.3, aim " +
			"6.0.0, authz 3.25.3, edge 3.0.1): yes when every module matches, compatible when every module has the " +
			"verified major.minor and only patch releases differ, no otherwise.",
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
	// call instead of silently printing the table.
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
	out.Server.Gateways = gateways(f.AI())
	out.Verified = caps.Verified
	out.Compatible = caps.Compatible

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
	// server as much as its version does.
	row := func(label, value string) {
		fmt.Fprintf(&b, "%-12s %s\n", aicmd.Cell(label), aicmd.Cell(value))
	}

	row("CLI", out.CLI.Version)
	row("apim module", out.Server.APIM)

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

	for _, g := range out.Server.Gateways {
		row("gateway", g.Version+" ("+g.Hostname+", "+g.State+")")
	}

	row("VERIFIED", verdict(out))

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}

// verdict is the VERIFIED cell: yes, compatible (patch releases differ) or
// no.
func verdict(out Output) string {
	switch {
	case out.Verified:
		return "yes"
	case out.Compatible:
		return "compatible (same major.minor as the verified matrix; patch releases differ)"
	default:
		return "no"
	}
}

// gateways reads the running gateway instances; nil when the service cannot
// read them (permission, older server): the version is still printed.
func gateways(svc gamma.Service) []Gateway {
	ext, ok := gamma.ExtOf(svc)
	if !ok {
		return nil
	}

	data, err := ext.DoctorGatewayInstances()
	if err != nil {
		return nil
	}

	var page struct {
		Content []Gateway `json:"content"`
	}

	if json.Unmarshal(data, &page) != nil {
		return nil
	}

	var out []Gateway

	for _, g := range page.Content {
		if g.State == "STARTED" || g.State == "UNKNOWN" {
			out = append(out, g)
		}
	}

	return out
}
