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

package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
)

// writeRecorder answers every GET with a small object and records every
// other request.
func writeRecorder(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()

	var (
		mu     sync.Mutex
		writes []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mu.Lock()
			writes = append(writes, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}

		_, _ = w.Write([]byte(`{"id":"x-1","name":"x"}`))
	}))
	t.Cleanup(srv.Close)

	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()

		return append([]string{}, writes...)
	}
}

// An apim write that has no plan of its own takes --dry-run: nothing is
// sent, the held-back request is printed in the plan shape with the command
// that sends it, and the run exits 0. Without --dry-run the same command
// sends the write.
func TestInterceptedDryRunSendsNoWrite(t *testing.T) {
	args := []string{"apim", "api-key", "revoke", "k-1", "--api", "11111111-2222-3333-4444-555555555555", "--subscription", "s-1", "-o", "json"}

	srv, writes := writeRecorder(t)
	isolate(t)
	t.Setenv("GCTL_APIM_URL", srv.URL)
	t.Setenv("GCTL_APIM_TOKEN", "synthetic-dry-run-token")

	r := runArgs(t, false, append(append([]string{}, args...), "--dry-run")...)
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %s", r.code, r.stderr)
	}

	if w := writes(); len(w) != 0 {
		t.Fatalf("dry run sent %v", w)
	}

	var plan struct {
		Kind   string `json:"kind"`
		Tier   string `json:"tier"`
		Next   string `json:"next"`
		DryRun bool   `json:"dryRun"`
		Items  []struct {
			Method string `json:"method"`
			Path   string `json:"path"`
		} `json:"items"`
	}

	if err := json.Unmarshal([]byte(r.stdout), &plan); err != nil {
		t.Fatalf("stdout is not a plan: %v\n%s", err, r.stdout)
	}

	if plan.Kind != "Plan" || !plan.DryRun || len(plan.Items) != 1 || plan.Items[0].Method != http.MethodPost ||
		!strings.Contains(plan.Items[0].Path, "k-1") {
		t.Fatalf("plan = %+v", plan)
	}

	if strings.Contains(plan.Next, "--dry-run") || !strings.HasPrefix(plan.Next, "gctl apim api-key revoke k-1 ") {
		t.Fatalf("next = %q", plan.Next)
	}

	r = runArgs(t, false, args...)
	if r.code != 0 || len(writes()) != 1 {
		t.Fatalf("control run: exit %d, writes %v, stderr %s", r.code, writes(), r.stderr)
	}
}

// am writes take it too, and the plan replaces whatever the command printed.
func TestInterceptedDryRunAM(t *testing.T) {
	srv, writes := writeRecorder(t)
	isolate(t)
	t.Setenv("GCTL_AM_URL", srv.URL)
	t.Setenv("GCTL_AM_TOKEN", "synthetic-dry-run-token")

	r := runArgs(t, false, "am", "group", "delete", "g-1", "--domain", "d-1", "--dry-run", "-o", "json")
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %s", r.code, r.stderr)
	}

	if w := writes(); len(w) != 0 {
		t.Fatalf("dry run sent %v", w)
	}

	if !strings.Contains(r.stdout, `"method": "DELETE"`) || !strings.Contains(r.stdout, "g-1") {
		t.Fatalf("stdout = %s", r.stdout)
	}
}

// Every apim and am write lists dryRun "intercept" or its own mode; reads,
// the excluded commands and gctl-ro have no intercepted --dry-run.
func TestInterceptedDryRunCoverage(t *testing.T) {
	root, _ := newRootCmd("test")
	addInterceptDryRun(root) // a second pass adds nothing

	n := 0

	for _, c := range cmdmeta.Leaves(root) {
		path := cmdmeta.RelPath(c)
		mode := c.Annotations["gctl.io/dry-run"]

		if noIntercept[path] && mode == "intercept" {
			t.Errorf("%s is excluded but intercepted", path)
		}

		if mode == "intercept" {
			n++

			if c.Flags().Lookup("dry-run") == nil {
				t.Errorf("%s: intercept without the flag", path)
			}
		}
	}

	if n < 150 {
		t.Fatalf("only %d intercepted leaves", n)
	}

	ro, _ := newRootCmdRO("test")
	for _, c := range cmdmeta.Leaves(ro) {
		if c.Annotations["gctl.io/dry-run"] == "intercept" {
			t.Errorf("gctl-ro %s is intercepted", cmdmeta.RelPath(c))
		}
	}
}
