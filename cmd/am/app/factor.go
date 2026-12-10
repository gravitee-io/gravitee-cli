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

package app

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// appFactors is the settings.mfa.factor block of an application. The gateway
// reads the factors from this block; the top-level `factors` field is legacy.
type appFactors struct {
	DefaultFactorID    string           `json:"defaultFactorId,omitempty"`
	ApplicationFactors []map[string]any `json:"applicationFactors"`
}

func newAppFactorCmd(f *factory.Factory, domainID *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "factor",
		Short: "Manage MFA factors enabled on an application",
	}

	cmd.AddCommand(newAppFactorListCmd(f, domainID))
	cmd.AddCommand(newAppFactorAddCmd(f, domainID))
	cmd.AddCommand(newAppFactorRemoveCmd(f, domainID))

	return cmd
}

func newAppFactorListCmd(f *factory.Factory, domainID *string) *cobra.Command {
	return &cobra.Command{
		Use:     "list <appID>",
		Short:   "List MFA factors enabled on an application",
		Example: `  gctl am app factor list my-app --domain my-domain`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			data, err := f.AM().GetApplication(*domainID, args[0])
			if err != nil {
				return err
			}

			factors, err := readAppFactors(data)
			if err != nil {
				return err
			}

			return printAppFactors(f, factors)
		},
	}
}

func newAppFactorAddCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var (
		selectionRule string
		isDefault     bool
	)

	cmd := &cobra.Command{
		Use:   "add <appID> <factorID>",
		Short: "Enable an MFA factor on an application",
		Long: `Enable an MFA factor on an application.

AM needs a default factor when the application has any factor. The first factor
you add becomes the default. Use --default to make another factor the default.`,
		Example: `  gctl am app factor add my-app my-otp-factor --domain my-domain
  gctl am app factor add my-app my-sms-factor --domain my-domain --default`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			ruleSet := cmd.Flags().Changed("selection-rule")

			return updateAppFactors(f, *domainID, args[0], func(factors *appFactors) error {
				addFactor(factors, args[1], selectionRule, ruleSet, isDefault)
				return nil
			})
		},
	}

	cmd.Flags().StringVar(&selectionRule, "selection-rule", "", "EL expression that decides when this factor is offered")
	cmd.Flags().BoolVar(&isDefault, "default", false, "Make this factor the default factor")

	return cmd
}

func addFactor(factors *appFactors, factorID, selectionRule string, ruleSet, isDefault bool) {
	found := false
	for _, existing := range factors.ApplicationFactors {
		if id, _ := existing["id"].(string); id == factorID {
			found = true
			if ruleSet {
				existing["selectionRule"] = selectionRule
			}
		}
	}
	if !found {
		factors.ApplicationFactors = append(factors.ApplicationFactors, map[string]any{"id": factorID, "selectionRule": selectionRule})
	}

	if isDefault || factors.DefaultFactorID == "" {
		factors.DefaultFactorID = factorID
	}
}

func newAppFactorRemoveCmd(f *factory.Factory, domainID *string) *cobra.Command {
	return &cobra.Command{
		Use:     "remove <appID> <factorID>",
		Aliases: []string{"rm", "delete"},
		Short:   "Disable an MFA factor on an application",
		Example: `  gctl am app factor remove my-app my-otp-factor --domain my-domain`,
		Args:    cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return updateAppFactors(f, *domainID, args[0], func(factors *appFactors) error {
				kept := make([]map[string]any, 0, len(factors.ApplicationFactors))
				for _, existing := range factors.ApplicationFactors {
					if id, _ := existing["id"].(string); id != args[1] {
						kept = append(kept, existing)
					}
				}

				if len(kept) == len(factors.ApplicationFactors) {
					return fmt.Errorf("factor %q is not enabled on application %q", args[1], args[0])
				}

				factors.ApplicationFactors = kept
				if factors.DefaultFactorID == args[1] {
					factors.DefaultFactorID = ""
					if len(kept) > 0 {
						factors.DefaultFactorID, _ = kept[0]["id"].(string)
					}
				}

				return nil
			})
		},
	}
}

func readAppFactors(data []byte) (*appFactors, error) {
	var app struct {
		Settings struct {
			MFA struct {
				Factor appFactors `json:"factor"`
			} `json:"mfa"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(data, &app); err != nil {
		return nil, fmt.Errorf("failed to parse application: %w", err)
	}

	factors := app.Settings.MFA.Factor
	if factors.ApplicationFactors == nil {
		factors.ApplicationFactors = []map[string]any{}
	}

	return &factors, nil
}

func updateAppFactors(f *factory.Factory, domainID, appID string, change func(*appFactors) error) error {
	data, err := f.AM().GetApplication(domainID, appID)
	if err != nil {
		return err
	}

	factors, err := readAppFactors(data)
	if err != nil {
		return err
	}

	if err = change(factors); err != nil {
		return err
	}

	var defaultID any = factors.DefaultFactorID
	if factors.DefaultFactorID == "" {
		defaultID = nil
	}

	body, _ := json.Marshal(map[string]any{
		"settings": map[string]any{
			"mfa": map[string]any{
				"factor": map[string]any{
					"defaultFactorId":    defaultID,
					"applicationFactors": factors.ApplicationFactors,
				},
			},
		},
	})

	updated, err := f.AM().PatchApplication(domainID, appID, json.RawMessage(body))
	if err != nil {
		return err
	}

	factors, err = readAppFactors(updated)
	if err != nil {
		return err
	}

	return printAppFactors(f, factors)
}

func printAppFactors(f *factory.Factory, factors *appFactors) error {
	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(factors)
	}

	if len(factors.ApplicationFactors) == 0 {
		p.PrintMessage("No factors enabled.")
		return nil
	}

	p.PrintMessage("%-40s%-9s%s", "FACTOR", "DEFAULT", "SELECTION RULE")
	for _, entry := range factors.ApplicationFactors {
		id, _ := entry["id"].(string)
		rule, _ := entry["selectionRule"].(string)
		isDefault := ""
		if id == factors.DefaultFactorID {
			isDefault = "yes"
		}
		p.PrintMessage("%-40s%-9s%s", id, isDefault, rule)
	}

	return nil
}
