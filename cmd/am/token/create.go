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

package token

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

// OneTimeTokenHelp says where a new token value goes (security review
// SEC-1, the one rule for secrets in output).
const OneTimeTokenHelp = `AM returns the token value once. gctl never prints it (-o json and -o yaml
mask "token"): it is written to --secret-file (a new file, mode 0600), or
without the flag to a new 0600 file under ~/.gctl/secrets whose path is printed
on stderr.`

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var userID, file, secretFile string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an access token for an organization user (the value goes to a file)",
		Long:  "Create a management API access token for an organization user. " + OneTimeTokenHelp,
		Example: `  gctl am token create --user user-uuid --secret-file ./ci.token
  gctl am token create --user user-uuid -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}
			if err := secretout.CheckPath(secretFile); err != nil {
				return err
			}
			return runCreate(f, userID, file, secretFile)
		},
	}
	cmd.Flags().StringVar(&userID, "user", "", "Organization user ID (required)")
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file with token definition")
	_ = cmd.MarkFlagRequired("user")
	secretout.AddFileFlag(cmd, &secretFile, "the token value")
	cmdmeta.SecretOutputFields(cmd, "token")
	return cmd
}

func runCreate(f *factory.Factory, userID, file, secretFile string) error {
	var body json.RawMessage
	if file != "" {
		var err error
		body, err = cmdutil.ReadJSONFile(file)
		if err != nil {
			return err
		}
	} else {
		body = json.RawMessage(`{}`)
	}

	data, err := f.AM().CreateOrgUserToken(userID, body)
	if err != nil {
		return err
	}

	masked, err := DeliverToken(f, data, secretFile)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}
	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(masked)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(masked, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}
	p.PrintMessage("Token created (ID: %s).", cmdutil.StringField(m, "id"))
	return nil
}

// DeliverToken masks the token value of an AM token response and writes it
// to secretFile, or to an automatic 0600 file: AM shows it only once. A
// response without a value is returned as it is (masked).
func DeliverToken(f *factory.Factory, data []byte, secretFile string) (json.RawMessage, error) {
	masked, found := secretout.MaskPaths(data, "token")

	var m map[string]any
	_ = json.Unmarshal(masked, &m)

	if _, err := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: secretFile, What: "the token", ID: cmdutil.StringField(m, "id"), Once: true,
	}); err != nil {
		return nil, err
	}

	return masked, nil
}
