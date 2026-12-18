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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// runOnFakeWith is runOnFake on a fake prepared by setup.
func runOnFakeWith(t *testing.T, setup func(*gammafake.Server), args ...string) fakeRun {
	t.Helper()

	fake := gammafake.New(t)
	setup(fake)

	f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
	out := &bytes.Buffer{}
	f.IOStreams.Out = out
	err := runLeaf(t, f, false, args...)

	code := 0
	if err != nil {
		code = clierr.Classify(err).ExitCode()
	}

	return fakeRun{code: code, out: out.String(), fake: fake}
}

// A declarative EdgeConfiguration on an environment that has none yet (the
// GET answers 404 "No edge configuration for environment") plans the first
// save: diff and apply --dry-run exit 0 with a dangerous create whose plan
// says the URLs lock, and nothing is written.
func TestDeclarativeEdgeFirstSaveOnTheFake(t *testing.T) {
	file := filepath.Join(t.TempDir(), "edge.yaml")
	if err := os.WriteFile(file, []byte("apiVersion: gctl.gravitee.io/v1alpha1\nkind: EdgeConfiguration\nspec:\n"+
		"  gatewayUrl: https://gw.example.com\n  reactorUrl: https://reactor.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	none := func(s *gammafake.Server) {
		s.Fault(http.MethodGet, "/gamma/organizations/{org}/environments/{env}/modules/edge/configuration",
			gammafake.Fault{Status: http.StatusNotFound, Body: []byte(`{"httpStatus":404,"message":"No edge configuration for environment DEFAULT"}`)})
	}

	for _, args := range [][]string{{"diff", "-f", file, "-o", "json"}, {"apply", "-f", file, "--dry-run", "-o", "json"}} {
		r := runOnFakeWith(t, none, args...)
		if r.code != 0 {
			t.Fatalf("%s: exit %d\n%s", args[0], r.code, r.out)
		}

		var res struct {
			Tier  string `json:"tier"`
			Items []struct {
				Action      string   `json:"action"`
				Tier        string   `json:"tier"`
				TierReasons []string `json:"tierReasons"`
			} `json:"items"`
		}

		if err := json.Unmarshal([]byte(r.out), &res); err != nil || len(res.Items) != 1 {
			t.Fatalf("%s output: %v\n%s", args[0], err, r.out)
		}

		it := res.Items[0]
		if it.Action != "create" || it.Tier != "dangerous" || res.Tier != "dangerous" ||
			!strings.Contains(strings.Join(it.TierReasons, "; "), "first save, and gatewayUrl and reactorUrl lock after it") {
			t.Fatalf("%s item %+v", args[0], it)
		}

		if args[0] == "apply" && (!strings.Contains(r.out, "confirmToken") || !strings.Contains(r.out, "lock after it")) {
			t.Fatalf("apply --dry-run has no plan naming the first save:\n%s", r.out)
		}

		if w := r.fake.MutatingRequests(); len(w) != 0 {
			t.Fatalf("%s wrote %v", args[0], w)
		}
	}

	// Without the confirm token, apply refuses the dangerous first save.
	if r := runOnFakeWith(t, none, "apply", "-f", file, "-o", "json"); r.code != 2 || len(r.fake.MutatingRequests()) != 0 {
		t.Fatalf("unconfirmed apply: exit %d, writes %v", r.code, r.fake.MutatingRequests())
	}
}
