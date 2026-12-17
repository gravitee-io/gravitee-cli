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

package user

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type updateOptions struct {
	factory   *factory.Factory
	domainID  *string
	userID    string
	email     string
	firstName string
	lastName  string
	enabled   string
}

func newUpdateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	opts := &updateOptions{factory: f, domainID: domainID}

	cmd := &cobra.Command{
		Use:   "update <userID>",
		Short: "Update a user",
		Long: `Update a user's email, first name or last name (user PUT), or enable or
disable the user with --enabled. --enabled goes through the user status route,
the same call as 'gctl am user disable|enable', so disabling also deletes the
tokens AM issued to the user.
` + accessHelp,
		Example: `  gctl am user update user-id --domain my-domain --email newemail@example.com
  gctl am user update user-id --domain my-domain --firstName John --lastName Doe
  gctl am user update user-id --domain my-domain --enabled false`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			opts.userID = args[0]

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&opts.email, "email", "", "Email address")
	cmd.Flags().StringVar(&opts.firstName, "firstName", "", "First name")
	cmd.Flags().StringVar(&opts.lastName, "lastName", "", "Last name")
	cmd.Flags().StringVar(&opts.enabled, "enabled", "", "Enable or disable the user (true/false)")

	// --enabled false is 'am user disable' (dangerous: disabling ends access).
	return cmdmeta.MaxTier(cmdmeta.MarkWrite(cmd, cmdmeta.DryRunNone), cmdmeta.TierDangerous)
}

func (o *updateOptions) run() error {
	f := o.factory

	body := map[string]any{}

	if o.email != "" {
		body["email"] = o.email
	}

	if o.firstName != "" {
		body["firstName"] = o.firstName
	}

	if o.lastName != "" {
		body["lastName"] = o.lastName
	}

	var enabled *bool

	if o.enabled != "" {
		switch o.enabled {
		case "true", "false":
			v := o.enabled == "true"
			enabled = &v
		default:
			return fmt.Errorf("invalid value '%s' for flag --enabled\nHint: allowed values are true, false", o.enabled)
		}
	}

	if len(body) == 0 && enabled == nil {
		return fmt.Errorf("at least one flag (--email, --firstName, --lastName, --enabled) is required")
	}

	var data json.RawMessage

	if len(body) > 0 {
		raw, _ := json.Marshal(body)

		var err error
		if data, err = f.AM().UpdateUser(*o.domainID, o.userID, json.RawMessage(raw)); err != nil {
			return err
		}
	}

	// The status route, not the PUT: only it makes AM delete a disabled
	// user's tokens.
	if enabled != nil {
		var err error
		if data, err = setStatus(f, *o.domainID, o.userID, *enabled); err != nil {
			return err
		}

		if !*enabled {
			disabledNote(f)
		}
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printUserDetail(p, data)
}
