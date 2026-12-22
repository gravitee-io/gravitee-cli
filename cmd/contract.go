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

package cmd

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// contractRoots are the first path words whose errors follow the ai contract.
var contractRoots = map[string]bool{"ai": true, "commands": true, "deploy": true}

// inContract reports whether the executed command belongs to a subtree that
// uses the clierr contract.
func inContract(executed *cobra.Command, err error) bool {
	if _, ok := clierr.As(err); ok {
		return true
	}

	if executed == nil {
		return false
	}

	parts := strings.Fields(executed.CommandPath())

	return len(parts) > 1 && contractRoots[parts[1]]
}

// structuredProducts are the product roots whose errors follow the
// contract when the run is structured (see structuredProduct).
var structuredProducts = map[string]bool{"apim": true, "am": true}

// structuredProduct reports whether an apim or am command ran with -o json
// or -o yaml (or GCTL_OUTPUT), or under GCTL_AGENT: its errors then follow
// the contract too (an error envelope on stderr in the output format, exit
// codes 2-10), so an agent can tell invalid, not found, conflict and an
// unreachable server apart. A person's table run keeps the house behaviour
// ("Error: ...", exit 1) unchanged.
func structuredProduct(executed *cobra.Command, args []string) bool {
	if executed == nil {
		return false
	}

	parts := strings.Fields(executed.CommandPath())
	if len(parts) < 2 || !structuredProducts[parts[1]] {
		return false
	}

	if strings.TrimSpace(os.Getenv(aicmd.EnvAgent)) != "" {
		return true
	}

	format := effectiveFormat(executed, args)

	return format == clierr.FormatJSON || format == "yaml"
}

// renderError is clierr.Render; tests swap it to force an encoding failure.
var renderError = clierr.Render

// renderContractError writes the error in the effective format. When that
// encoding fails it falls back to JSON, then to text, so stderr is never
// empty and a refusal never loses its plan and confirm token.
// Render writes nothing when it fails, so a fallback never
// follows half a document.
func renderContractError(f *factory.Factory, executed *cobra.Command, err error, args []string) int {
	ce := clierr.Classify(err)
	w := aicmd.NewScrubWriter(f.IOStreams.Err)
	format := effectiveFormat(executed, args)

	if renderError(w, ce, format) != nil {
		for _, fallback := range []string{clierr.FormatJSON, "table"} {
			if fallback != format && renderError(w, ce, fallback) == nil {
				break
			}
		}
	}

	return ce.ExitCode()
}

// effectiveFormat finds the output format even when flag parsing failed: an
// explicit -o/--output in argv wins, then the parsed flag (whose default comes
// from GCTL_OUTPUT), then GCTL_OUTPUT, then table.
func effectiveFormat(executed *cobra.Command, args []string) string {
	if v := scanOutputArg(args); v != "" {
		return v
	}

	if executed != nil {
		if fl := executed.Flags().Lookup("output"); fl != nil && fl.Value.String() != "" {
			return fl.Value.String()
		}

		if fl := executed.Flags().Lookup("json"); fl != nil && fl.Value.String() == "true" {
			return clierr.FormatJSON
		}
	}

	if v := os.Getenv("GCTL_OUTPUT"); v != "" {
		return v
	}

	return "table"
}

func scanOutputArg(args []string) string {
	found := ""

	for i := 0; i < len(args); i++ {
		a := args[i]

		switch {
		case a == "--":
			return found
		case a == "-o" || a == "--output":
			if i+1 < len(args) {
				found = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--output="):
			found = strings.TrimPrefix(a, "--output=")
		case strings.HasPrefix(a, "-o") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			found = strings.TrimPrefix(strings.TrimPrefix(a, "-o"), "=")
		case a == "--json":
			found = clierr.FormatJSON
		}
	}

	return found
}
