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

// Package doctor holds `gctl ai doctor`: read-only health and governance
// checks over the Gamma stack (internal/doctor).
package doctor

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/doctor"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// NewCommands returns `gctl ai doctor`.
func NewCommands(f *factory.Factory) []*cobra.Command {
	return []*cobra.Command{newDoctorCmd(f)}
}

type opts struct {
	check, skip, api string
	syncMaxAge       time.Duration
	strict, list     bool
}

func newDoctorCmd(f *factory.Factory) *cobra.Command {
	o := &opts{}

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run read-only health and governance checks",
		Long: "Run read-only checks over the Gamma stack: connectivity, module versions, AI APIs not deployed, gateways " +
			"that have not reported since the latest deployment, FGA studios not deployed, authorization that fails open, agent identity resolution, user-based authorization " +
			"behind keyless plans, payload logging, PDP health, principal sync, edge route validation, keyless daemon " +
			"authentication and the AIM LLM proxy inventory. Each finding has a stable check id, a severity, a " +
			"status (pass, fail, skip) and, when it fails, a remediation that is itself a gctl command (also as an " +
			"argv). A check whose module is absent, or that gets a 403, is skipped, never failed. Exit 10 when an " +
			"error-severity check fails (with --strict, a warning too); a 401 exits 3; an unreachable or failing " +
			"management API fails AI-CONN-001 and exits 9 (retryable).",
		Example: "  gctl ai doctor\n  gctl ai doctor -o json\n  gctl ai doctor --check AI-DEPLOY-001,AI-EDGE-001 --strict\n" +
			"  gctl ai doctor --api <apiId>\n  gctl ai doctor --list-checks",
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return run(f, o)
		},
	}

	cmd.Flags().StringVar(&o.check, "check", "", "Run only these check ids (comma separated)")
	cmd.Flags().StringVar(&o.skip, "skip", "", "Skip these check ids (comma separated)")
	cmd.Flags().BoolVar(&o.strict, "strict", false, "Fail (exit 10) on warning-severity failures too")
	cmd.Flags().StringVar(&o.api, "api", "", "Limit the API-scoped checks to this API id")
	cmd.Flags().BoolVar(&o.list, "list-checks", false, "List the checks and exit, without any server call")
	cmd.Flags().DurationVar(&o.syncMaxAge, "sync-max-age", doctor.DefaultSyncMaxAge, "AI-AUTHZ-002: the oldest acceptable principal sync")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

func run(f *factory.Factory, o *opts) error {
	p := aicmd.NewPrinter(f)
	if p.Format() == printer.FormatID {
		return clierr.Usage("-o id is not supported by ai doctor").WithHint("use -o table, json or yaml")
	}

	if o.list {
		return listChecks(f)
	}

	if o.api != "" {
		if err := aileaf.ValidateID("api id", o.api); err != nil {
			return err
		}
	}

	if _, err := doctor.Select(doctor.ParseIDs(o.check), doctor.ParseIDs(o.skip)); err != nil {
		return err
	}

	svc, err := aileaf.Service(f)
	if err != nil {
		return err
	}

	report, err := doctor.Run(svc, doctor.Options{
		Only: doctor.ParseIDs(o.check), Skip: doctor.ParseIDs(o.skip), API: o.api,
		Strict: o.strict, SyncMaxAge: o.syncMaxAge,
	})
	if err != nil {
		return err
	}

	if aicmd.IsStructured(p.Format()) {
		if err := p.Value(report); err != nil {
			return err
		}
	} else if err := printTable(f, report); err != nil {
		return err
	}

	if report.Unreachable() {
		return clierr.Transient("the management API is unreachable or failing: no check could run").
			WithHint("check that the server is running and the context URL is right ('gctl ai status'), then run " +
				"'gctl ai doctor' again")
	}

	if report.Summary.Failed {
		return clierr.Findings("doctor found %d failing error check(s) and %d warning(s)", report.Summary.Errors, report.Summary.Warnings).
			WithHint("run each remediation, then 'gctl ai doctor' again")
	}

	return nil
}

func printTable(f *factory.Factory, r doctor.Report) error {
	if f.Quiet {
		return nil
	}

	var b strings.Builder

	if !f.NoHeaders {
		fmt.Fprintf(&b, "%-6s %-8s %-14s %-40s %s\n", "STATUS", "SEVERITY", "CHECK", "RESOURCE", "MESSAGE")
	}

	for _, c := range r.Checks {
		res := ""
		if c.Resource != nil {
			res = strings.TrimSpace(c.Resource.Kind + " " + c.Resource.ID)
			if c.Resource.Name != "" {
				res += " (" + c.Resource.Name + ")"
			}
		}

		fmt.Fprintf(&b, "%-6s %-8s %-14s %-40s %s\n", strings.ToUpper(c.Status), c.Severity, c.ID, aicmd.Cell(res), aicmd.Cell(c.Message))

		if c.Status == doctor.StatusFail && c.Remediation != "" {
			fmt.Fprintf(&b, "       remediation: %s\n", aicmd.Cell(c.Remediation))
		}
	}

	s := r.Summary
	fmt.Fprintf(&b, "\n%d pass, %d fail (%d error, %d warning, %d info), %d skip\n", s.Pass, s.Fail, s.Errors, s.Warnings, s.Infos, s.Skip)

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}

// CheckInfo is one row of --list-checks.
type CheckInfo struct {
	ID          string   `json:"id"`
	Severity    string   `json:"severity"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Requires    []string `json:"requires"`
	APIScoped   bool     `json:"apiScoped"`
}

func listChecks(f *factory.Factory) error {
	infos := []CheckInfo{}

	for _, c := range doctor.Checks() {
		infos = append(infos, CheckInfo{ID: c.ID, Severity: c.Severity, Title: c.Title, Description: c.Description,
			Requires: c.Requires, APIScoped: c.APIScoped})
	}

	p := aicmd.NewPrinter(f)
	if aicmd.IsStructured(p.Format()) {
		return p.Value(map[string]any{"checks": infos})
	}

	if f.Quiet {
		return nil
	}

	var b strings.Builder

	for _, c := range infos {
		fmt.Fprintf(&b, "%-14s %-8s %s\n", c.ID, c.Severity, c.Title)
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}
