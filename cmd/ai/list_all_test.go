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

package ai

import (
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil"
)

// FB-09: every gctl ai list leaf accepts --all, in both binaries.
func TestEveryAIListLeafAcceptsAll(t *testing.T) {
	f := testutil.NewFactory(nil).Factory

	for name, root := range map[string]*cobra.Command{"gctl": NewAICmd(f), "gctl-ro": NewAICmdRO(f)} {
		n := 0

		for _, c := range cmdmeta.Leaves(root) {
			if c.Name() != "list" {
				continue
			}

			n++

			if c.Flags().Lookup("all") == nil && c.InheritedFlags().Lookup("all") == nil {
				t.Errorf("%s: %s has no --all", name, c.CommandPath())
			}
		}

		if n < 50 {
			t.Errorf("%s: only %d list leaves checked", name, n)
		}
	}
}
