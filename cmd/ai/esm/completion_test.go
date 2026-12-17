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

package esm_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

// The server answers a second add of an entry, and a PUT of its current
// role, with 400 api.exists (spikes WP12 SB-ESM-2): the leaves read the
// list first, so a re-run sends nothing.
func TestAddAndUpdateAreIdempotent(t *testing.T) {
	groups := `[{"id":"g1","name":"ops","roleName":"USER"}]`

	// The same group and role again: "exists", no POST.
	s := leaftest.New(leaftest.R("GET", "members/groups$", groups), leaftest.R("POST", ".", ``))

	r := leaftest.Run(t, s, "", false, "esm", "group", "add", "c1", "-f", file(t, `{"groupId":"g1","roleName":"USER"}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || len(s.Mutating()) != 0 {
		t.Fatalf("same group: %v, mutating %v, %s", r.Err, s.Mutating(), r.Stdout)
	}

	// Another role: a conflict, no POST.
	if r = leaftest.Run(t, s, "", false, "esm", "group", "add", "c1", "-f", file(t, `{"groupId":"g1","roleName":"OWNER"}`)); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("other role: exit %d, mutating %v", r.Code(), s.Mutating())
	}

	// A member listed with the role (roles[].name): "exists".
	listed := `[{"id":"u1","roles":[{"scope":"EXPLORER","name":"PRIMARY_OWNER"}]},{"id":"u3","roles":[{"scope":"EXPLORER","name":"OWNER"}]}]`
	s = leaftest.New(leaftest.R("GET", "members$", listed), leaftest.R("POST", ".", ``))

	if r = leaftest.Run(t, s, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u3","roleName":"OWNER"}`), "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || len(s.Mutating()) != 0 {
		t.Fatalf("listed member: %v, mutating %v", r.Err, s.Mutating())
	}

	// An add by external reference has no id to look for: it is sent.
	s = leaftest.New(leaftest.R("POST", "members$", ``), leaftest.R("GET", "members$", members))
	if r = leaftest.Run(t, s, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"externalReference":"ext-1","roleName":"USER"}`), "-o", "json"); r.Err != nil || len(s.Mutating()) != 1 {
		t.Fatalf("external reference: %v, mutating %v", r.Err, s.Mutating())
	}

	// The current role: "unchanged", no PUT.
	s = leaftest.New(leaftest.R("GET", "members/groups$", groups), leaftest.R("PUT", ".", ``))
	if r = leaftest.Run(t, s, "", false, "esm", "group", "update", "c1", "g1", "-f", file(t, `{"roleName":"USER"}`), "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || len(s.Mutating()) != 0 {
		t.Fatalf("same role: %v, mutating %v", r.Err, s.Mutating())
	}

	// A dry run of the unchanged update prints a plan with no item.
	if _, plan := leaftest.Token(t, s, "", "esm", "group", "update", "c1", "g1", "-f", file(t, `{"roleName":"USER"}`)); len(asList(plan["items"])) != 0 {
		t.Fatalf("unchanged dry run items = %v", plan["items"])
	}

	// No roleName: exit 2 before the PUT.
	if r = leaftest.Run(t, s, "", false, "esm", "group", "update", "c1", "g1", "-f", file(t, `{"role":"OWNER"}`)); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("no role: exit %d", r.Code())
	}

	// The read-back does not show the new role: exit 6.
	s = leaftest.New(leaftest.R("GET", "members/groups$", groups), leaftest.R("PUT", ".", ``))
	if r = leaftest.Run(t, s, "", false, "esm", "group", "update", "c1", "g1", "-f", file(t, `{"roleName":"OWNER"}`)); r.Code() != 6 || len(s.Mutating()) != 1 {
		t.Fatalf("read-back: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}

func asList(v any) []any {
	l, _ := v.([]any)

	return l
}

// TestConsumerGroupColumns: the table reads the live keys (membersCount,
// totalLag; spikes WP12 SB-ESM-2).
func TestConsumerGroupColumns(t *testing.T) {
	s := leaftest.New(leaftest.R("POST", `list-consumer-groups\?page=1&perPage=10$`,
		`{"data":[{"groupId":"billing","state":"EMPTY","membersCount":3,"totalLag":7}],"pagination":{"page":1,"perPage":25,"totalCount":1}}`))

	r := leaftest.Run(t, s, "", false, "esm", "consumer-group", "list", "--connection", "c1")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	for _, want := range []string{"billing", "EMPTY", "3", "7"} {
		if !strings.Contains(r.Stdout, want) {
			t.Fatalf("table lacks %q:\n%s", want, r.Stdout)
		}
	}
}
