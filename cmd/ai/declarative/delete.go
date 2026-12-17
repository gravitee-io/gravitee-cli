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

package declarative

import (
	"bytes"
	"encoding/json"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

type deleteOpts struct {
	files           []string
	parent          string
	confirm         aicmd.ConfirmOpts
	continueOnError bool
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	opts := &deleteOpts{}

	cmd := &cobra.Command{
		Use:   "delete [<Kind> <hrid>]",
		Short: "Delete declared resources",
		Long: `Delete the objects the manifests declare (in reverse apply order), or one object by kind and
hrid (natural key for gctl reconcile kinds).

Always dangerous: it makes no request that deletes until confirmed with --confirm <token> (from
--dry-run or the exit-2 envelope). --dry-run sends a server DELETE ?dryRun=true only for kinds whose
server honours it (SharedPolicyGroup, AuthzPdp, AuthzEntity, AuthzPolicy) on APIM 4.14 or later;
every other DELETE ignores dryRun and deletes, so for those the dry run is a client plan only.
An Application is archived, never deleted (server rule).`,
		Example: `gctl ai delete -f stack/ --dry-run -o json
gctl ai delete -f stack/ --confirm gct1.1765000000.0123456789abcdef
gctl ai delete ApiV4Definition my-llm-proxy --dry-run
gctl ai delete Subscription my-sub --parent my-api --dry-run`,
		Args: aicmd.MaximumArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDelete(f, cmd, opts, args)
		},
	}

	addFileFlag(cmd, &opts.files)
	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmd.Flags().StringVar(&opts.parent, "parent", "", "Parent hrid of a nested kind (apiHrid or portalHrid)")
	cmd.Flags().BoolVar(&opts.continueOnError, "continue-on-error", false,
		"Keep deleting the remaining items after a failure")

	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunServer)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceAutomation, cmdmeta.SurfaceGamma)

	return cmd
}

// singleDoc builds the manifest of `delete <Kind> <hrid>`.
func singleDoc(args []string, parent string) (*apply.Set, error) {
	kind, key := args[0], args[1]
	doc := map[string]any{"kind": kind}

	if k := automation.KindByName(kind); k != nil {
		doc["hrid"] = key

		if k.Nested() {
			if parent == "" {
				return nil, clierr.Usage("%s needs --parent <%s>", kind, k.ParentField)
			}

			doc[k.ParentField] = parent
		}
	} else if rk := apply.ReconcileKindNamed(kind); rk != nil {
		doc["apiVersion"] = apply.GctlAPIVersion

		if rk.KeyField != "" {
			doc[rk.KeyField] = key
		}
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, clierr.Usage("invalid kind or hrid")
	}

	return apply.Load([]string{"-"}, bytes.NewReader(data))
}

func runDelete(f *factory.Factory, cmd *cobra.Command, opts *deleteOpts, args []string) error {
	set, err := deleteSet(f, opts, args)
	if err != nil {
		return err
	}

	eng := apply.NewEngine(f.Automation())
	res := apply.NewResult(commandPath(cmd), aicmd.TargetOf(f))

	if err = eng.PlanDelete(set, res); err != nil {
		return err
	}

	plan, err := eng.ConfirmPlan(res, commandPath(cmd))
	if err != nil {
		return err
	}

	if opts.confirm.DryRun {
		return deleteDryRun(f, eng, res, plan)
	}

	if res.Summary.Delete == 0 {
		return printResult(f, res)
	}

	proceed, err := aicmd.Confirm(f, opts.confirm, plan)
	if err != nil || !proceed {
		return err
	}

	eng.RunDelete(res, opts.continueOnError)

	if err := printResult(f, res); err != nil {
		return err
	}

	return outcome(res, false, res.FirstError())
}

func deleteSet(f *factory.Factory, opts *deleteOpts, args []string) (*apply.Set, error) {
	switch {
	case len(args) == 2 && len(opts.files) == 0:
		return singleDoc(args, opts.parent)
	case len(args) == 0 && len(opts.files) > 0:
		return apply.Load(opts.files, f.IOStreams.In)
	default:
		return nil, clierr.Usage("give either -f <file|dir|-> or <Kind> <hrid>").
			WithHint("run 'gctl ai delete --help' for usage")
	}
}

func deleteDryRun(f *factory.Factory, eng *apply.Engine, res *apply.Result, plan *aicmd.Plan) error {
	if err := withToken(f, plan); err != nil {
		return err
	}

	if caps, err := f.AI().Capabilities(); err == nil {
		eng.APIMVersion = caps.APIM
	}

	if err := eng.DeleteDryRun(res); err != nil {
		return err
	}

	res.DryRun, res.Plan = true, plan

	if err := printResult(f, res); err != nil {
		return err
	}

	return outcome(res, false, nil)
}
