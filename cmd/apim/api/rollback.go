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

package api

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const rollbackLong = `Roll an API back to the definition of a previous deployment.

--to <deploymentId> takes the ID column of 'gctl apim api deployments <apiId>'
(a PUBLISH_API event of this API). It is dangerous: the definition returns to
that deployment and changes made since (plans, flows, policies) are discarded.
gctl reads the deployment first, then prints a plan and refuses to run it
(exit 2, nothing sent) until it is confirmed:
  --dry-run          print the plan and its confirm token, change nothing
  --confirm <token>  run exactly the plan the token was issued for (10 minutes)
  --yes              confirm interactively, accepted only when stdin is a terminal

The server restores the definition in the store and the API reads
NEED_REDEPLOY: the gateway runs the restored definition once the API is deployed
again ('gctl apim api deploy <apiId> --wait'). Only the internal flow (the
Guardrails of the API) reaches the gateways at once; on an API that gateways
already run, the server records that as a deployment of its own, labelled
"Internal flow restored by a rollback".

--event-id <eventId> is the earlier form of the same call, DEPRECATED: it sends
the rollback at once, without reading the event and without a plan or token,
and prints a deprecation warning. Use --to.`

func newRollbackCmd(f *factory.Factory) *cobra.Command {
	var (
		eventID string
		to      string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "rollback <apiId> (--to <deploymentId> | --event-id <eventId>)",
		Short: "Rollback an API to a previous version",
		Long:  rollbackLong,
		Example: `  gctl apim api deployments /my/api
  gctl apim api rollback /my/api --to aaaa1111-bbbb-2222-cccc-333344445555 --dry-run -o json
  gctl apim api rollback /my/api --to aaaa1111-bbbb-2222-cccc-333344445555 --confirm <token>
  gctl apim api rollback /my/api --event-id aaaa1111-bbbb-2222-cccc-333344445555`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := checkRollbackFlags(cmd, to, eventID); err != nil {
				return err
			}

			apiID, err := f.APIM().ResolveAPI(args[0])
			if err != nil {
				return err
			}

			if to != "" {
				return runRollbackTo(f, cmd, apiID, to, confirm)
			}

			return runRollback(f, apiID, eventID)
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "Deployment to restore: an ID from 'gctl apim api deployments' (planned and confirmed)")
	cmd.Flags().StringVar(&eventID, "event-id", "", "Deprecated: event ID to rollback to (sent at once, without a plan); use --to")
	aicmd.AddConfirmFlags(cmd, &confirm)

	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// checkRollbackFlags requires exactly one of --to and --event-id; the
// confirmation flags belong to --to.
func checkRollbackFlags(cmd *cobra.Command, to, eventID string) error {
	switch {
	case to != "" && eventID != "":
		return clierr.Usage("--to and --event-id cannot be used together").
			WithHint("use --to: it reads the deployment and plans the rollback")
	case to == "" && eventID == "":
		return clierr.Usage("--to is required").
			WithHint("list the deployments with 'gctl apim api deployments <apiId>'")
	case eventID != "":
		for _, name := range []string{"dry-run", "confirm", "yes"} {
			if cmd.Flags().Changed(name) {
				return clierr.Usage("--%s applies to --to only", name).
					WithHint("use --to <deploymentId> for a planned and confirmed rollback")
			}
		}
	}

	return nil
}

// runRollbackTo reads the deployment and the API, plans the rollback and
// sends it only once confirmed (confirmation model, internal/aicmd).
func runRollbackTo(f *factory.Factory, cmd *cobra.Command, apiID, to string, confirm aicmd.ConfirmOpts) error {
	if err := client.ValidateID(to); err != nil {
		return clierr.Usage("--to: %s", err.Error())
	}

	ev, err := deploymentEvent(f, apiID, to)
	if err != nil {
		return err
	}

	apiRaw, err := f.APIM().GetAPI(apiID)
	if err != nil {
		return err
	}

	number, label := aiop.Str(ev, "properties.DEPLOYMENT_NUMBER"), aiop.Str(ev, "properties.DEPLOYMENT_LABEL")
	body := map[string]string{"eventId": to}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
	w.Notes = []string{
		fmt.Sprintf("the API definition returns to deployment #%s%s of %s; changes made since are discarded",
			number, labelSuffix(label), aiop.Str(ev, "createdAt")),
		"the gateway runs the restored definition after the next deploy: gctl apim api deploy " + apiID + " --wait",
	}
	w.Items = []aicmd.PlanItem{{
		Action: "rollback", Method: http.MethodPost, Path: client.V2Path(f.Resolved.Env, "apis/"+apiID+"/_rollback"),
		Kind: "API", ID: apiID, Description: "restore deployment #" + number,
		BeforeDigest: aicmd.BeforeDigest(apiRaw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if err := f.APIM().RollbackAPI(apiID, to); err != nil {
			return aicmd.Action{}, err
		}

		fields := map[string]any{"eventId": to, "deploymentNumber": number, "deploymentLabel": label}

		if after, err := f.APIM().GetAPI(apiID); err == nil {
			if m, derr := aiop.Decode(after); derr == nil {
				fields["deploymentState"] = aiop.Str(m, "deploymentState")
			}
		}

		return aicmd.Action{ID: apiID, Status: "rolled-back", Fields: fields}, nil
	})
}

// deploymentEvent reads the event and checks it is a deployment of apiID.
func deploymentEvent(f *factory.Factory, apiID, eventID string) (map[string]any, error) {
	data, err := f.APIM().GetAPIEvent(apiID, eventID)
	if err != nil {
		if clierr.Classify(err).Code == clierr.CodeNotFound {
			return nil, clierr.NotFound("deployment %q of API %q not found", eventID, apiID).
				WithHint("list the deployments with 'gctl apim api deployments " + apiID + "'")
		}

		return nil, err
	}

	ev, err := aiop.Decode(data)
	if err != nil {
		return nil, err
	}

	if t := aiop.Str(ev, "type"); t != apim.EventTypePublishAPI {
		return nil, clierr.Usage("event %q is a %s event, not a deployment", eventID, clierr.Sanitize(t)).
			WithHint("use an ID from 'gctl apim api deployments " + apiID + "'")
	}

	if owner := aiop.Str(ev, "properties.API_ID"); owner != "" && owner != apiID {
		return nil, clierr.Usage("deployment %q belongs to another API", eventID).
			WithHint("use an ID from 'gctl apim api deployments " + apiID + "'")
	}

	return ev, nil
}

func labelSuffix(label string) string {
	if label == "" {
		return ""
	}

	return fmt.Sprintf(" (%q)", label)
}

func runRollback(f *factory.Factory, apiID, eventID string) error {
	fmt.Fprintln(f.IOStreams.Err, "Warning: --event-id is deprecated: it rolls back at once, without a plan or confirmation. "+
		"Use --to <deploymentId> (gctl apim api rollback "+apiID+" --to "+eventID+" --dry-run).")

	if err := f.APIM().RollbackAPI(apiID, eventID); err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if printer.IsStructured(p.Format) || p.Format == printer.FormatID {
		return p.PrintDetail(map[string]string{
			"id":      apiID,
			"eventId": eventID,
			"status":  "rolled-back",
		})
	}

	p.PrintMessage("API '%s' rolled back to event '%s'.", apiID, eventID)

	return nil
}
