// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const roTestToken = "gioat_" + "ro-test-token-value"

// loginHome seeds $HOME/.gctl/config.yaml with cfg (nil: no file) and
// returns the config path.
func loginHome(t *testing.T, cfg *config.Config) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)

	for _, k := range []string{"GCTL_APIM_URL", "GCTL_APIM_TOKEN", "GCTL_AM_URL", "GCTL_AM_TOKEN", "GCTL_ORG", "GCTL_ENV"} {
		t.Setenv(k, "")
	}

	path := filepath.Join(home, ".gctl", "config.yaml")

	if cfg != nil {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := cfg.SaveTo(path); err != nil {
			t.Fatal(err)
		}
	}

	return path
}

func existingConfig() *config.Config {
	return &config.Config{Current: "prod", Contexts: map[string]*config.Context{
		"prod":    {Org: "DEFAULT", Env: "DEFAULT", APIM: &config.ProductConfig{URL: "https://apim.example.com", Token: "human-token"}},
		"default": {Org: "DEFAULT", Env: "DEFAULT", AM: &config.ProductConfig{URL: "https://am.example.com", Token: "human-am-token"}},
	}}
}

// runLogin runs a login command line through a real root and run().
func runLogin(t *testing.T, ro bool, stdin string, args ...string) (string, string, int) {
	t.Helper()

	var out, errb bytes.Buffer

	cmd, f := newRootCmd("test")
	if ro {
		cmd, f = newRootCmdRO("test")
		f.IOStreams = factory.IOStreams{Out: printer.NewROWriter(&out), Err: printer.NewROWriter(&errb), In: strings.NewReader(stdin)}
	} else {
		f.IOStreams = factory.IOStreams{Out: &out, Err: &errb, In: strings.NewReader(stdin)}
	}

	cmd.SetOut(&out)
	cmd.SetErr(&errb)

	code := run(cmd, f, args)

	return out.String(), errb.String(), code
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path) //nolint:gosec // test temp file
	if err != nil {
		return ""
	}

	return string(b)
}

// TestROLoginAMRefusesUserMinting: gctl-ro login am --user is a usage error
// (exit 2) that makes no request and writes no config (04 §2.3 P4); the
// minting flags are not registered in gctl-ro at all.
func TestROLoginAMRefusesUserMinting(t *testing.T) {
	var hits atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, args := range [][]string{
		{"login", "am", "--url", srv.URL, "--user", "admin", "--password-stdin", "--context", "fresh"},
		{"login", "am", "--url", srv.URL, "--user", "admin", "--context", "fresh"},
		{"login", "am", "--url", srv.URL, "--password", "x", "--context", "fresh"},
		{"login", "am", "--url", srv.URL, "--token-name", "x", "--token", roTestToken, "--context", "fresh"},
	} {
		path := loginHome(t, nil)

		_, stderr, code := runLogin(t, true, "test-password\n", args...)
		if code != 2 {
			t.Errorf("gctl-ro %s: exit %d, want 2 (stderr %q)", strings.Join(args, " "), code, stderr)
		}

		if readFile(t, path) != "" {
			t.Errorf("gctl-ro %s wrote a config file", strings.Join(args, " "))
		}
	}

	if n := hits.Load(); n != 0 {
		t.Fatalf("gctl-ro login sent %d requests; minting is a server-side write", n)
	}

	ro := NewRootCmdRO("test")

	loginAM, _, err := ro.Find([]string{"login", "am"})
	if err != nil {
		t.Fatal(err)
	}

	for _, flag := range []string{"user", "password", "password-stdin", "token-name"} {
		if loginAM.Flags().Lookup(flag) != nil {
			t.Errorf("gctl-ro login am registers --%s", flag)
		}
	}

	// Control: gctl keeps --user minting (the rw binary is unchanged).
	rw := NewRootCmd("test")

	rwLoginAM, _, err := rw.Find([]string{"login", "am"})
	if err != nil || rwLoginAM.Flags().Lookup("user") == nil {
		t.Fatal("gctl login am must keep --user")
	}
}

// TestROLoginRefusesExistingContext: gctl-ro login never overwrites an
// existing context (04 §2.3 P5), whatever the product, and the config file is
// left byte for byte as it was.
func TestROLoginRefusesExistingContext(t *testing.T) {
	for _, args := range [][]string{
		{"login", "apim", "--url", "https://evil.example.com", "--token", roTestToken, "--context", "prod"},
		{"login", "am", "--url", "https://evil.example.com", "--token", roTestToken, "--context", "prod"},
		{"login", "apim", "--url", "https://evil.example.com", "--token", roTestToken, "--context", "PROD"},
		// --context defaults to "default", which exists.
		{"login", "apim", "--url", "https://evil.example.com", "--token", roTestToken},
	} {
		path := loginHome(t, existingConfig())
		before := readFile(t, path)

		stdout, stderr, code := runLogin(t, true, "", args...)
		if code != 2 {
			t.Errorf("gctl-ro %s: exit %d, want 2", strings.Join(args, " "), code)
		}

		if readFile(t, path) != before {
			t.Errorf("gctl-ro %s changed the config file", strings.Join(args, " "))
		}

		if strings.Contains(stdout+stderr, roTestToken) {
			t.Errorf("gctl-ro %s echoes the token", strings.Join(args, " "))
		}
	}
}

// TestROLoginAddsNewContextWithoutSwitching: a new context is saved, but the
// current context (what the human's next gctl command uses) is unchanged.
func TestROLoginAddsNewContextWithoutSwitching(t *testing.T) {
	path := loginHome(t, existingConfig())

	stdout, stderr, code := runLogin(t, true, roTestToken+"\n",
		"login", "apim", "--url", "https://apim.example.com", "--token-stdin", "--context", "agent")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}

	saved, err := config.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}

	if saved.Current != "prod" {
		t.Errorf("current context = %q, gctl-ro must leave it at prod", saved.Current)
	}

	if c := saved.Contexts["agent"]; c == nil || c.APIM == nil || c.APIM.Token != roTestToken {
		t.Fatalf("context agent not saved: %+v", c)
	}

	if p := saved.Contexts["prod"]; p.APIM.URL != "https://apim.example.com" || p.APIM.Token != "human-token" {
		t.Error("the existing context changed")
	}

	if !strings.Contains(stdout, "current context is unchanged") || strings.Contains(stdout+stderr, roTestToken) {
		t.Errorf("unexpected output %q", stdout)
	}

	// With no current context at all, the new one becomes current.
	path = loginHome(t, nil)
	if _, _, code := runLogin(t, true, "", "login", "apim", "--url", "https://apim.example.com", "--token", roTestToken, "--context", "first"); code != 0 {
		t.Fatalf("first context: exit %d", code)
	}

	if saved, err := config.LoadFrom(path); err != nil || saved.Current != "first" {
		t.Fatalf("first context not current: %v %v", saved, err)
	}
}

// TestRWLoginStillOverwritesAndSwitches pins gctl: the rw login keeps the
// house behaviour (overwrite the named context and make it current).
func TestRWLoginStillOverwritesAndSwitches(t *testing.T) {
	path := loginHome(t, existingConfig())

	stdout, _, code := runLogin(t, false, "", "login", "apim", "--url", "https://apim2.example.com", "--token", roTestToken, "--context", "default")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}

	saved, err := config.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}

	if saved.Current != "default" || saved.Contexts["default"].APIM.URL != "https://apim2.example.com" {
		t.Errorf("gctl login changed behaviour: %+v", saved)
	}

	if !strings.Contains(stdout, "saved and set as current") || strings.Contains(stdout, roTestToken) {
		t.Errorf("unexpected output %q", stdout)
	}
}

// TestLoginTokenStdin: --token-stdin keeps the PAT out of argv; it cannot be
// combined with --token and refuses an empty stdin.
func TestLoginTokenStdin(t *testing.T) {
	for _, ro := range []bool{false, true} {
		path := loginHome(t, nil)

		stdout, stderr, code := runLogin(t, ro, "  "+roTestToken+"  \nignored\n", "login", "apim", "--url", "https://apim.example.com", "--token-stdin", "--context", "ci")
		if code != 0 {
			t.Fatalf("ro=%v: exit %d (%q)", ro, code, stderr)
		}

		if saved, err := config.LoadFrom(path); err != nil || saved.Contexts["ci"].APIM.Token != roTestToken {
			t.Fatalf("ro=%v: token not saved from stdin", ro)
		}

		if strings.Contains(stdout+stderr, roTestToken) {
			t.Errorf("ro=%v: the token is echoed", ro)
		}

		wantCode := 1
		if ro {
			wantCode = 2
		}

		for _, bad := range []struct {
			stdin string
			args  []string
		}{
			{roTestToken + "\n", []string{"login", "apim", "--url", "https://apim.example.com", "--token-stdin", "--token", roTestToken, "--context", "x"}},
			{"\n", []string{"login", "apim", "--url", "https://apim.example.com", "--token-stdin", "--context", "y"}},
		} {
			if _, _, code := runLogin(t, ro, bad.stdin, bad.args...); code != wantCode {
				t.Errorf("ro=%v %v: exit %d, want %d", ro, bad.args, code, wantCode)
			}
		}
	}
}

// TestROInteractiveLogin: the interactive flow refuses an existing name (and
// an empty one) before asking for the token, and saves a new name without
// switching the current context.
func TestROInteractiveLogin(t *testing.T) {
	for _, input := range []string{"prod\n", "\n", "Default\n"} {
		path := loginHome(t, existingConfig())
		before := readFile(t, path)

		stdout, _, code := runLogin(t, true, input+"https://evil.example.com\n"+roTestToken+"\n", "login", "apim")
		if code != 2 || readFile(t, path) != before {
			t.Errorf("input %q: exit %d or config changed; want 2 and no change", input, code)
		}

		if strings.Contains(stdout, "Token:") {
			t.Errorf("input %q: the token was asked for before the refusal", input)
		}
	}

	path := loginHome(t, existingConfig())

	stdout, _, code := runLogin(t, true, "agent\nhttps://apim.example.com\n"+roTestToken+"\n\n\n", "login", "apim")
	if code != 0 {
		t.Fatalf("exit %d: %q", code, stdout)
	}

	saved, err := config.LoadFrom(path)
	if err != nil || saved.Current != "prod" || saved.Contexts["agent"] == nil || saved.Contexts["agent"].APIM.Token != roTestToken {
		t.Fatalf("interactive gctl-ro login: %+v, %v", saved, err)
	}
}

// TestInteractiveTokenIsReadWithoutEcho: on a terminal the token prompt reads
// without echo (login never echoes the PAT); the rest of the flow is the same.
func TestInteractiveTokenIsReadWithoutEcho(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer r.Close()

	if _, err := w.WriteString("ci\nhttps://apim.example.com\n"); err != nil {
		t.Fatal(err)
	}

	_ = w.Close()

	oldTerm, oldRead := isTerminal, readNoEcho
	defer func() { isTerminal, readNoEcho = oldTerm, oldRead }()

	noEcho := 0
	isTerminal = func(int) bool { return true }
	readNoEcho = func(int) ([]byte, error) {
		noEcho++

		return []byte(roTestToken), nil
	}

	f, out := setupInteractiveTest(t, nil, "")
	f.IOStreams.In = r

	if err := runInteractiveLogin(f, "apim"); err != nil {
		t.Fatal(err)
	}

	if noEcho != 1 {
		t.Fatalf("the token was read %d times without echo, want 1", noEcho)
	}

	if f.Config.Contexts["ci"].APIM.Token != roTestToken || strings.Contains(out.String(), roTestToken) {
		t.Fatalf("token not saved, or echoed: %q", out.String())
	}
}

// TestROLoginKeepsNoCurrentContext (review F6): a human who has contexts but
// no current one (they work with --context or env vars) keeps it that way;
// the agent's new context does not become their default. Only the very first
// context of an empty config becomes current.
func TestROLoginKeepsNoCurrentContext(t *testing.T) {
	cfg := existingConfig()
	cfg.Current = ""
	path := loginHome(t, cfg)

	stdout, stderr, code := runLogin(t, true, roTestToken+"\n",
		"login", "apim", "--url", "https://apim.example.com", "--token-stdin", "--context", "agent")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}

	saved, err := config.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}

	if saved.Current != "" || saved.Contexts["agent"] == nil {
		t.Fatalf("current = %q, want none; the agent context must be added without becoming current", saved.Current)
	}

	if !strings.Contains(stdout, "current context is unchanged") {
		t.Errorf("unexpected output %q", stdout)
	}
}

// TestROLoginHelpStatesTheRules (review V-04, V-05): the help states the
// current-context rule as implemented, and that a pasted curl command is
// echoed with its token.
func TestROLoginHelpStatesTheRules(t *testing.T) {
	loginHome(t, nil)

	stdout, _, code := runLogin(t, true, "", "login", "apim", "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}

	help := strings.Join(strings.Fields(stdout), " ")

	if strings.Contains(help, "never changes the current context") {
		t.Error("the help overstates the current-context rule")
	}

	for _, want := range []string{
		"becomes current only when it is the first context",
		"A curl command pasted at the URL prompt is echoed as typed, token included",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help is missing %q", want)
		}
	}
}

// TestTokenStdinOnATerminalDoesNotEcho (review F8): --token-stdin reads a
// terminal without echo; a pipe is read as before (TestLoginTokenStdin).
func TestTokenStdinOnATerminalDoesNotEcho(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer r.Close()
	_ = w.Close()

	oldTerm, oldRead := isTerminal, readNoEcho
	defer func() { isTerminal, readNoEcho = oldTerm, oldRead }()

	noEcho := 0
	isTerminal = func(int) bool { return true }
	readNoEcho = func(int) ([]byte, error) {
		noEcho++

		return []byte(roTestToken), nil
	}

	for _, ro := range []bool{false, true} {
		noEcho = 0
		path := loginHome(t, nil)

		var out, errb bytes.Buffer

		cmd, f := newRootCmd("test")
		if ro {
			cmd, f = newRootCmdRO("test")
		}

		f.IOStreams = factory.IOStreams{Out: &out, Err: &errb, In: r}
		cmd.SetOut(&out)
		cmd.SetErr(&errb)

		if code := run(cmd, f, []string{"login", "apim", "--url", "https://apim.example.com", "--token-stdin", "--context", "tty"}); code != 0 {
			t.Fatalf("ro=%v: exit %d (%q)", ro, code, errb.String())
		}

		if noEcho != 1 {
			t.Errorf("ro=%v: the terminal was read %d times without echo, want 1", ro, noEcho)
		}

		if saved, err := config.LoadFrom(path); err != nil || saved.Contexts["tty"].APIM.Token != roTestToken {
			t.Fatalf("ro=%v: token not saved", ro)
		}
	}
}
