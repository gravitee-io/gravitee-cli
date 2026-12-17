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
package auth

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// mintServer mints a PAT for admin/test-password (a test credential).
func mintServer(t *testing.T, token string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if r.URL.Path != "/management/organizations/DEFAULT/user/tokens" || !ok || user != "admin" || pass != "test-password" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)

			return
		}

		_, _ = w.Write([]byte(`{"id":"tok-1","token":"` + token + `"}`))
	}))
	t.Cleanup(srv.Close)

	return srv
}

// TestBootstrapSaveNeverPrintsThePAT is SEC-G4: with --save the minted PAT
// goes to the config file only, never to stdout or stderr.
func TestBootstrapSaveNeverPrintsThePAT(t *testing.T) {
	pat := redact.NewCanaries().Next()
	srv := mintServer(t, pat)

	f, out, cfgPath := newTestFactory(t)

	opts := &bootstrapOptions{
		factory:     f,
		apimURL:     srv.URL,
		username:    "admin",
		password:    "test-password",
		tokenName:   "gctl",
		org:         "DEFAULT",
		save:        true,
		contextName: "local",
	}

	if err := opts.run(context.Background(), srv.Client()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	errBuf, ok := f.IOStreams.Err.(*bytes.Buffer)
	if !ok {
		t.Fatal("test factory stderr is not a buffer")
	}

	if strings.Contains(out.String()+errBuf.String(), pat) {
		t.Fatal("bootstrap --save printed the PAT")
	}

	if !strings.Contains(out.String(), "tok-1") || !strings.Contains(out.String(), "not printed") {
		t.Errorf("expected the token id and a not-printed note, got %q", out.String())
	}

	data, err := os.ReadFile(cfgPath) //nolint:gosec // test temp file
	if err != nil || !strings.Contains(string(data), pat) {
		t.Fatal("bootstrap --save must still save the PAT")
	}
}

// TestBootstrapFailureBodyIsRedactedAndTruncated is SEC-G4: a failure body
// is shown masked and cut, never in full.
func TestBootstrapFailureBodyIsRedactedAndTruncated(t *testing.T) {
	canaries := redact.NewCanaries()
	token, bearer := canaries.Next(), canaries.Next()
	body := `{"message":"denied","token":"` + token + `","hint":"Authorization: Bearer ` + bearer + `","pad":"` + strings.Repeat("x", 900) + `"}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	_, _, err := mintToken(context.Background(), srv.Client(), srv.URL, "DEFAULT", "admin", "test-password", "gctl")
	if err == nil {
		t.Fatal("expected a mint failure")
	}

	msg := err.Error()
	if leaked := canaries.FindIn(msg); len(leaked) > 0 {
		t.Fatalf("the failure body leaks %d secrets", len(leaked))
	}

	if !strings.Contains(msg, "status 400") || len(msg) > 400 {
		t.Fatalf("failure message is %d bytes, want the status and at most 400 bytes", len(msg))
	}

	if got := failureBody([]byte("\x1b[31mplain text\x1b[0m")); strings.ContainsRune(got, 0x1b) {
		t.Errorf("control characters survive: %q", got)
	}
}
