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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
)

// amOrgScoped are the am groups whose leaves never read a security domain.
var amOrgScoped = map[string]bool{
	"org": true, "domain": true, "auth": true, "set": true, "logout": true, "whoami": true, "health": true,
	"data-plane": true, "diff": true, "token": true,
}

// FB-33: every domain-scoped am leaf takes --domain, in both binaries, so
// no command needs 'gctl am set domain' first.
func TestEveryDomainScopedAMLeafHasDomain(t *testing.T) {
	for name, root := range map[string]*cobra.Command{"gctl": NewRootCmd("t"), "gctl-ro": NewRootCmdRO("t")} {
		am, _, err := root.Find([]string{"am"})
		if err != nil {
			t.Fatal(err)
		}

		var walk func(c *cobra.Command)
		walk = func(c *cobra.Command) {
			if c.HasSubCommands() {
				for _, s := range c.Commands() {
					walk(s)
				}

				return
			}

			if c.Flags().Lookup("domain") == nil && c.InheritedFlags().Lookup("domain") == nil {
				t.Errorf("%s: %s has no --domain", name, c.CommandPath())
			}
		}

		for _, c := range am.Commands() {
			if !amOrgScoped[c.Name()] {
				walk(c)
			}
		}

		// am token is organization-scoped (V-GA-03): no --domain that
		// would do nothing.
		list, _, err := root.Find([]string{"am", "token", "list"})
		if err != nil || list.Flags().Lookup("domain") != nil {
			t.Errorf("%s: am token list has --domain (%v)", name, err)
		}
	}
}

// --domain reaches the request path with env credentials (no context).
func TestAMDomainFlagWithEnvCredentials(t *testing.T) {
	var (
		mu    sync.Mutex
		paths []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()

		if strings.Contains(r.URL.Path, "/domains/d-flag/") {
			_, _ = w.Write([]byte(`{"data":[],"currentPage":0,"totalCount":0}`))

			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("GCTL_AM_URL", srv.URL)
	t.Setenv("GCTL_AM_TOKEN", "fake-token")

	// am token is organization-scoped (no --domain, V-GA-03): a domain
	// leaf shows the override.
	if _, stderr, code := execRoot(t, false, "am", "user", "list", "--domain", "d-flag", "-o", "json"); code != 0 {
		t.Fatalf("exit %d: %s (paths %v)", code, stderr, paths)
	}

	if last := paths[len(paths)-1]; !strings.Contains(last, "/domains/d-flag/users") {
		t.Fatalf("paths = %v", paths)
	}
}
