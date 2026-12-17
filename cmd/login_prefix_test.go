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
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/config"
)

// Regression tests for the reverse-proxy path prefix: `gctl login am|apim`
// and GCTL_AM_URL/GCTL_APIM_URL used to drop everything after the host, so a
// control plane served at https://host/am was unreachable.

const prefixToken = "gioat_prefix_synthetic"

func TestLoginKeepsURLPathPrefix(t *testing.T) {
	for _, product := range []string{"am", "apim"} {
		t.Run(product, func(t *testing.T) {
			isolate(t)

			stdout, stderr, code := runLogin(t, false, "",
				"login", product, "--url", "https://host.example.com/"+product, "--token", prefixToken, "--context", "px")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}

			if got := savedURL(t, product, "px"); got != "https://host.example.com/"+product {
				t.Errorf("stored URL = %q, want the prefix kept", got)
			}

			// Nothing is dropped; the kept prefix is named (review V15-1).
			if strings.Contains(stderr, "Warning") || !strings.Contains(stderr, `Note: --url: keeping the path prefix "/`+product+`"`) {
				t.Errorf("stderr = %q, want only the prefix note", stderr)
			}

			if strings.Contains(stdout+stderr, prefixToken) {
				t.Error("the token was printed")
			}
		})
	}
}

func TestLoginWarnsWhenAPathIsDropped(t *testing.T) {
	isolate(t)

	in := "https://host.example.com/am/management/organizations/ACME/environments/prod/domains"

	_, stderr, code := runLogin(t, false, "", "login", "am", "--url", in, "--token", prefixToken, "--context", "px")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}

	if got := savedURL(t, "am", "px"); got != "https://host.example.com/am" {
		t.Errorf("stored URL = %q, want https://host.example.com/am", got)
	}

	for _, want := range []string{"Warning:", "/management/organizations/ACME/environments/prod/domains", "using https://host.example.com/am"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q lacks %q", stderr, want)
		}
	}

	cfg := loadIsolatedConfig(t)
	if c := cfg.Contexts["px"]; c.Org != "ACME" || c.Env != "prod" {
		t.Errorf("org/env from the URL = %q/%q, want ACME/prod", c.Org, c.Env)
	}
}

// Regression (review V15-1): a pasted console or UI URL used to store the
// host root; keeping its path sent every request to /console/management/...
// and got a 404. Its path is dropped again, with a warning.
func TestLoginConsoleOrUIURLStoresTheHostRoot(t *testing.T) {
	tests := []struct{ product, in, want, dropped string }{
		{"apim", "https://apim.example.com/console/", "https://apim.example.com", "/console"},
		{"am", "https://am.example.com/am/ui/", "https://am.example.com", "/am/ui"},
	}

	for _, tt := range tests {
		t.Run(tt.product, func(t *testing.T) {
			isolate(t)

			_, stderr, code := runLogin(t, false, "", "login", tt.product, "--url", tt.in, "--token", prefixToken, "--context", "px")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}

			if got := savedURL(t, tt.product, "px"); got != tt.want {
				t.Errorf("stored URL = %q, want %q", got, tt.want)
			}

			for _, want := range []string{"Warning: --url", `"` + tt.dropped + `" looks like a console or UI path`, "using " + tt.want} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr %q lacks %q", stderr, want)
				}
			}
		})
	}
}

// Regression (review SEC-WP15-01): a secret in the query or fragment of the
// URL never reaches stderr, from --url, the interactive URL, a pasted curl
// URL or GCTL_APIM_URL.
func TestLoginURLQuerySecretNeverPrinted(t *testing.T) {
	const (
		qSecret = "PROBEQSECRET"
		fSecret = "PROBEFRAG"
		in      = "https://host.example.com/apim/management/organizations/DEFAULT?access_token=" + qSecret + "#id_token=" + fSecret
	)

	check := func(t *testing.T, out string) {
		t.Helper()

		if strings.Contains(out, qSecret) || strings.Contains(out, fSecret) {
			t.Errorf("output shows the query or fragment: %q", out)
		}

		if !strings.Contains(out, "the query string") || !strings.Contains(out, "the fragment") {
			t.Errorf("output does not say what was dropped: %q", out)
		}
	}

	t.Run("--url", func(t *testing.T) {
		isolate(t)

		stdout, stderr, code := runLogin(t, false, "", "login", "apim", "--url", in, "--token", prefixToken, "--context", "px")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}

		check(t, stdout+stderr)
	})

	for name, line := range map[string]string{
		"interactive URL": in + "\n" + prefixToken,
		"curl URL":        `curl -H "Authorization: Bearer tok_abc" "` + in + `"`,
	} {
		t.Run(name, func(t *testing.T) {
			f, out := setupInteractiveTest(t, &config.Config{}, "px\n"+line+"\n")

			if err := runInteractiveLogin(f, "apim"); err != nil {
				t.Fatalf("runInteractiveLogin: %v", err)
			}

			errBuf, _ := f.IOStreams.Err.(*bytes.Buffer)
			check(t, out.String()+errBuf.String())
		})
	}

	t.Run("GCTL_APIM_URL", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`[]`))
		}))
		defer srv.Close()

		isolate(t)
		t.Setenv("GCTL_APIM_URL", srv.URL+"/apim/management?api_key="+qSecret+"#"+fSecret)
		t.Setenv("GCTL_APIM_TOKEN", prefixToken)

		r := runArgs(t, false, "apim", "environment", "list", "-o", "json")
		if r.code != 0 {
			t.Fatalf("exit %d: %s", r.code, r.stderr)
		}

		check(t, r.stdout+r.stderr)
	})
}

func TestInteractiveCurlPasteKeepsPrefix(t *testing.T) {
	input := "px\n" +
		`curl -H "Authorization: Bearer tok_abc" "https://host.example.com/am/management/organizations/ACME/environments/prod"` + "\n"

	f, _ := setupInteractiveTest(t, &config.Config{}, input)

	if err := runInteractiveLogin(f, "am"); err != nil {
		t.Fatalf("runInteractiveLogin: %v", err)
	}

	ctx := f.Config.Contexts["px"]
	if ctx == nil || ctx.AM == nil || ctx.AM.URL != "https://host.example.com/am" || ctx.Org != "ACME" || ctx.Env != "prod" {
		t.Fatalf("context = %+v", ctx)
	}

	errBuf, ok := f.IOStreams.Err.(*bytes.Buffer)
	if !ok {
		t.Fatal("stderr is not a buffer")
	}

	errOut := errBuf.String()
	if !strings.Contains(errOut, "curl URL: dropped") || strings.Contains(errOut, "tok_abc") {
		t.Errorf("stderr = %q", errOut)
	}
}

// The minting login (--user) talks to the prefixed URL and stores it: the
// fake AM answers only under /am.
func TestLoginAMUserMintsBehindPrefix(t *testing.T) {
	const password = "synthetic-prefix-password"

	session := "Bearer h." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-1"}`)) + ".s"

	mux := http.NewServeMux()
	mux.HandleFunc("/am/management/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("username") != "admin" || r.PostForm.Get("password") != password {
			http.Error(w, "bad creds", http.StatusUnauthorized)

			return
		}

		http.SetCookie(w, &http.Cookie{Name: "Auth-Graviteeio-AM", Value: session})
	})
	mux.HandleFunc("/am/management/organizations/DEFAULT/users/user-1/tokens", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != session {
			http.Error(w, "unauthorized", http.StatusUnauthorized)

			return
		}

		_, _ = w.Write([]byte(`{"tokenId":"tok-1","token":"gioat_minted_prefix"}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	f, _ := setupInteractiveTest(t, nil, password)

	cmd := newLoginProductCmd(f, "am")
	cmd.SetArgs([]string{"--url", srv.URL + "/am", "--user", "admin", "--password-stdin", "--context", "local"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	saved, err := config.LoadFrom(f.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}

	if c := saved.Contexts["local"]; c == nil || c.AM == nil || c.AM.URL != srv.URL+"/am" || c.AM.Token != "gioat_minted_prefix" {
		t.Fatalf("context = %+v", c)
	}
}

// GCTL_AM_URL with a prefix: every request goes under the prefix, and
// --debug shows the full URL (scheme, host and prefix).
func TestEnvURLPrefixReachesServerAndDebugShowsFullURL(t *testing.T) {
	var (
		mu    sync.Mutex
		paths []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()

		if r.URL.Path != "/am/management/user" {
			http.NotFound(w, r)

			return
		}

		_, _ = w.Write([]byte(`{"id":"u1"}`))
	}))
	defer srv.Close()

	isolate(t)
	t.Setenv("GCTL_AM_URL", srv.URL+"/am")
	t.Setenv("GCTL_AM_TOKEN", prefixToken)

	r := runArgs(t, false, "am", "doctor", "--debug")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(paths) != 1 || paths[0] != "/am/management/user" {
		t.Fatalf("server saw %v, want one GET /am/management/user", paths)
	}

	if !strings.Contains(r.stderr, "> GET "+srv.URL+"/am/management/user") {
		t.Errorf("--debug does not show the full URL: %q", r.stderr)
	}

	if !strings.Contains(r.stdout, "reachable at "+srv.URL+"/am/management/user") {
		t.Errorf("doctor does not show the URL it tried: %q", r.stdout)
	}

	if strings.Contains(r.stdout+r.stderr, prefixToken) {
		t.Error("the token was printed")
	}
}

// am doctor names the URL it tried and, on a 404, hints at a missing prefix.
func TestAMDoctorHintsAtMissingPrefixOn404(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	isolate(t)
	t.Setenv("GCTL_AM_URL", srv.URL)
	t.Setenv("GCTL_AM_TOKEN", prefixToken)

	r := runArgs(t, false, "am", "doctor")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	for _, want := range []string{"[FAIL]", "Cannot reach AM at " + srv.URL + "/management/user", "path prefix", "https://host/am"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("doctor output lacks %q:\n%s", want, r.stdout)
		}
	}
}

// Regression (review SEC-WP15-02): am doctor never shows the userinfo of
// GCTL_AM_URL, on the OK path and on the 404 path.
func TestAMDoctorHidesUserinfo(t *testing.T) {
	for name, status := range map[string]int{"ok": http.StatusOK, "404": http.StatusNotFound} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()

			isolate(t)
			t.Setenv("GCTL_AM_URL", strings.Replace(srv.URL, "http://", "http://proxyuser:PROBEPW@", 1)+"/am")
			t.Setenv("GCTL_AM_TOKEN", prefixToken)

			r := runArgs(t, false, "am", "doctor", "--debug")
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.stderr)
			}

			if strings.Contains(r.stdout+r.stderr, "PROBEPW") || strings.Contains(r.stdout+r.stderr, "proxyuser") {
				t.Errorf("doctor shows the userinfo:\n%s\n%s", r.stdout, r.stderr)
			}

			if !strings.Contains(r.stdout, "env (GCTL_AM_URL, GCTL_AM_TOKEN) @ "+srv.URL+"/am") ||
				!strings.Contains(r.stdout, srv.URL+"/am/management/user") {
				t.Errorf("doctor does not show the URL without userinfo:\n%s", r.stdout)
			}
		})
	}
}

// The 404 hint covers a prefix that is missing and one that is too much (a
// console or UI URL), review V15-1.
func TestAMDoctor404HintCoversBothPrefixMistakes(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	isolate(t)
	t.Setenv("GCTL_AM_URL", srv.URL+"/am/ui")
	t.Setenv("GCTL_AM_TOKEN", prefixToken)

	r := runArgs(t, false, "am", "doctor")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	for _, want := range []string{"path prefix of the URL may be wrong", "include it", "console or UI URL", "management API URL"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("doctor output lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestAPIMEnvURLPastedManagementPathIsNotDoubled(t *testing.T) {
	var got string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	isolate(t)
	t.Setenv("GCTL_APIM_URL", srv.URL+"/apim/management/organizations/DEFAULT")
	t.Setenv("GCTL_APIM_TOKEN", prefixToken)

	r := runArgs(t, false, "apim", "environment", "list", "-o", "json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}

	if got != "/apim/management/organizations/DEFAULT/environments" {
		t.Errorf("server saw %q", got)
	}

	if !strings.Contains(r.stderr, "GCTL_APIM_URL: dropped") {
		t.Errorf("no warning: %q", r.stderr)
	}
}

func savedURL(t *testing.T, product, name string) string {
	t.Helper()

	c := loadIsolatedConfig(t).Contexts[name]
	if c == nil {
		t.Fatalf("context %q not saved", name)
	}

	if product == "am" && c.AM != nil {
		return c.AM.URL
	}

	if product == "apim" && c.APIM != nil {
		return c.APIM.URL
	}

	return ""
}

func loadIsolatedConfig(t *testing.T) *config.Config {
	t.Helper()

	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadFrom(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}

	return cfg
}
