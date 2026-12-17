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

package apim

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/factory"
)

// R2-D1: apim --help points to the declarative path.
func TestAPIMHelpLinksDeclarativePath(t *testing.T) {
	long := NewAPIMCmd(&factory.Factory{}).Long

	for _, want := range []string{"gctl ai apply", "gctl ai diff", "gctl ai export", "PROXY", "gctl apim api create --help"} {
		if !strings.Contains(long, want) {
			t.Errorf("apim --help lacks %q", want)
		}
	}
}

func leafPaths(root *cobra.Command) map[string]bool {
	out := map[string]bool{}

	var visit func(c *cobra.Command, prefix string)
	visit = func(c *cobra.Command, prefix string) {
		for _, child := range c.Commands() {
			p := strings.TrimSpace(prefix + " " + child.Name())
			if child.HasSubCommands() {
				visit(child, p)

				continue
			}

			out[p] = true
		}
	}

	visit(root, "")

	return out
}

// The apimam reads are in gctl and gctl-ro; the writes only in gctl.
func TestApimAmCommandsRegistered(t *testing.T) {
	reads := []string{"api deployments", "api events", "instance list", "instance get", "tag list"}
	writes := []string{"api rollback", "api set-tags", "tag create", "tag delete", "api deploy"}

	rw := leafPaths(NewAPIMCmd(&factory.Factory{}))
	ro := leafPaths(NewAPIMCmdRO(&factory.Factory{}))

	for _, p := range append(append([]string{}, reads...), writes...) {
		if !rw[p] {
			t.Errorf("gctl apim %s is missing", p)
		}
	}

	for _, p := range reads {
		if !ro[p] {
			t.Errorf("gctl-ro apim %s is missing", p)
		}
	}

	for _, p := range writes {
		if ro[p] {
			t.Errorf("gctl-ro apim %s must not exist", p)
		}
	}
}
