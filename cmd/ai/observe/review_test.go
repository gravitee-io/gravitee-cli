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

package observe_test

import (
	"strings"
	"testing"

	aicmdroot "gravitee.io/gctl/cmd/ai"
	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// TestWP12CatalogueAnnotations: the annotations `gctl commands` reports for
// the leaves the review touched (F1 idempotent, SEC-WP12-01 max tier and
// security marker, SEC-WP12-04 security marker).
func TestWP12CatalogueAnnotations(t *testing.T) {
	root := aicmdroot.NewAICmd(&factory.Factory{})

	cases := []struct {
		path                string
		idempotent, maxTier string
		securityRelevant    bool
	}{
		{"observe metric update", "true", "write", false},
		{"approval notification update", "true", "write", false},
		{"approval rule update", "true", "dangerous", true},
		{"esm connection update", "true", "dangerous", true},
		{"esm member update", "false", "write", true},
		{"esm group update", "false", "write", true},
	}

	for _, c := range cases {
		cmd, _, err := root.Find(strings.Fields(c.path))
		if err != nil || cmd.Name() != strings.Fields(c.path)[2] {
			t.Fatalf("%s: not found (%v)", c.path, err)
		}

		if got := cmd.Annotations[cmdmeta.KeyIdempotent]; got != c.idempotent {
			t.Errorf("%s: idempotent %q, want %q", c.path, got, c.idempotent)
		}

		if got := cmdmeta.MaxTierOf(cmd); got != c.maxTier {
			t.Errorf("%s: max tier %q, want %q", c.path, got, c.maxTier)
		}

		if got := cmd.Annotations[cmdmeta.KeySecurityRelevant] == "true"; got != c.securityRelevant {
			t.Errorf("%s: security relevant %v, want %v", c.path, got, c.securityRelevant)
		}
	}
}

// TestDashboardCreateFindsTheExistingID: a second create of a client-chosen
// id makes no POST: the same title and module is "exists" (exit 0), another
// one exit 6, not the server's 500 (exit 9, retryable; review F2).
func TestDashboardCreateFindsTheExistingID(t *testing.T) {
	file := writeFile(t, `{"id":"dash-1","title":"t1"}`)

	s := leaftest.New(leaftest.R("GET", gRE+"/dashboards/dash-1$", dashboard), leaftest.E("POST", "dashboards$", 500, `{"message":"boom","http_status":500}`))

	r := leaftest.Run(t, s, "", false, "observe", "dashboard", "create", "-f", file, "-o", "json")
	if r.Err != nil || len(s.Mutating()) != 0 || leaftest.JSON(t, r)["status"] != "exists" {
		t.Fatalf("same dashboard: %v, mutating %v, %s", r.Err, s.Mutating(), r.Stdout)
	}

	_, plan := leaftest.Token(t, s, "", "observe", "dashboard", "create", "-f", file)
	if items, _ := plan["items"].([]any); len(items) != 0 {
		t.Fatalf("the dry run of an existing dashboard plans %v", items)
	}

	other := writeFile(t, `{"id":"dash-1","title":"another title"}`)
	if r = leaftest.Run(t, s, "", false, "observe", "dashboard", "create", "-f", other); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("other title: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}
