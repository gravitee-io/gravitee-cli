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
	"regexp"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/redact"
)

// L3 canary harness. Every visible read leaf
// is run in every output format against a server whose every response is a
// canary-expanded template; no canary may reach stdout or stderr.
//
// Area owners register each read leaf they implement in l3Cases: the
// arguments it needs and one template per GET path it calls. The templates
// put the corpus secret shapes (see internal/redact/testdata/corpus) in the
// fields the leaf prints and under secret keys next to them. A visible read
// leaf without a case fails TestL3EveryReadLeafHasACase.

// l3Case drives one read leaf.
type l3Case struct {
	// routes maps a regexp on the request path to the template served.
	routes map[string]string
	args   []string
}

var l3Cases = map[string]l3Case{
	"ai version": {routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules$`: `[
			{"id": "apim", "version": "{{bearer}}", "clientSecret": "{{secret}}"},
			{"id": "aim", "version": "{{jwt}}", "credentials": {"apiKey": "{{secret}}"}},
			{"id": "authz", "version": "{{sk}}"},
			{"id": "edge", "version": "{{pem}}"},
			{"id": "m-userinfo", "version": "{{userinfo-url}}"},
			{"id": "m-query", "version": "{{query-key-url}}"},
			{"id": "m-ghp", "version": "{{ghp}}"},
			{"id": "m-aws", "version": "{{aws}}"},
			{"id": "{{sk}}", "version": "1.0.0", "token": "{{secret}}"}
		]`,
		`^/management/organizations/[^/]+/environments/[^/]+/instances\?.*$`: `{"content":[{"id":"gw1","hostname":"{{aws}}",` +
			`"version":"{{jwt}}","state":"STARTED","systemProperties":{"password":"{{secret}}"}}],"totalElements":1}`,
	}},
}

var l3Formats = []string{"table", "json", "yaml", "id"}

// visibleReadLeaves returns the RelPath of every non-hidden leaf whose max
// tier is read.
func visibleReadLeaves(t *testing.T) []string {
	t.Helper()

	rw, _ := trees()

	var out []string

	for _, leaf := range cmdmeta.Leaves(rw) {
		if cmdmeta.MaxTierOf(leaf) == cmdmeta.TierRead && !cmdmeta.Describe(leaf, true).Hidden {
			out = append(out, cmdmeta.RelPath(leaf))
		}
	}

	sort.Strings(out)

	return out
}

func TestL3EveryReadLeafHasACase(t *testing.T) {
	leaves := visibleReadLeaves(t)
	if len(leaves) == 0 {
		t.Fatal("no visible read leaf found: the walk is broken")
	}

	for _, path := range leaves {
		if _, ok := l3Cases[path]; !ok {
			t.Errorf("read leaf %q has no L3 canary case: register it in l3Cases", path)
		}
	}
}

func TestL3CanariesNeverReachTheStreams(t *testing.T) {
	for _, path := range visibleReadLeaves(t) {
		c, ok := l3Cases[path]
		if !ok {
			continue // reported by TestL3EveryReadLeafHasACase
		}

		for _, format := range l3Formats {
			t.Run(path+"/"+format, func(t *testing.T) {
				t.Cleanup(aicmd.ResetSecrets)

				out, served, unmatched, err := runL3(t, path, c, format)

				if len(unmatched) > 0 {
					t.Fatalf("GET with no template: %v", unmatched)
				}

				// A leaf may refuse a format it cannot print (ai version
				// -o id) with a usage error before any call.
				refused := err != nil && clierr.Classify(err).Code == clierr.CodeUsage
				if len(served.Values()) == 0 && !refused {
					t.Fatal("the leaf made no call that served a canary: the case proves nothing")
				}

				if leaked := served.FindIn(out); len(leaked) > 0 {
					t.Fatalf("%d canaries reached stdout/stderr:\n%s", len(leaked), out)
				}
			})
		}
	}
}

// runL3 runs one leaf in one format and returns stdout+stderr, the canaries
// served, the paths that matched no template and the command error.
func runL3(t *testing.T, path string, c l3Case, format string) (string, *redact.Canaries, []string, error) {
	t.Helper()

	return runL3Mode(t, path, c, format, false)
}

// runL3Mode is runL3 in gctl (ro false) or gctl-ro (ro true: the RO tree and
// the read-only guard around the client).
func runL3Mode(t *testing.T, path string, c l3Case, format string, ro bool) (string, *redact.Canaries, []string, error) {
	t.Helper()

	canaries := redact.NewCanaries()

	var unmatched []string

	get := func(p string) ([]byte, error) {
		for pattern, tmpl := range c.routes {
			if regexp.MustCompile(pattern).MatchString(p) {
				return canaries.Expand([]byte(tmpl))
			}
		}

		unmatched = append(unmatched, p)

		return nil, client.MapHTTPError(404, nil)
	}

	// POST reads (searches, analytics queries, explorer reads) are served
	// from the same templates.
	post := func(p string, _ any) ([]byte, error) { return get(p) }

	f := newFactory(client.NewRecordingClient(&client.FakeClient{GetFunc: get, PostFunc: post}), ro)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	f.IOStreams.Out, f.IOStreams.Err = stdout, stderr

	args := append(strings.Fields(strings.TrimPrefix(path, "ai ")), c.args...)
	err := runLeaf(t, f, ro, append(args, "-o", format)...)

	return stdout.String() + stderr.String(), canaries, unmatched, err
}
