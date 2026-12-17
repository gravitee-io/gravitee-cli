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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/config"
)

// wp15 round 2: an apim command run with -o json reports errors through
// the contract (envelope on stderr, typed exit code); table output keeps
// "Error: ..." and exit 1.
func TestAPIMStructuredErrorsFollowTheContract(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/apis"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"httpStatus":404,"technicalCode":"plugin.notFound","parameters":{"plugin":"nope"},"message":"Plugin [nope] cannot be found."}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"httpStatus":404,"technicalCode":"api.notFound","message":"Api [x] cannot be found."}`))
		}
	}))
	defer srv.Close()

	isolate(t)
	t.Setenv("GCTL_APIM_URL", srv.URL)
	t.Setenv("GCTL_APIM_TOKEN", "synthetic-contract-token")

	r := runArgs(t, false, "apim", "api", "get", "x", "-o", "json")

	var env struct {
		Error struct {
			Code          string `json:"code"`
			TechnicalCode string `json:"technicalCode"`
		} `json:"error"`
	}

	if r.code != 5 || json.Unmarshal([]byte(r.stderr), &env) != nil || env.Error.Code != "NOT_FOUND" || env.Error.TechnicalCode != "api.notFound" {
		t.Fatalf("json: exit %d stderr %s", r.code, r.stderr)
	}

	if r = runArgs(t, false, "apim", "api", "get", "x"); r.code != 1 || !strings.HasPrefix(r.stderr, "Error:") {
		t.Fatalf("table: exit %d stderr %s", r.code, r.stderr)
	}

	t.Setenv("GCTL_OUTPUT", "json")

	file := filepath.Join(t.TempDir(), "api.json")
	_ = os.WriteFile(file, []byte(`{"name":"x"}`), 0o600)

	if r = runArgs(t, false, "apim", "api", "create", "-f", file); r.code != 7 || !strings.Contains(r.stderr, `"INVALID"`) {
		t.Fatalf("unknown plugin: exit %d stderr %s", r.code, r.stderr)
	}

	if strings.Contains(r.stdout+r.stderr, "synthetic-contract-token") {
		t.Fatal("the token was printed")
	}
}

// The new dangerous apim leaves refuse through the contract: exit 2, the
// plan and token in the envelope, no mutating request.
func TestAPIMRound2DangerousLeavesRefuse(t *testing.T) {
	var (
		mu       sync.Mutex
		mutating []string
	)

	const id = "11111111-2222-4333-8444-555555555555"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/_search") && !strings.HasSuffix(r.URL.Path, "/_verify/paths") {
			mutating = append(mutating, r.Method+" "+r.URL.Path)
		}
		mu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "/shared-policy-groups/"+id):
			_, _ = w.Write([]byte(`{"id":"` + id + `","name":"g","lifecycleState":"DEPLOYED"}`))
		case strings.HasSuffix(r.URL.Path, "/users/"+id+"/tokens"):
			_, _ = w.Write([]byte(`[{"id":"` + id + `","name":"ci"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, args := range [][]string{
		{"apim", "shared-policy-group", "delete", id, "-o", "json"},
		{"apim", "shared-policy-group", "undeploy", id, "-o", "json"},
		{"apim", "user", "token", "delete", id, id, "-o", "json"},
	} {
		isolate(t)
		t.Setenv("GCTL_APIM_URL", srv.URL)
		t.Setenv("GCTL_APIM_TOKEN", "synthetic-contract-token")

		r := runArgs(t, false, args...)

		var env struct {
			Error struct {
				Details map[string]any `json:"details"`
			} `json:"error"`
		}

		if r.code != 2 || json.Unmarshal([]byte(r.stderr), &env) != nil || env.Error.Details["confirmToken"] == nil {
			t.Fatalf("%v: exit %d stderr %s", args, r.code, r.stderr)
		}
	}

	mu.Lock()
	defer mu.Unlock()

	if len(mutating) != 0 {
		t.Fatalf("mutating requests before confirmation: %v", mutating)
	}
}

// R2-C21: tier labels of the apim leaves the verb table guessed wrong, and
// of the round-2 leaves.
func TestAPIMRound2Tiers(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "commands", "--json", "--prefix", "apim")

	var infos []struct {
		Path    string `json:"path"`
		Tier    string `json:"tier"`
		MaxTier string `json:"maxTier"`
		RO      bool   `json:"availableInReadOnly"`
	}

	if err := json.Unmarshal([]byte(r.stdout), &infos); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"apim page unpublish": "write", "apim plan deprecate": "write", "apim api audit": "read", "apim api promote": "write",
		"apim gateway list": "read", "apim plugin schema": "read", "apim shared-policy-group list": "read",
		"apim shared-policy-group create": "write", "apim shared-policy-group deploy": "write",
		"apim shared-policy-group undeploy": "dangerous", "apim shared-policy-group delete": "dangerous",
		"apim user token list": "read", "apim user token create": "write", "apim user token delete": "dangerous",
	}

	got := map[string]string{}

	for _, i := range infos {
		got[i.Path] = i.Tier

		if i.Path == "apim api promote" && i.MaxTier != "dangerous" {
			t.Errorf("promote maxTier %s", i.MaxTier)
		}

		if i.RO && i.Tier != "read" {
			t.Errorf("%s is %s but in gctl-ro", i.Path, i.Tier)
		}
	}

	for path, tier := range want {
		if got[path] != tier {
			t.Errorf("%s: tier %q, want %q", path, got[path], tier)
		}
	}
}

// R2-C2: context set --apim-url keeps a path prefix and keeps the token
// only on the same origin.
func TestContextSetProductURL(t *testing.T) {
	isolate(t)

	home := os.Getenv("HOME")
	cfgPath := filepath.Join(home, ".gctl", "config.yaml")
	cfg := &config.Config{Current: "local", Contexts: map[string]*config.Context{
		"local": {APIM: &config.ProductConfig{URL: "http://localhost:8083", Token: "keep-me"}, AM: &config.ProductConfig{URL: "http://localhost:8093", Token: "drop-me"}},
	}}

	if err := cfg.SaveTo(cfgPath); err != nil {
		t.Fatal(err)
	}

	r := runArgs(t, false, "context", "set", "local", "--apim-url", "http://localhost:8083/apim/management/organizations/DEFAULT",
		"--am-url", "https://am.example.com/am")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}

	got, err := config.LoadFrom(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	c := got.Contexts["local"]
	if c.APIM.URL != "http://localhost:8083/apim" || c.APIM.Token != "keep-me" || c.AM.URL != "https://am.example.com/am" || c.AM.Token != "" {
		t.Fatalf("apim %+v am %+v", c.APIM, c.AM)
	}

	if !strings.Contains(r.stderr, "token of this context was removed") || strings.Contains(r.stdout+r.stderr, "drop-me") {
		t.Fatalf("stderr %q", r.stderr)
	}
}

// WP8R1-F2: login apim does not mint a token from --user (product decision:
// upstream behaviour, left to maintainers). The flag is unknown (a usage refusal) and
// no request reaches the server, so no password is ever sent.
func TestLoginAPIMUserIsNotAFlag(t *testing.T) {
	var hits int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"id":"t-1","token":"CANARY-minted-pat"}`))
	}))
	defer srv.Close()

	isolate(t)

	cmd, f := newRootCmd("test")
	f.IOStreams.In = strings.NewReader("pw\n")

	var out strings.Builder

	f.IOStreams.Out, f.IOStreams.Err = &out, &out
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	if code := run(cmd, f, []string{"login", "apim", "--url", srv.URL, "--user", "admin", "--password-stdin", "--context", "local"}); code == 0 || !strings.Contains(out.String(), "unknown flag: --user") {
		t.Fatalf("exit %d, want an unknown-flag refusal: %s", code, out.String())
	}

	if hits != 0 || strings.Contains(out.String(), "CANARY") {
		t.Fatalf("requests %d, output %q", hits, out.String())
	}
}
