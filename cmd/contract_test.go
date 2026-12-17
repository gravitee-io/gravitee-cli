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
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// isolate points HOME at an empty dir and clears every GCTL_* variable, so no
// real context or credential can leak into a test.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())

	for _, k := range []string{"GCTL_APIM_URL", "GCTL_APIM_TOKEN", "GCTL_AM_URL", "GCTL_AM_TOKEN", "GCTL_ORG", "GCTL_ENV", "GCTL_OUTPUT", "GCTL_PROTECTED", "GCTL_AGENT"} {
		t.Setenv(k, "")
	}
}

type result struct {
	stdout string
	stderr string
	code   int
}

func runArgs(t *testing.T, ro bool, args ...string) result {
	t.Helper()

	var stdout, stderr bytes.Buffer

	cmd, f := newRootCmd("test")
	if ro {
		cmd, f = newRootCmdRO("test")
	}

	f.IOStreams = factory.IOStreams{Out: &stdout, Err: &stderr, In: &bytes.Buffer{}}
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)

	code := run(cmd, f, args)

	return result{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

func TestUnknownSubcommandExitsUsageAtEveryDepth(t *testing.T) {
	isolate(t)

	paths := [][]string{
		{"ai", "frob"},
		{"ai", "authz", "frob"},
		{"ai", "authz", "policy", "frob"},
		{"ai", "mcp-proxy", "frob"},
		{"ai", "mcp-proxy", "fga", "frob"},
		{"ai", "catalog", "item", "frob"},
		{"ai", "edge", "config", "frob"},
	}

	for _, p := range paths {
		for _, ro := range []bool{false, true} {
			t.Run(strings.Join(p, "_"), func(t *testing.T) {
				r := runArgs(t, ro, p...)
				if r.code != 2 {
					t.Fatalf("%v (ro=%v) exit = %d, want 2; stderr=%s", p, ro, r.code, r.stderr)
				}

				if r.stdout != "" {
					t.Errorf("stdout must be empty on error, got %q", r.stdout)
				}
			})
		}
	}
}

func TestUnknownFlagInAIIsUsage(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "ai", "mcp-proxy", "list", "--frobnicate")
	if r.code != 2 {
		t.Fatalf("exit = %d, want 2; stderr=%s", r.code, r.stderr)
	}
}

func TestGroupWithoutArgsPrintsHelp(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "ai")
	if r.code != 0 || !strings.Contains(r.stdout, "mcp-proxy") {
		t.Fatalf("gctl ai: exit=%d stdout=%q", r.code, r.stdout)
	}
}

// TestHouseBehaviourUnchanged pins that apim/am keep the upstream behaviour:
// an unknown apim subcommand still prints help and exits 0 (D5, audit A1).
func TestHouseBehaviourUnchanged(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "apim", "bogus")
	if r.code != 0 {
		t.Fatalf("gctl apim bogus exit = %d, want 0 (house behaviour)", r.code)
	}

	r = runArgs(t, false, "frob")
	if r.code != 1 || !strings.HasPrefix(r.stderr, "Error: ") {
		t.Fatalf("gctl frob: exit=%d stderr=%q, want house 'Error:' and 1", r.code, r.stderr)
	}
}

func TestLeafWithoutContextExitsAuth(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "ai", "version", "--output", "json")
	if r.code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s", r.code, r.stderr)
	}

	var env map[string]map[string]any
	if err := json.Unmarshal([]byte(r.stderr), &env); err != nil {
		t.Fatalf("stderr is not a JSON envelope: %v\n%s", err, r.stderr)
	}

	if env["error"]["code"] != "AUTH" {
		t.Fatalf("code = %v, want AUTH", env["error"]["code"])
	}
}

func TestStubLeafIsUnsupported(t *testing.T) {
	isolate(t)
	t.Setenv("GCTL_APIM_URL", "http://localhost:1")
	t.Setenv("GCTL_APIM_TOKEN", "tok")

	// Any leaf that is still a stub will do; area work packages replace
	// stubs over time, so the leaf is found, not named.
	root := NewRootCmd("test")
	ai, _, _ := root.Find([]string{"ai"})

	var stub []string

	for _, leaf := range cmdmeta.Leaves(ai) {
		if cmdmeta.IsStub(leaf) {
			stub = strings.Fields(leaf.CommandPath())[1:]

			break
		}
	}

	if stub == nil {
		t.Skip("no stub leaf is left in the ai tree")
	}

	r := runArgs(t, false, stub...)
	if r.code != 8 {
		t.Fatalf("exit = %d, want 8; stderr=%s", r.code, r.stderr)
	}
}

func TestScanOutputArg(t *testing.T) {
	tests := map[string][]string{
		"json":  {"ai", "-o", "json"},
		"yaml":  {"--output=yaml"},
		"id":    {"-oid"},
		"table": {"-o", "json", "--output", "table"},
		"":      {"--", "-o", "json"},
	}

	for want, args := range tests {
		if got := scanOutputArg(args); got != want {
			t.Errorf("scanOutputArg(%v) = %q, want %q", args, got, want)
		}
	}
}

// TestTargetIntegrityThroughRoot is acceptance 5 (SEC-07) end to end.
func TestTargetIntegrityThroughRoot(t *testing.T) {
	isolate(t)
	t.Setenv("GCTL_APIM_URL", "http://localhost:1")
	t.Setenv("GCTL_APIM_TOKEN", "tok")

	if r := runArgs(t, false, "ai", "version", "--context", "dev"); r.code != 2 {
		t.Fatalf("--context with env creds: exit = %d, want 2; %s", r.code, r.stderr)
	}

	t.Setenv("GCTL_ORG", "A")

	if r := runArgs(t, false, "ai", "version", "--org", "B"); r.code != 2 {
		t.Fatalf("conflicting --org: exit = %d, want 2", r.code)
	}

	// Equal values pass the target check; the leaf then calls the
	// unreachable server and answers 9 (transient), never 2.
	if r := runArgs(t, false, "ai", "capabilities", "--org", "A"); r.code != 9 {
		t.Fatalf("equal --org: exit = %d, want 9 (unreachable server); %s", r.code, r.stderr)
	}
}

func TestPlainHTTPToRemoteHostIsUsage(t *testing.T) {
	isolate(t)
	t.Setenv("GCTL_APIM_URL", "http://apim.example.com")
	t.Setenv("GCTL_APIM_TOKEN", "tok")

	if r := runArgs(t, false, "ai", "capabilities"); r.code != 2 {
		t.Fatalf("exit = %d, want 2; %s", r.code, r.stderr)
	}
}

// TestOutputPrecedence: -o beats GCTL_OUTPUT, which beats the table default.
func TestOutputPrecedence(t *testing.T) {
	isolate(t)
	t.Setenv("GCTL_OUTPUT", "json")

	r := runArgs(t, false, "ai", "capabilities")
	if !strings.HasPrefix(strings.TrimSpace(r.stderr), "{") {
		t.Fatalf("GCTL_OUTPUT=json did not give a JSON envelope: %q", r.stderr)
	}

	r = runArgs(t, false, "ai", "capabilities", "-o", "table")
	if !strings.HasPrefix(r.stderr, "Error: ") {
		t.Fatalf("-o table did not beat GCTL_OUTPUT: %q", r.stderr)
	}

	r = runArgs(t, false, "ai", "capabilities", "-o", "xml")
	if r.code != 2 {
		t.Fatalf("-o xml exit = %d, want 2", r.code)
	}
}
