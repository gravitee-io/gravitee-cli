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

package protectedresource

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

// secretPaths are where a created protected resource holds its client
// secret. They are masked in every -o format; the value leaves gctl only
// through --secret-file or, as AM shows it once, an automatic 0600 file.
var secretPaths = []string{"clientSecret", "secrets[].secret"}

func newCreateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var file, secretFile string

	cmd := &cobra.Command{
		Use:   "create [-f <file>]",
		Short: "Create a protected resource from a JSON file or stdin",
		Long: `Create a protected resource from a JSON body read from a file or stdin. AM returns
the client secret once: it is never printed (the output masks it). It is written
to --secret-file (a new file, mode 0600), or without the flag to a new 0600 file
under ~/.gctl/secrets whose path is printed on stderr. A secret set in the body
(clientSecret) is yours already: it is masked and written only to --secret-file.`,
		Example: `  gctl am protected-resource create --domain my-domain -f resource.json --secret-file ./resource.secret
  gctl am protected-resource create --domain my-domain --file resource.json
  envsubst < resource.json | gctl am protected-resource create --domain my-domain -f -`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := secretout.CheckPath(secretFile); err != nil {
				return err
			}

			return runCreate(f, *domainID, file, secretFile)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	secretout.AddFileFlag(cmd, &secretFile, "the client secret AM returns")
	cmdmeta.SecretOutputFields(cmd, secretPaths...)

	return cmd
}

func runCreate(f *factory.Factory, domainID, file, secretFile string) error {
	body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
	if err != nil {
		return err
	}

	created, err := f.AM().CreateProtectedResource(domainID, body)
	if err != nil {
		return err
	}

	// The secret is saved before anything else can fail: AM shows it once.
	// A secret the caller chose is not written to an automatic file.
	data, found := secretout.MaskPaths(created, secretPaths...)

	var req map[string]any
	_ = json.Unmarshal(body, &req)
	_, chosen := req["clientSecret"]

	if _, derr := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: secretFile, What: "the client secret", ID: protectedResourceName(req), Once: !chosen,
		Hint: "it is the clientSecret of your request body",
	}); derr != nil {
		return derr
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printProtectedResourceDetail(p, data)
}

// protectedResourceName names the automatic secret file.
func protectedResourceName(req map[string]any) string {
	if name, ok := req["name"].(string); ok && name != "" {
		return name
	}

	return "protected-resource"
}
