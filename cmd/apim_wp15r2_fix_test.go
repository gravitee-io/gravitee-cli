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

	"gravitee.io/gctl/internal/aicmd"
)

// SEC-WP15R2-01: a target that echoes a credential of the source export in
// its 400 never gets it printed: not in the -o json envelope, not in the
// table-mode Error: line.
func TestAPIMPromoteEchoedExportSecretIsScrubbed(t *testing.T) {
	const secret = "synthetic-endpoint-apikey-0123456789"

	t.Cleanup(aicmd.ResetSecrets)

	export := `{"export":{},"api":{"name":"weather","type":"PROXY","definitionVersion":"V4","crossId":"x-1",` +
		`"listeners":[{"type":"HTTP","paths":[{"path":"/weather/"}]}],` +
		`"endpointGroups":[{"name":"g","type":"http-proxy","endpoints":[{"name":"e","type":"http-proxy",` +
		`"configuration":{"authentication":{"apiKey":"` + secret + `"}}}]}]},"plans":[]}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/apis/api-1/_export/definition"):
			_, _ = w.Write([]byte(export))
		case strings.HasSuffix(r.URL.Path, "/apis/_search"):
			_, _ = w.Write([]byte(`{"data":[],"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":0,"pageItemsCount":0}}`))
		case strings.HasSuffix(r.URL.Path, "/apis/_verify/paths"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/apis/_import/definition"):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"httpStatus":400,"message":"Invalid endpoint configuration: apiKey ` + secret + ` rejected"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, format := range []string{"json", "table"} {
		aicmd.ResetSecrets()
		isolate(t)
		t.Setenv("GCTL_APIM_URL", srv.URL)
		t.Setenv("GCTL_APIM_TOKEN", "synthetic-contract-token")

		r := runArgs(t, false, "apim", "api", "promote", "api-1", "--to-env", "STAGING", "-o", format)
		if r.code == 0 || strings.Contains(r.stdout+r.stderr, secret) || !strings.Contains(r.stderr, "rejected") {
			t.Fatalf("%s: exit %d stderr %s", format, r.code, r.stderr)
		}
	}
}

// CV-WP15R2-2: minting a second token with the default name names the fix
// instead of only relaying the server's 400 (apim auth bootstrap; login apim
// does not mint, WP8R1-F2).
func TestBootstrapSecondMintNamesTheTokenNameFix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"A token with name [gctl] already exists","technicalCode":"token.alreadyExists","httpStatus":400}`))
	}))
	defer srv.Close()

	isolate(t)

	var out, errb strings.Builder

	cmd, f := newRootCmd("test")
	f.IOStreams.In = strings.NewReader("synthetic-pw\n")
	f.IOStreams.Out, f.IOStreams.Err = &out, &errb
	cmd.SetOut(&out)
	cmd.SetErr(&errb)

	code := run(cmd, f, []string{"apim", "auth", "bootstrap", "--url", srv.URL, "--user", "admin", "--password-stdin", "--token-name", "gctl"})
	if code != 1 || !strings.Contains(errb.String(), `already has a token named "gctl"`) || !strings.Contains(errb.String(), "--token-name") {
		t.Fatalf("exit %d stderr %q", code, errb.String())
	}
}

// Round-2 fixer tiers: the leaves that can widen access declare dangerous
// as their maximum tier (commands --json is what agents read).
func TestAPIMRound2FixMaxTiers(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "commands", "--json", "--prefix", "apim")

	var infos []struct {
		Path    string `json:"path"`
		Tier    string `json:"tier"`
		MaxTier string `json:"maxTier"`
		DryRun  string `json:"dryRun"`
	}

	if err := json.Unmarshal([]byte(r.stdout), &infos); err != nil {
		t.Fatal(err)
	}

	want := map[string][2]string{
		"apim api update":                 {"write", "dangerous"},
		"apim shared-policy-group update": {"write", "dangerous"},
		"apim shared-policy-group deploy": {"write", "dangerous"},
		"apim user token create":          {"write", "dangerous"},
		"apim plan create":                {"write", "write"},
	}

	for _, i := range infos {
		if w, found := want[i.Path]; found {
			if i.Tier != w[0] || i.MaxTier != w[1] {
				t.Errorf("%s: tier %s max %s, want %v", i.Path, i.Tier, i.MaxTier, w)
			}

			if i.Path == "apim plan create" && i.DryRun == "none" {
				t.Errorf("plan create declares no dry run")
			}

			delete(want, i.Path)
		}
	}

	if len(want) != 0 {
		t.Errorf("missing leaves: %v", want)
	}
}

// CV-WP15R2-3: gctl-ro 'apim api get --name' sends GETs and one kind of
// POST only: the API search, which stores nothing (spike WP15-R2, SEC-S2
// check in D15.W2). This pins the request shape until WP8 decides whether
// the gctl-ro guard covers the apim subtree.
func TestROAPIGetByNameSendsOnlyTheSearchPOST(t *testing.T) {
	var (
		mu    sync.Mutex
		posts []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mu.Lock()
			posts = append(posts, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}

		switch {
		case strings.HasSuffix(r.URL.Path, "/apis/_search"):
			_, _ = w.Write([]byte(`{"data":[{"id":"api-1","name":"weather"}],"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":1,"pageItemsCount":1}}`))
		case strings.HasSuffix(r.URL.Path, "/apis/api-1"):
			_, _ = w.Write([]byte(`{"id":"api-1","name":"weather"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	isolate(t)
	t.Setenv("GCTL_APIM_URL", srv.URL)
	t.Setenv("GCTL_APIM_TOKEN", "synthetic-contract-token")

	if r := runArgs(t, true, "apim", "api", "get", "--name", "weather", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, "api-1") {
		t.Fatalf("exit %d stdout %s stderr %s", r.code, r.stdout, r.stderr)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(posts) != 1 || posts[0] != "POST /management/v2/environments/DEFAULT/apis/_search" {
		t.Fatalf("non-GET requests %v", posts)
	}
}
