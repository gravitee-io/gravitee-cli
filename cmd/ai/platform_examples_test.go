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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// platformGroups are the groups owned by.
var platformGroups = []string{"plan", "subscription", "application", "deployable", "guardrail"}

// TestPlatformExamplesRunAgainstTheFake runs every example of every platform
// leaf against gammafake (recorded 4.14.3 shapes): reads exit 0, --dry-run
// examples exit 0 with zero mutating requests, and no example needs a file
// that is not given or exits with an unexpected code.
func TestPlatformExamplesRunAgainstTheFake(t *testing.T) {
	rw, _ := trees()

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !isPlatform(path) {
			continue
		}

		examples := exampleLines(leaf.Example)
		if len(examples) == 0 {
			t.Errorf("%s has no example", path)

			continue
		}

		for _, ex := range examples {
			args := strings.Fields(strings.TrimPrefix(ex, "gctl ai "))
			if usesFile(args) {
				continue // needs a local file: covered by the package tests
			}

			t.Run(ex, func(t *testing.T) {
				fake := gammafake.New(t)
				f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
				err := runLeaf(t, f, false, args...)

				code := 0
				if err != nil {
					code = clierr.Classify(err).ExitCode()
				}

				dry := contains(args, "--dry-run")

				switch {
				case cmdmeta.Tier(leaf) == cmdmeta.TierRead && code != 0:
					t.Fatalf("read example exit %d: %v", code, err)
				case dry && (code != 0 || len(fake.MutatingRequests()) != 0):
					t.Fatalf("dry-run example exit %d, mutating %v: %v", code, fake.MutatingRequests(), err)
				case code != 0 && code != 6:
					// 6: the stateless replay cannot show the written state.
					t.Fatalf("example exit %d: %v", code, err)
				}
			})
		}
	}
}

func isPlatform(path string) bool {
	for _, g := range platformGroups {
		if strings.HasPrefix(path, "ai "+g+" ") {
			return true
		}
	}

	return false
}

func exampleLines(example string) []string {
	var out []string

	for _, l := range strings.Split(example, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "gctl ai ") {
			out = append(out, l)
		}
	}

	return out
}

func usesFile(args []string) bool {
	for i, a := range args {
		if (a == "-f" || a == "--policy-file" || a == "--file") && i+1 < len(args) {
			return true
		}
	}

	return false
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}
