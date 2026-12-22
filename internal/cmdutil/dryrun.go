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
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// InstallDryRun puts the client behind a client.DryRunGuard when cmd is an
// apim or am write run with the --dry-run gctl added to it (marked
// cmdmeta.DryRunIntercept), and holds the command's own output back: the
// caller prints the plan instead (cmd.finishDryRun). It must run before the
// first service is built from f.Client. Any other command is unchanged.
func InstallDryRun(f *factory.Factory, cmd *cobra.Command) {
	if cmd.Annotations[cmdmeta.KeyDryRun] != cmdmeta.DryRunIntercept || f.Client == nil || f.DryRun != nil {
		return
	}

	if on, err := cmd.Flags().GetBool("dry-run"); err != nil || !on {
		return
	}

	guard := client.NewDryRunGuard(f.Client, client.ROPostAllowList)
	f.Client = guard
	f.DryRun = &factory.DryRun{Guard: guard, Out: f.IOStreams.Out}
	f.IOStreams.Out = &f.DryRun.Held
}
