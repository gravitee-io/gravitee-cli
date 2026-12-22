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

package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// interceptProducts are the roots whose writes get the --dry-run gctl adds.
var interceptProducts = map[string]bool{"apim": true, "am": true}

// noIntercept are the apim and am writes that keep no --dry-run: they call
// a host outside the context client (bootstrap, promote, the OIDC login
// test), or change only the local session (shell, logout, set domain).
var noIntercept = map[string]bool{
	"apim auth bootstrap": true,
	"am auth bootstrap":   true,
	"apim api promote":    true,
	"am test-oidc login":  true,
	"am shell":            true,
	"am logout":           true,
	"am set domain":       true,
}

const dryRunUsage = "Send no write: print the first request the command would send (reads still run), then exit 0"

// addInterceptDryRun gives every apim and am write or dangerous leaf without
// a --dry-run of its own the intercepted one (cmdutil.InstallDryRun), so
// --dry-run works the same way in every product.
func addInterceptDryRun(root *cobra.Command) {
	for _, c := range cmdmeta.Leaves(root) {
		path := cmdmeta.RelPath(c)
		if !interceptProducts[strings.Fields(path)[0]] || noIntercept[path] || c.Flags().Lookup("dry-run") != nil {
			continue
		}

		tier := cmdmeta.Tier(c)
		if tier == "" {
			tier = cmdmeta.GuessTier(c.Name())
		}

		if tier == cmdmeta.TierRead {
			continue
		}

		c.Flags().Bool("dry-run", false, dryRunUsage)

		if c.Annotations == nil {
			c.Annotations = map[string]string{}
		}

		c.Annotations[cmdmeta.KeyDryRun] = cmdmeta.DryRunIntercept
	}
}

// interceptPlan is what an intercepted --dry-run prints: the plan shape of
// the ai commands, with the held-back request's body and the command that
// sends it.
type interceptPlan struct {
	Body       any              `json:"body,omitempty"`
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Command    string           `json:"command"`
	Tier       string           `json:"tier"`
	Next       string           `json:"next"`
	Target     aicmd.Target     `json:"target"`
	Items      []aicmd.PlanItem `json:"items"`
	Notes      []string         `json:"notes"`
	DryRun     bool             `json:"dryRun"`
}

// finishDryRun ends a run under the intercepted --dry-run. When the guard
// held a write back, the plan replaces whatever the command printed (it may
// have reported a success it never had) and the run exits 0. When it held
// none, the command's own output and error stand, with a note on stderr.
// ok reports that the run is over (code is its exit code).
func finishDryRun(f *factory.Factory, executed *cobra.Command, err error, args []string) (int, bool) {
	d := f.DryRun
	f.IOStreams.Out = d.Out

	stop := d.Guard.Stopped()
	if stop == nil {
		_, _ = d.Out.Write(d.Held.Bytes())

		if err == nil {
			fmt.Fprintln(f.IOStreams.Err, "Dry run: the command sent no write.")

			return 0, true
		}

		return 0, false
	}

	tier := cmdmeta.Tier(executed)
	if tier == "" {
		tier = cmdmeta.GuessTier(executed.Name())
	}

	plan := interceptPlan{
		APIVersion: aicmd.APIVersion,
		Kind:       "Plan",
		Command:    cmdmeta.RelPath(executed),
		Tier:       tier,
		Target:     aicmd.TargetOf(f),
		Items:      []aicmd.PlanItem{{Action: actionOf(stop.Method), Method: stop.Method, Path: stop.Path}},
		Body:       stop.Body,
		Notes: []string{"Nothing was sent: gctl stopped before this request. A command that writes more than once " +
			"shows only its first write; the later ones depend on its response."},
		DryRun: true,
		Next:   aicmd.NextCommand(),
	}

	if werr := printInterceptPlan(d.Out, effectiveFormat(executed, args), plan); werr != nil {
		return renderContractError(f, executed, werr, args), true
	}

	return 0, true
}

func actionOf(method string) string {
	switch method {
	case "POST":
		return "create"
	case "DELETE":
		return "delete"
	default:
		return "update"
	}
}

func printInterceptPlan(w io.Writer, format string, p interceptPlan) error {
	if format == printer.FormatJSON || format == printer.FormatYAML {
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}

		var doc any
		if err := json.Unmarshal(data, &doc); err != nil {
			return err
		}

		return printer.New(format, w, io.Discard, false, false).PrintDetail(doc)
	}

	it := p.Items[0]
	fmt.Fprintf(w, "Plan for %q (%s), dry run:\n  1. %s %s %s\n",
		aicmd.Cell(p.Command), aicmd.Cell(p.Tier), aicmd.Cell(it.Action), aicmd.Cell(it.Method), aicmd.Cell(it.Path))

	if p.Body != nil {
		b, err := json.Marshal(p.Body)
		if err != nil {
			return err
		}

		fmt.Fprintf(w, "  body: %s\n", aicmd.Cell(string(b)))
	}

	for _, n := range p.Notes {
		fmt.Fprintln(w, "Note: "+n)
	}

	fmt.Fprintln(w, "Run: "+aicmd.Cell(p.Next))

	return nil
}
