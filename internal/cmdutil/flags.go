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

package cmdutil

import (
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/factory"
)

// AddAPIFlag registers the standard --api flag on cmd, bound to target,
// and marks it required. All APIM subcommands that target a specific API
// should use this so the flag's behavior (description, shortcut, validation)
// lives in one place.
func AddAPIFlag(cmd *cobra.Command, target *string) {
	cmd.Flags().StringVar(target, "api", "",
		"API id or context path (e.g. /my/api) (required)")
	_ = cmd.MarkFlagRequired("api")

	// MarkFlagRequired checks presence, not content: --api "" would pass.
	// Reject it explicitly before RunE so callers never hit the server with
	// an empty id (which silently resolves to wrong endpoints - see B3).
	prev := cmd.PreRunE
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if prev != nil {
			if err := prev(c, args); err != nil {
				return err
			}
		}

		return RequireNonEmpty("--api", *target)
	}

	// A leaf that takes the API as --api rejects it as an argument with a
	// hint instead of cobra's bare "unknown command" (R2-C15).
	if prevArgs := cmd.Args; prevArgs != nil {
		cmd.Args = func(c *cobra.Command, args []string) error {
			if err := prevArgs(c, args); err != nil {
				return fmt.Errorf("%w\nHint: pass the API with --api <apiId>, not as an argument", err)
			}

			return nil
		}
	}
}

// AddAPIFlagOrArg registers --api on a command that also accepts the API as
// its only argument (an id or a context path), e.g. 'plan list <apiId>'.
// Exactly one of the two is required; both must name the same API.
func AddAPIFlagOrArg(f *factory.Factory, cmd *cobra.Command, target *string) {
	cmd.Flags().StringVar(target, "api", "",
		"API id or context path (e.g. /my/api); the API can also be given as the argument")
	cmd.Args = cobra.MaximumNArgs(1)

	prev := cmd.PreRunE
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if prev != nil {
			if err := prev(c, args); err != nil {
				return err
			}
		}

		if len(args) == 1 {
			if err := apiFromArg(f, args[0], target); err != nil {
				return err
			}
		}

		if *target == "" {
			return fmt.Errorf("an API is required\nHint: give it as the argument or with --api <apiId>")
		}

		return nil
	}
}

// apiFromArg resolves the API argument into target; a different --api value
// is refused.
func apiFromArg(f *factory.Factory, arg string, target *string) error {
	if err := RequireNonEmpty("apiId", arg); err != nil {
		return err
	}

	id := arg

	if svc := f.APIM(); svc != nil {
		resolved, err := svc.ResolveAPI(id)
		if err != nil {
			return err
		}

		id = resolved
	}

	if *target != "" && *target != id {
		return fmt.Errorf("the argument and --api name different APIs\nHint: give the API once, as the argument or with --api <apiId>")
	}

	*target = id

	return nil
}
