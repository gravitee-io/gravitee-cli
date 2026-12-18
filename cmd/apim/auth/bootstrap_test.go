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

package auth

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

func fakeAPIM(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/management/organizations/DEFAULT/user/tokens", func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "adminadmin" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"tok-1","token":"gioat_abc123"}`))
	})

	return httptest.NewServer(mux)
}

func newTestFactory(t *testing.T) (*factory.Factory, *bytes.Buffer, string) {
	t.Helper()

	dir := t.TempDir()
	// A token minted without --save goes to ~/.gctl/secrets: keep it in
	// the test's directory.
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, "config.yaml")

	out := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	in := strings.NewReader("")

	f := &factory.Factory{
		Config:     &config.Config{Contexts: map[string]*config.Context{}},
		ConfigPath: cfgPath,
		IOStreams:  factory.IOStreams{Out: out, Err: errBuf, In: in},
	}
	return f, out, cfgPath
}

func TestBootstrapMintsToken(t *testing.T) {
	srv := fakeAPIM(t)
	defer srv.Close()

	f, out, _ := newTestFactory(t)

	opts := &bootstrapOptions{
		factory:   f,
		apimURL:   srv.URL,
		username:  "admin",
		password:  "adminadmin",
		tokenName: "gctl",
		org:       "DEFAULT",
	}

	if err := opts.run(context.Background(), srv.Client()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Without --save and --show-secrets the token goes to a new 0600 file,
	// never to the output.
	if strings.Contains(out.String(), "gioat_abc123") {
		t.Errorf("the token must not be printed, got: %s", out.String())
	}

	files, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".gctl", "secrets", "token-gctl-*.secret"))
	if len(files) != 1 {
		t.Fatalf("want one token file, got %v", files)
	}

	data, err := os.ReadFile(files[0])
	if info, statErr := os.Stat(files[0]); err != nil || statErr != nil || string(data) != "gioat_abc123\n" || info.Mode().Perm() != 0o600 {
		t.Errorf("token file: %v %v", err, statErr)
	}
}

func TestBootstrapSavesConfig(t *testing.T) {
	srv := fakeAPIM(t)
	defer srv.Close()

	f, _, cfgPath := newTestFactory(t)

	opts := &bootstrapOptions{
		factory:     f,
		apimURL:     srv.URL,
		username:    "admin",
		password:    "adminadmin",
		tokenName:   "gctl",
		org:         "DEFAULT",
		save:        true,
		contextName: "APIM Restapi",
	}

	if err := opts.run(context.Background(), srv.Client()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("expected config file: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "gioat_abc123") {
		t.Errorf("expected token persisted, got: %s", body)
	}
	if !strings.Contains(body, "apim-restapi:") {
		t.Errorf("expected the context name normalized to 'apim-restapi', got: %s", body)
	}
	if !strings.Contains(body, "apim:") {
		t.Errorf("expected token saved under apim product block, got: %s", body)
	}
}

func TestBootstrapBadCredentials(t *testing.T) {
	srv := fakeAPIM(t)
	defer srv.Close()

	f, _, _ := newTestFactory(t)

	opts := &bootstrapOptions{
		factory:   f,
		apimURL:   srv.URL,
		username:  "admin",
		password:  "wrong",
		tokenName: "gctl",
		org:       "DEFAULT",
	}

	err := opts.run(context.Background(), srv.Client())
	if err == nil || !strings.Contains(err.Error(), "token mint failed") {
		t.Errorf("expected mint failure, got: %v", err)
	}
}

func TestBootstrapURLRequired(t *testing.T) {
	f, _, _ := newTestFactory(t)
	opts := &bootstrapOptions{
		factory:  f,
		username: "admin",
		password: "x",
		org:      "DEFAULT",
	}

	err := opts.run(context.Background(), http.DefaultClient)
	if err == nil || !strings.Contains(err.Error(), "no APIM URL") {
		t.Errorf("expected URL required error, got: %v", err)
	}
}

func TestBootstrapFallsBackToResolvedURL(t *testing.T) {
	srv := fakeAPIM(t)
	defer srv.Close()

	f, out, _ := newTestFactory(t)
	f.Resolved = &config.ResolvedContext{URL: srv.URL}
	// --show-secrets prints the token as before.
	f.ShowSecrets = true

	opts := &bootstrapOptions{
		factory:   f,
		username:  "admin",
		password:  "adminadmin",
		tokenName: "gctl",
		org:       "DEFAULT",
	}

	if err := opts.run(context.Background(), srv.Client()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "gioat_abc123") {
		t.Errorf("expected token value in output, got: %s", out.String())
	}
}
