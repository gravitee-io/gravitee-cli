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
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/secretout"
)

// appSecretPaths are where an AM application, or one of its secrets, holds a
// client secret. Every am app command masks them, in every -o format and in
// gctl and gctl-ro alike (FB-28, FB-E6): the value leaves gctl only through
// --secret-file, or for a secret AM shows once, through an automatic 0600
// file whose path is printed.
var appSecretPaths = []string{
	"settings.oauth.clientSecret", "secrets[].secret", "secrets[].clientSecret",
	"clientSecret", "secret", "[].secret", "[].clientSecret", "data[].secret",
}

// maskApp masks every client secret of an AM response.
func maskApp(data []byte) (json.RawMessage, []secretout.Secret) {
	return secretout.MaskPaths(data, appSecretPaths...)
}

// rotateHint says how to get a client secret that AM no longer shows.
func rotateHint(appID string) string {
	return fmt.Sprintf("AM shows a client secret only when it is created or renewed: rotate it with "+
		"'gctl am app secret renew <secretId> --app-id %s --secret-file <path>'.", appID)
}

// noteMaskedSecret prints the masked-secret note when secrets were masked.
func noteMaskedSecret(errOut io.Writer, found []secretout.Secret, appID string) {
	_, _ = secretout.Deliver(errOut, found, secretout.Delivery{What: "the client secret", Hint: rotateHint(appID)})
}

// maxClientSecret caps a client secret read from stdin.
const maxClientSecret = 4096

// clientSecretArg resolves --client-secret / --client-secret-stdin. The flag
// form still works but warns: argv is visible in process listings. The value
// is registered with the known-secrets scrubber, so a server error that
// echoes it prints the mask.
func clientSecretArg(flagValue string, fromStdin bool, in io.Reader, errOut io.Writer) (string, error) {
	switch {
	case fromStdin && flagValue != "":
		return "", clierr.Usage("--client-secret and --client-secret-stdin are mutually exclusive")
	case fromStdin:
		line, err := bufio.NewReader(io.LimitReader(in, maxClientSecret+1)).ReadString('\n')
		if err != nil && err != io.EOF {
			return "", clierr.Usage("failed to read the client secret from stdin")
		}

		v := strings.TrimRight(line, "\r\n")
		if v == "" {
			return "", clierr.Usage("no client secret on stdin").WithHint("pipe it in, e.g. from a password manager")
		}

		if len(v) > maxClientSecret {
			return "", clierr.Usage("the client secret on stdin is longer than %d bytes", maxClientSecret)
		}

		return secretout.New(v).UnsafeValue(), nil
	case flagValue != "":
		_, _ = fmt.Fprintln(errOut, "Warning: --client-secret is visible in process listings and shell history; prefer --client-secret-stdin.")

		return secretout.New(flagValue).UnsafeValue(), nil
	default:
		return "", nil
	}
}
