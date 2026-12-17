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
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newDeployCmd(f *factory.Factory) *cobra.Command {
	var (
		label string
		wait  waitOptions
	)

	cmd := &cobra.Command{
		Use:   "deploy <apiId>",
		Short: "Deploy an API",
		Long: `Deploy an API: the management API records a new deployment (a PUBLISH_API
event) that the gateways pick up on their next sync.

--wait waits until the management API reports the new deployment (its number
above the previous one, and the API's deploymentState DEPLOYED), then prints its
event id, number, label and time; --timeout bounds the wait and needs --wait
(exit 2 without it). When it expires the exit code is 9 with "retryable": false:
the deployment may still have been recorded, so do not repeat the deploy blindly;
check 'gctl apim api deployments' first and deploy again only if no new
deployment is listed.

The management API does not say which deployment a gateway runs: a gateway
picks the deployment up on its next sync (every 5 s by default), so a request
sent right after the deploy can still reach the previous definition.
--wait-gateways (implies --wait) also waits until every running gateway that
deploys the API (by its sharding tags) reports a heartbeat at least
--sync-margin after the deployment, that is, it stayed up through two sync
cycles; --timeout bounds both waits. The result gains "gatewaySync" (confirmed,
and each gateway synced, waiting or stale). When the pickup cannot be
confirmed (no gateway deploys the API, a gateway's heartbeat is stale, or the
timeout passed) gctl prints a hint on stderr and still exits 0: the deployment
is recorded. A heartbeat is evidence that the gateway was running, not proof
that it loaded the deployment; to be sure, call the API through the gateway.

After the deploy, gctl compares the API's sharding tags with the tags the
running gateways report ('gctl apim gateway list') and prints a warning on
stderr when no running gateway would deploy the API (a gateway without tags
deploys every API; a tagged gateway deploys an API sharing one of its tags and
none of its !excluded ones). The warning never changes the exit code.`,
		Example: `  gctl apim api deploy /my/api
  gctl apim api deploy 8a7b3c4d-1234-5678-abcd-ef0123456789 --label "v2.1.0 hotfix"
  gctl apim api deploy /my/api --label "release 42" --wait --timeout 2m -o json
  gctl apim api deploy /my/api --wait-gateways -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if cmd.Flags().Changed("sync-margin") && !wait.gateways {
				return clierr.Usage("--sync-margin applies to --wait-gateways only")
			}

			wait.enabled = wait.enabled || wait.gateways

			if cmd.Flags().Changed("timeout") && !wait.enabled {
				return clierr.Usage("--timeout applies to --wait only").
					WithHint("add --wait to wait for the new deployment")
			}

			apiID, err := f.APIM().ResolveAPI(args[0])
			if err != nil {
				return err
			}

			if wait.enabled {
				return runDeployWait(f, apiID, label, wait)
			}

			return runDeploy(f, apiID, label)
		},
	}

	cmd.Flags().StringVar(&label, "label", "", "Deployment label (32 characters max)")
	cmd.Flags().BoolVar(&wait.enabled, "wait", false, "Wait until the management API reports the new deployment, then print it")
	cmd.Flags().DurationVar(&wait.timeout, "timeout", defaultDeployTimeout, "Maximum time --wait waits (needs --wait)")
	cmd.Flags().BoolVar(&wait.gateways, "wait-gateways", false, "Also wait until the running gateways that deploy the API have synced (implies --wait)")
	cmd.Flags().DurationVar(&wait.margin, "sync-margin", apim.DefaultSyncMargin, "How long after the deployment a gateway heartbeat counts as synced (needs --wait-gateways)")

	return cmd
}

func runDeploy(f *factory.Factory, apiID, label string) error {
	if err := requestDeploy(f, apiID, label); err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat == printer.FormatTable {
		p.PrintHint("The gateways pick the deployment up on their next sync (every 5 s by default): " +
			"--wait-gateways waits until they have.")
	}

	return cmdutil.PrintActionResult(p, apiID, "deployed",
		fmt.Sprintf("API '%s' deployment requested.", apiID))
}

func requestDeploy(f *factory.Factory, apiID, label string) error {
	if len(label) > 32 {
		return fmt.Errorf("deployment label exceeds 32 characters")
	}

	if err := f.APIM().DeployAPI(apiID, label); err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == 400 {
			return fmt.Errorf("%w\nHint: ensure the API has at least one published plan before deploying ('gctl apim plan publish')", err)
		}

		return err
	}

	warnGatewayTags(f, apiID)

	return nil
}
