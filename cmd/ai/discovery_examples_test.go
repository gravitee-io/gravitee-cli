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
	"bytes"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// TestDiscoveryDiscoveryExamplesRunAgainstTheFake runs every example of `ai
// plugin`, `ai status` and `ai version` against gammafake over HTTP (4.14.3
// shapes). A `<id>` placeholder becomes a catalogue id. Every example exits
// 0 (an `ai status --exit-code` example may exit 10: the fake holds an
// undeployed API), writes to stdout unless -q, and sends no mutating
// request.
func TestDiscoveryDiscoveryExamplesRunAgainstTheFake(t *testing.T) {
	rw, _ := trees()
	seen := map[string]int{}

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !strings.HasPrefix(path, "ai plugin ") && path != "ai status" && path != "ai version" {
			continue
		}

		examples := w1ExampleLines(leaf.Example)
		if len(examples) == 0 {
			t.Errorf("%s has no example", path)

			continue
		}

		for _, ex := range examples {
			seen[path]++

			t.Run(ex, func(t *testing.T) {
				args := strings.Fields(strings.ReplaceAll(strings.TrimPrefix(ex, "gctl ai "), "<id>", "cache"))
				fake := gammafake.New(t)
				f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
				out, _ := f.IOStreams.Out.(*bytes.Buffer)

				code := 0
				if err := runLeaf(t, f, false, args...); err != nil {
					code = clierr.Classify(err).ExitCode()
				}

				exitCode := strings.Contains(ex, "--exit-code")
				if code != 0 && (!exitCode || code != 10) {
					t.Fatalf("example exit %d", code)
				}

				quiet := strings.Contains(ex, " -q")
				if quiet != (out.Len() == 0) {
					t.Fatalf("quiet %v but stdout has %d bytes", quiet, out.Len())
				}

				if muts := fake.MutatingRequests(); len(muts) != 0 {
					t.Fatalf("mutating requests %v", muts)
				}
			})
		}
	}

	if len(seen) != 6 {
		t.Fatalf("ran the examples of %d leaves (%v), want 6", len(seen), seen)
	}
}

// TestDoctorGatewayCheckAgainstTheFake runs AI-DEPLOY-003 over HTTP against
// gammafake: the two APIM v1 reads exist there and the check passes.
func TestDoctorGatewayCheckAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
	out, _ := f.IOStreams.Out.(*bytes.Buffer)

	if err := runLeaf(t, f, false, "doctor", "--check", "AI-DEPLOY-003", "-o", "json"); err != nil {
		t.Fatalf("doctor: %v", err)
	}

	if s := out.String(); !strings.Contains(s, `"id": "AI-DEPLOY-003"`) || !strings.Contains(s, `"status": "pass"`) {
		t.Fatalf("report = %s", s)
	}

	if muts := fake.MutatingRequests(); len(muts) != 0 {
		t.Fatalf("mutating requests %v", muts)
	}
}
