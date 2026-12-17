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

package client

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func hardened(base string) *HTTPClient {
	return NewHTTPClient(HTTPClientConfig{BaseURL: base, Token: "secret-token-abc", Hardened: true, Version: "1.2.3"})
}

// TestRedirectHTTPSToHTTPIsRefused: the second server must never see the
// bearer (SEC-08). Go would otherwise re-send Authorization because only the
// hostname is compared.
func TestRedirectHTTPSToHTTPIsRefused(t *testing.T) {
	var plainHits atomic.Int32

	var sawAuth atomic.Bool

	plain := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		plainHits.Add(1)

		if r.Header.Get("Authorization") != "" {
			sawAuth.Store(true)
		}
	}))
	defer plain.Close()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/stolen", http.StatusFound)
	}))
	defer tlsSrv.Close()

	c := hardened(tlsSrv.URL)
	c.httpClient.Transport = tlsSrv.Client().Transport

	_, err := c.Get("/x")

	var redirect *RedirectError
	if !errors.As(err, &redirect) || redirect.Status != http.StatusFound || redirect.LocationHost != "127.0.0.1" {
		t.Fatalf("err = %v, want RedirectError 302 naming the host", err)
	}

	if plainHits.Load() != 0 || sawAuth.Load() {
		t.Fatalf("redirect target was contacted (%d hits, auth=%v)", plainHits.Load(), sawAuth.Load())
	}
}

func TestAnyRedirectIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			t.Error("redirect was followed")
		}

		http.Redirect(w, r, "/target", http.StatusMovedPermanently)
	}))
	defer srv.Close()

	_, err := hardened(srv.URL).Get("/x")

	var redirect *RedirectError
	if !errors.As(err, &redirect) {
		t.Fatalf("err = %v, want RedirectError", err)
	}
}

func TestBodyOverCapFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range 33 {
			_, _ = w.Write(chunk)
		}
	}))
	defer srv.Close()

	data, err := hardened(srv.URL).Get("/big")

	var tooLarge *BodyTooLargeError
	if !errors.As(err, &tooLarge) || data != nil {
		t.Fatalf("err = %v (len %d), want BodyTooLargeError and no data", err, len(data))
	}
}

func TestPlainHTTPToRemoteHostIsRefusedBeforeDialling(t *testing.T) {
	c := hardened("http://gravitee.example.com")

	_, err := c.Get("/x")

	var insecure *InsecureURLError
	if !errors.As(err, &insecure) {
		t.Fatalf("err = %v, want InsecureURLError", err)
	}
}

func TestPlainHTTPToLoopbackAndOptInAreAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	if _, err := hardened(srv.URL).Get("/x"); err != nil {
		t.Fatalf("loopback http must be allowed: %v", err)
	}

	for host, want := range map[string]bool{
		"localhost": true, "apim.localhost": true, "127.0.0.9": true, "::1": true, "[::1]": true,
		"example.com": false, "10.0.0.1": false, "localhost.example.com": false,
	} {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}

	if err := CheckTransportSecurity("ftp://x.example.com"); err == nil {
		t.Error("a non-http(s) scheme must be refused")
	}
}

func TestUserAgentAndInvocationID(t *testing.T) {
	var ua, inv, auth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua, inv, auth = r.Header.Get("User-Agent"), r.Header.Get(InvocationIDHeader), r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	id := NewInvocationID()
	c := NewHTTPClient(HTTPClientConfig{BaseURL: srv.URL, Token: "t0k", Hardened: true, Version: "0.9.0", Agent: "claude-code", InvocationID: id})

	if _, err := c.Get("/x"); err != nil {
		t.Fatal(err)
	}

	if ua != "gctl/0.9.0 (agent=claude-code)" || inv != id || auth != "Bearer t0k" {
		t.Fatalf("headers: ua=%q inv=%q auth=%q", ua, inv, auth)
	}

	if len(id) != 36 || id[14] != '4' {
		t.Errorf("invocation id %q is not a UUIDv4", id)
	}
}

func TestUserAgentSanitiser(t *testing.T) {
	tests := map[string]string{
		"":                       "gctl/1",
		"ok.agent_1-2":           "gctl/1 (agent=ok.agent_1-2)",
		"has space":              "gctl/1",
		"semi;colon":             "gctl/1",
		strings.Repeat("a", 33):  "gctl/1",
		"new\nline":              "gctl/1",
		"x) (agent=spoofed-hdr ": "gctl/1",
	}

	for agent, want := range tests {
		if got := UserAgent("1", agent); got != want {
			t.Errorf("UserAgent(%q) = %q, want %q", agent, got, want)
		}
	}
}

func TestHardenedDebugMaskIsConstantLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"token":"leak-me"}`))
	}))
	defer srv.Close()

	var debug bytes.Buffer

	c := NewHTTPClient(HTTPClientConfig{BaseURL: srv.URL, Token: strings.Repeat("x", 40) + "abc", Hardened: true, Debug: true, DebugOut: &debug})
	if _, err := c.Get("/x"); err != nil {
		t.Fatal(err)
	}

	out := debug.String()
	if !strings.Contains(out, "Bearer ****abc") || strings.Contains(out, "xxxx") || strings.Contains(out, "leak-me") {
		t.Fatalf("debug output = %q", out)
	}
}

// SR2-03: the hardened client ignores HTTP_PROXY/HTTPS_PROXY, so a proxy
// never receives the bearer. The unhardened (apim/am) client keeps the house
// behaviour and is the control that proves the child honours the variable.
//
// net/http caches the proxy environment once per process, so the requests
// run in a child process started with HTTP_PROXY set.
func TestHardenedClientIgnoresProxyEnv(t *testing.T) {
	if os.Getenv("GCTL_PROXY_CHILD") == "1" {
		const base = "http://gctl-proxy-probe.localhost:1"

		hardened := NewHTTPClient(HTTPClientConfig{BaseURL: base, Token: "synthetic-proxy-probe", Hardened: true, AllowInsecureHTTP: true})
		_, _ = hardened.Get("/hardened")

		plain := NewHTTPClient(HTTPClientConfig{BaseURL: base, Token: "synthetic-proxy-probe"})
		_, _ = plain.Get("/control")

		return
	}

	var mu sync.Mutex

	seen := map[string]bool{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Authorization") != ""
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHardenedClientIgnoresProxyEnv$") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), "GCTL_PROXY_CHILD=1", "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "NO_PROXY=", "no_proxy=")

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}

	mu.Lock()
	defer mu.Unlock()

	if _, ok := seen["/control"]; !ok {
		t.Fatal("control: the unhardened client did not use HTTP_PROXY, so the test proves nothing")
	}

	if _, ok := seen["/hardened"]; ok {
		t.Fatal("the hardened client sent its request (and bearer) to HTTP_PROXY")
	}
}

func TestHardenedTransportHasNoProxy(t *testing.T) {
	c := NewHTTPClient(HTTPClientConfig{BaseURL: "https://apim.example.com", Hardened: true})

	tr, ok := c.httpClient.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatalf("hardened transport = %T (proxy set: %v), want *http.Transport without a proxy", c.httpClient.Transport, ok && tr.Proxy != nil)
	}

	if plain := NewHTTPClient(HTTPClientConfig{BaseURL: "https://apim.example.com"}); plain.httpClient.Transport != nil {
		t.Fatal("the unhardened client must keep the default transport (house behaviour)")
	}
}
