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

package application

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/secretout"
)

// clientSecretPaths are where an OAuth (DCR) application holds its client
// secret. One rule for secrets in output (FB-E6; security review SEC-2):
// get, create and update mask it in every -o format, in both binaries.
var clientSecretPaths = []string{"settings.oauth.clientSecret", "settings.oauth.client_secret"}

//nolint:gosec // help text, not a credential
const clientSecretHelp = `

An OAuth (DCR) application's client secret (settings.oauth.clientSecret) is
never printed: every -o format masks it. In gctl, --secret-file <path> writes
it to a new file (mode 0600); gctl-ro never reveals it.`

// addSecretFileFlag declares the masked paths and, in gctl only, adds
// --secret-file.
func addSecretFileFlag(f *factory.Factory, cmd *cobra.Command, path *string) {
	if !f.ReadOnly {
		secretout.AddFileFlag(cmd, path, "the client secret of an OAuth (DCR) application")
	}

	cmdmeta.SecretOutputFields(cmd, clientSecretPaths...)
}

// maskClientSecret masks the client secret of an application response and
// writes it to secretFile when one is given; otherwise a stderr note says
// how to get it.
func maskClientSecret(f *factory.Factory, data []byte, secretFile, appID string) (json.RawMessage, error) {
	masked, found := secretout.MaskPaths(data, clientSecretPaths...)

	hint := "write it to a file with 'gctl apim application get " + appID + " --secret-file <path>'."
	if f.ReadOnly {
		hint = "gctl-ro never reveals it."
	}

	if _, err := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: secretFile, What: "the client secret", ID: appID, Hint: hint,
	}); err != nil {
		return nil, err
	}

	return masked, nil
}

// appIDOf returns the id of an application response ("" when it has none).
func appIDOf(data []byte) string {
	var m struct {
		ID string `json:"id"`
	}

	_ = json.Unmarshal(data, &m)

	return m.ID
}
