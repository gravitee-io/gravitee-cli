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
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

func newPrincipalsGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("principals", "Inspect and trigger principal synchronisation")
	aicmd.ROHelp(cmd, "Inspect principal synchronisation", "")
	cmd.AddCommand(newPrincipalsSyncStatusCmd(f), newPrincipalsSyncCmd(f))

	return cmd
}

func newPrincipalsSyncStatusCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync-status",
		Short: "Show the last principal sync",
		Long: "Show the last import of the organization's AM users and groups as PRINCIPAL entities: job id, status, " +
			"completion time, entities upserted and the entities a strict PDP refused.",
		Example: "  gctl ai authz principals sync-status\n  gctl ai authz principals sync-status -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			raw, err := f.AI().AuthzUserSyncStatus()
			if err != nil {
				return err
			}

			return printDoc(f, raw, "jobId")
		},
	}

	return read(cmd)
}

// syncRunning reports a sync status that has not finished.
func syncRunning(status string) bool {
	switch strings.ToUpper(status) {
	case "RUNNING", "QUEUED", "PENDING", "STARTED", "IN_PROGRESS":
		return true
	}

	return false
}

func newPrincipalsSyncCmd(f *factory.Factory) *cobra.Command {
	var (
		wait time.Duration
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Trigger a principal sync",
		Long: "Start a background import of the organization's AM users and groups as PRINCIPAL entities (it writes " +
			"principals and group links, so it is security-relevant). The last sync is read first: one still running " +
			"exits 6 before the plan, and the plan notes how many entities the last sync upserted. --wait polls " +
			"until the job ends or the duration passes. Environment-wide: it takes no parameter and re-imports every " +
			"principal of the organization's AM connection, so the live e2e suite never confirms it (unit-only).",
		Example: `  gctl ai authz principals sync --dry-run -o json
  gctl ai authz principals sync --wait 1m`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPrincipalsSync(f, cmd, wait, opts)
		},
	}

	cmd.Flags().DurationVar(&wait, "wait", 0, "Wait up to this long for the sync to end (for example 1m)")
	cmdmeta.SecurityRelevant(cmd)

	return unitOnly(write(cmd, &opts, cmdmeta.TierWrite))
}

// syncRunningHint is the hint of a sync refused because another one runs.
const syncRunningHint = "a sync is running: watch 'gctl ai authz principals sync-status' and re-run when it has ended"

// lastSync reads the last principal sync before a new one is planned: a
// sync still running exits 6 (the server would answer 409), and the plan
// notes what the last one upserted. A server with no sync yet answers 404.
func lastSync(f *factory.Factory) (map[string]any, error) {
	raw, err := f.AI().AuthzUserSyncStatus()
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	last := object(raw)
	if syncRunning(str(last, "status")) {
		return nil, clierr.Conflict("principal sync %s is %s", str(last, "jobId"), str(last, "status")).WithHint(syncRunningHint)
	}

	return last, nil
}

func runPrincipalsSync(f *factory.Factory, cmd *cobra.Command, wait time.Duration, opts aicmd.ConfirmOpts) error {
	last, err := lastSync(f)
	if err != nil {
		return err
	}

	plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "sync", Method: http.MethodPost, Path: planPath("users", "sync"),
		Kind: "PrincipalSync", Description: "import AM users and groups as PRINCIPAL entities"})
	plan.Note("environment-wide: re-imports every user, group, role and agent of the organization's AM connection and creates or replaces their entities")

	if n, ok := last["entitiesUpserted"].(json.Number); ok {
		plan.Note(fmt.Sprintf("the last sync (%s, %s) upserted %s entities", str(last, "jobId"), str(last, "status"), n))
	}

	if ok, cerr := aicmd.Confirm(f, opts, plan); !ok {
		return cerr
	}

	started, err := f.AI().StartAuthzUserSync()
	if err != nil {
		if e := clierr.Classify(err); e.Code == clierr.CodeConflict {
			return e.WithHint(syncRunningHint)
		}

		return err
	}

	jobID := str(object(started), "jobId")
	deadline := time.Now().Add(wait)

	for {
		raw, err := f.AI().AuthzUserSyncStatus()
		if err != nil && !isNotFound(err) {
			return err
		}

		// A status the server does not serve yet (404) reports the job as started.
		st := object(raw)
		if !syncRunning(str(st, "status")) || !time.Now().Before(deadline) {
			status := "started"
			if !syncRunning(str(st, "status")) && str(st, "jobId") == jobID {
				status = strings.ToLower(str(st, "status"))
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: jobID, Status: status, Target: targetPtr(f), Fields: map[string]any{
				"syncStatus": str(st, "status"), "syncJobId": str(st, "jobId"), "entitiesUpserted": st["entitiesUpserted"],
			}})
		}

		time.Sleep(min(pollInterval, time.Until(deadline)))
	}
}
