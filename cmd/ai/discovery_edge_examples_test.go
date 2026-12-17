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
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// w1EdgeLeaves are the edge leaves whose examples run against the fake
// (config get|apply and api create have their own tests).
var w1EdgeLeaves = []string{
	"ai edge config validate", "ai edge daemon get", "ai edge daemon-auth get", "ai edge agent-template list",
	"ai edge api get", "ai edge api list", "ai edge api subscriptions", "ai edge platform-urls",
	"ai edge daemon-auth set-methods", "ai edge daemon-auth cert enrol", "ai edge daemon-auth cert inspect",
	"ai edge daemon-auth cert remove",
}

// TestDiscoveryEdgeExamplesRunAgainstTheFake runs every example of the edge leaves
// above against gammafake over HTTP, with the stateful daemon-authentication
// of the edge 3.0.1 rules. daemon.crt is a fresh clientAuth leaf, edge.json
// a whole configuration, <apiId>/<planId> the fake's edge API and plan,
// <certificateId> the id of a certificate enrolled first; set-methods runs
// after a certificate is enrolled and mTLS is on (the module refuses keyless
// off otherwise). A --confirm <token> example first runs its own --dry-run.
// Every example exits 0; a dry run or a read sends only its validate POST, a
// confirmed write exactly its one PUT/DELETE, and the read-back holds it.
func TestDiscoveryEdgeExamplesRunAgainstTheFake(t *testing.T) {
	rw, _ := trees()
	dir := t.TempDir()
	files := map[string]string{
		"daemon.crt": gammafake.FleetCertificatePEM(t, "dr-daemon", false),
		"edge.json": `{"gatewayUrl":"https://gw.example.com","reactorUrl":"https://r.example.com",` +
			`"proxy":{"apps":[],"dnsDomains":[],"routes":[]},"shadowAi":{"domains":[],"reportInterval":"PT1M"}}`,
	}

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	seen := map[string]int{}

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !slices.Contains(w1EdgeLeaves, path) {
			continue
		}

		for _, ex := range w1ExampleLines(leaf.Example) {
			seen[path]++

			t.Run(ex, func(t *testing.T) {
				fake := gammafake.New(t)
				mk := func() (*factory.Factory, *bytes.Buffer) {
					f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
					out, _ := f.IOStreams.Out.(*bytes.Buffer)

					return f, out
				}

				certID := w1EdgeSeed(t, mk, path, filepath.Join(dir, "daemon.crt"))
				seeded := len(fake.MutatingRequests())

				args := w1EdgeArgs(ex, dir, certID)
				if i := slices.Index(args, "--confirm"); i >= 0 {
					args[i+1] = w1PlatformConfirmToken(t, mk, slices.Concat(args[:i], args[i+2:]))
				}

				before := len(fake.MutatingRequests())
				f, out := mk()

				if err := runLeaf(t, f, false, args...); err != nil {
					t.Fatalf("example exit %d: %v", clierr.Classify(err).ExitCode(), err)
				}

				if out.Len() == 0 {
					t.Fatal("no output")
				}

				w1AssertEdgeMutations(t, path, args, fake.MutatingRequests()[before:])

				if seeded > 0 && path == "ai edge daemon-auth set-methods" && !slices.Contains(args, "--dry-run") {
					g, gout := mk()
					if err := runLeaf(t, g, false, "edge", "daemon-auth", "get", "-o", "json"); err != nil {
						t.Fatal(err)
					}

					var doc struct {
						Methods map[string]bool `json:"methods"`
					}

					if json.Unmarshal(gout.Bytes(), &doc) != nil || doc.Methods["keyless"] || !doc.Methods["mtls"] {
						t.Fatalf("after set-methods: %s", gout.String())
					}
				}
			})
		}
	}

	if len(seen) != len(w1EdgeLeaves) {
		t.Fatalf("ran the examples of %d leaves (%v), want %d", len(seen), seen, len(w1EdgeLeaves))
	}
}

// w1EdgeSeed prepares the fake for a leaf through the CLI itself: cert
// remove needs an enrolled certificate (its id is returned), set-methods
// one plus mTLS on.
func w1EdgeSeed(t *testing.T, mk func() (*factory.Factory, *bytes.Buffer), path, crt string) string {
	t.Helper()

	if path != "ai edge daemon-auth cert remove" && path != "ai edge daemon-auth set-methods" {
		return ""
	}

	confirmed := func(args ...string) map[string]any {
		tok := w1PlatformConfirmToken(t, mk, args)

		f, out := mk()
		if err := runLeaf(t, f, false, append(args, "--confirm", tok, "-o", "json")...); err != nil {
			t.Fatalf("seed %v: %v", args, err)
		}

		var res map[string]any
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("seed %v: %v: %q", args, err, out.String())
		}

		return res
	}

	res := confirmed("edge", "daemon-auth", "cert", "enrol", "-f", crt)
	id, _ := res["certificateId"].(string)

	if res["status"] != "enrolled" || id == "" {
		t.Fatalf("seed enrol: %v", res)
	}

	if path == "ai edge daemon-auth set-methods" {
		confirmed("edge", "daemon-auth", "set-methods", "--mtls", "on")
	}

	return id
}

func w1EdgeArgs(ex, dir, certID string) []string {
	r := strings.NewReplacer("<apiId>", "edge-api-1", "<planId>", "edge-plan-1", "<certificateId>", certID,
		"daemon.crt", filepath.Join(dir, "daemon.crt"), "edge.json", filepath.Join(dir, "edge.json"))

	return strings.Fields(r.Replace(strings.TrimPrefix(ex, "gctl ai ")))
}

func w1AssertEdgeMutations(t *testing.T, path string, args []string, muts []gammafake.Request) {
	t.Helper()

	var want []string

	switch path {
	case "ai edge daemon-auth cert inspect":
		want = []string{"POST /certificate/_validate"}
	case "ai edge daemon-auth cert enrol":
		want = []string{"POST /certificate/_validate", "PUT /certificate"}
	case "ai edge daemon-auth set-methods":
		want = []string{"PUT /methods"}
	case "ai edge daemon-auth cert remove":
		want = []string{"DELETE /certificate/"}
	case "ai edge config validate":
		want = []string{"POST /configuration/_validate"}
	}

	if slices.Contains(args, "--dry-run") {
		want = slices.DeleteFunc(want, func(w string) bool { return !strings.Contains(w, "_validate") })
	}

	if path == "ai edge config validate" && !slices.Contains(args, "-f") {
		want = nil // without -f it reads the deployed validation
	}

	if len(muts) != len(want) {
		t.Fatalf("mutating %v, want %v", muts, want)
	}

	for i, w := range want {
		method, part, _ := strings.Cut(w, " ")
		if muts[i].Method != method || !strings.Contains(muts[i].Path, part) {
			t.Fatalf("mutating %v, want %v", muts, want)
		}
	}
}

// An enrol re-run of the same certificate against the stateful fake is
// "unchanged" and sends nothing (the module would answer 400
// edge.fleetCertificate.alreadyUsed to the _validate and the PUT).
func TestDiscoveryEdgeCertEnrolRerunAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	mk := func() (*factory.Factory, *bytes.Buffer) {
		f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
		out, _ := f.IOStreams.Out.(*bytes.Buffer)

		return f, out
	}

	crt := filepath.Join(t.TempDir(), "daemon.crt")
	if err := os.WriteFile(crt, []byte(gammafake.FleetCertificatePEM(t, "dr-daemon", false)), 0o600); err != nil {
		t.Fatal(err)
	}

	id := w1EdgeSeed(t, mk, "ai edge daemon-auth cert remove", crt)
	before := len(fake.MutatingRequests())

	f, out := mk()
	if err := runLeaf(t, f, false, "edge", "daemon-auth", "cert", "enrol", "-f", crt, "-o", "json"); err != nil {
		t.Fatalf("re-run: %v", err)
	}

	var res map[string]any
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["status"] != "unchanged" || res["certificateId"] != id {
		t.Fatalf("re-run result %s", out.String())
	}

	if muts := fake.MutatingRequests()[before:]; len(muts) != 0 {
		t.Fatalf("re-run sent %v", muts)
	}
}
