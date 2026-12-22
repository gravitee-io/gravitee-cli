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
	"os"
	"strings"
	"testing"
)

// TestMain runs the package as a person's shell would: the help tests do
// not depend on the agent the tests happen to run under.
func TestMain(m *testing.M) {
	_ = os.Unsetenv("CLAUDECODE")
	_ = os.Unsetenv(EnvHelp)

	os.Exit(m.Run())
}

// An agent gets the short help: the summary, the write contract, the
// command's own flags and two examples, at most half the full text; help
// --full and GCTL_HELP=full give the full text back, and a person's help is
// unchanged.
func TestAgentHelpIsShort(t *testing.T) {
	isolate(t)

	args := []string{"ai", "mcp-proxy", "create", "--help"}
	full := runArgs(t, false, args...)

	t.Setenv("CLAUDECODE", "1")

	short := runArgs(t, false, args...)
	if short.code != 0 || len(short.stdout)*2 > len(full.stdout) {
		t.Fatalf("short help is %d bytes, full %d (exit %d)", len(short.stdout), len(full.stdout), short.code)
	}

	for _, want := range []string{"Usage: gctl ai mcp-proxy create", "--confirm <token>", "--server-url", "Full help: gctl help --full ai mcp-proxy create"} {
		if !strings.Contains(short.stdout, want) {
			t.Errorf("short help lacks %q:\n%s", want, short.stdout)
		}
	}

	if strings.Contains(short.stdout, "Global Flags:") {
		t.Errorf("short help describes the global flags")
	}

	if again := runArgs(t, false, "help", "--full", "ai", "mcp-proxy", "create"); again.stdout != full.stdout {
		t.Errorf("help --full differs from the full help")
	}

	t.Setenv(EnvHelp, "full")

	if again := runArgs(t, false, args...); again.stdout != full.stdout {
		t.Errorf("GCTL_HELP=full differs from the full help")
	}
}

// apim and am keep their own help (the context header) for a person and
// get the short form for an agent, which names the intercepted --dry-run.
func TestAgentHelpAPIMAndGroups(t *testing.T) {
	isolate(t)
	t.Setenv("GCTL_AGENT", "test")

	r := runArgs(t, false, "apim", "api-key", "revoke", "--help")
	if !strings.Contains(r.stdout, "Tier dangerous: --dry-run prints the first request") {
		t.Fatalf("apim short help:\n%s", r.stdout)
	}

	r = runArgs(t, true, "ai", "mcp-proxy", "--help")
	if !strings.Contains(r.stdout, "Commands:") || !strings.Contains(r.stdout, "list [read]") {
		t.Fatalf("group short help:\n%s", r.stdout)
	}
}

// Keywords find a command by what it does, best match first.
func TestCommandsKeywordSearch(t *testing.T) {
	isolate(t)

	for q, want := range map[string]string{
		"rate limit mcp":          "ai mcp-proxy set",
		"api key revoke":          "apim api-key revoke",
		"subscription key reveal": "ai subscription key reveal",
	} {
		r := runArgs(t, false, append([]string{"commands", "--brief", "--json"}, strings.Fields(q)...)...)
		if r.code != 0 || !strings.HasPrefix(strings.TrimSpace(r.stdout), "[\n  {\n    \"args\"") {
			t.Fatalf("%q: exit %d\n%s", q, r.code, r.stdout)
		}

		if !strings.Contains(strings.SplitN(r.stdout, "}", 2)[0], `"path": "`+want+`"`) {
			t.Errorf("%q: first match is not %s:\n%s", q, want, r.stdout)
		}
	}
}
