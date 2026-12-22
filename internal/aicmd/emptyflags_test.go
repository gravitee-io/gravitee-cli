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

package aicmd

import (
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
)

func TestCheckEmptyCreateFlags(t *testing.T) {
	build := func(name string) *cobra.Command {
		c := &cobra.Command{Use: name}
		c.Flags().String("agent", "", "")
		c.Flags().String("description", "", "")
		c.Flags().Bool("keyless", false, "")

		return c
	}

	for _, tc := range []struct {
		leaf string
		args []string
		want bool
	}{
		{"create", []string{"--agent", ""}, true},
		{"duplicate", []string{"--agent=  "}, true},
		{"create", []string{"--agent", "a1"}, false},
		{"create", []string{"--description", ""}, false},
		{"create", []string{"--keyless"}, false},
		{"create", nil, false},
		{"update", []string{"--agent", ""}, false},
	} {
		c := build(tc.leaf)
		if err := c.Flags().Parse(tc.args); err != nil {
			t.Fatal(err)
		}

		err := CheckEmptyCreateFlags(c)
		if got := err != nil; got != tc.want {
			t.Errorf("%s %v: err %v, want refused=%v", tc.leaf, tc.args, err, tc.want)
		}

		if ce, ok := clierr.As(err); err != nil && (!ok || ce.Code != clierr.CodeUsage) {
			t.Errorf("%s %v: %v is not a usage error", tc.leaf, tc.args, err)
		}
	}
}
