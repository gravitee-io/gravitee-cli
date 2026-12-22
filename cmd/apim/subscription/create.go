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

package subscription

import (
	"encoding/json"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type createOptions struct {
	factory  *factory.Factory
	apiID    string
	planID   string
	appID    string
	apiKey   string
	metadata cmdutil.MetadataFlags
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &createOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "create --api <apiId> --plan <planId> --app <appId>",
		Short: "Create a subscription",
		Long: `Create a subscription. --metadata key=value (repeatable) and --metadata-file set the
subscription metadata a policy reads as #subscription.metadata[...]; the answer must
hold them, else the command fails after the create (the subscription exists).
Metadata values are printed masked (they often hold credentials; --show-secrets
shows them), and a --metadata value that holds the mask is refused.`,
		Example: `  gctl apim subscription create --api 8a7b3c4d --plan a1b2c3d4 --app e5f6a7b8
  gctl apim subscription create --api 8a7b3c4d --plan a1b2c3d4 --app e5f6a7b8 --metadata team=payments --metadata tier=gold`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run()
		},
	}

	cmdutil.AddAPIFlag(cmd, &opts.apiID)
	cmd.Flags().StringVar(&opts.planID, "plan", "", "Plan ID (required)")
	_ = cmd.MarkFlagRequired("plan")
	cmd.Flags().StringVar(&opts.appID, "app", "", "Application ID (required)")
	_ = cmd.MarkFlagRequired("app")
	cmdutil.AcceptFlagAs(cmd, "app", "application")
	cmd.Flags().StringVar(&opts.apiKey, "api-key", "", "Custom API key")
	cmdutil.AddMetadataFlags(cmd, &opts.metadata, "subscription")

	return cmd
}

func (o *createOptions) run() error {
	f := o.factory

	md, err := o.metadata.Parse(f.IOStreams.In)
	if err != nil {
		return err
	}

	data, err := f.APIM().CreateSubscription(o.apiID, apim.CreateSubscriptionBody{
		PlanID:       o.planID,
		AppID:        o.appID,
		CustomAPIKey: o.apiKey,
		Metadata:     md,
	})
	if err != nil {
		return err
	}

	if merr := checkMetadata(data, md); merr != nil {
		return merr
	}

	data = cmdutil.MaskMetadataJSON(data, f.ShowSecrets)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printSubCreateDetail(p, data)
}

// checkMetadata fails when the created subscription does not hold the
// metadata sent: the subscription exists, so the error names its id.
func checkMetadata(data json.RawMessage, want map[string]string) error {
	if len(want) == 0 {
		return nil
	}

	var created struct {
		ID       string         `json:"id"`
		Metadata map[string]any `json:"metadata"`
	}

	_ = json.Unmarshal(data, &created)

	missing := cmdutil.MissingMetadata(want, created.Metadata)
	if len(missing) == 0 {
		return nil
	}

	return clierr.Conflict("subscription %s was created, but its metadata does not hold %s as sent",
		clierr.Sanitize(created.ID), clierr.Sanitize(strings.Join(missing, ", "))).
		WithHint("read it with 'gctl apim subscription get'; do not create it again")
}
