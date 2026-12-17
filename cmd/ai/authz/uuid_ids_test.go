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

package authz_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// SR-WP2-11: policy, PDP, endpoint, schema, SCIM connection and run ids are
// server-assigned UUIDs (live on authz 3.25.3), so a leaf refuses any other
// shape with exit 2 before its first request. Entity ids stay free-form.
func TestServerIDsMustBeUUIDs(t *testing.T) {
	const good = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"

	for _, bad := range []string{"not-a-uuid", "policy.x", "DDDDDDDD-dddd-4ddd-8ddd-dddddddddddd-1"} {
		for _, args := range [][]string{
			{"policy", "get", bad},
			{"policy", "update", bad, "--name", "x"},
			{"policy", "deploy", bad},
			{"policy", "disable", bad},
			{"policy", "delete", bad},
			{"lint", "--policy", bad},
			{"pdp", "get", bad},
			{"pdp", "delete", bad},
			{"pdp", "set-strict", bad, "--strict=true"},
			{"pdp", "endpoint", "list", bad},
			{"pdp", "endpoint", "add", bad, "--path", "/x"},
			{"pdp", "endpoint", "remove", good, bad},
			{"schema", "get", bad},
			{"schema", "get", bad, "--parsed"},
			{"schema", "update", bad, "--name", "x"},
			{"schema", "delete", bad},
			{"schema", "delete-impact", bad},
			{"scim", "connection", "get", bad},
			{"scim", "connection", "capabilities", bad},
			{"scim", "connection", "update", bad, "--name", "x"},
			{"scim", "connection", "delete", bad},
			{"scim", "connection", "discover", bad},
			{"scim", "connection", "test", "--connection-id", bad},
			{"scim", "sync", "status", bad},
			{"scim", "sync", "start", bad},
			{"scim", "sync", "cancel", bad},
			{"scim", "sync", "purge", bad, "--scope", "BOTH"},
			{"scim", "run", "get", bad},
		} {
			r := run(t, newFake(t, nil), append([]string{"authz"}, args...)...)
			if r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
				t.Errorf("%s: exit %v, calls %v; want usage and no request", strings.Join(args, " "), r.code(), r.calls())
			}
		}
	}
}
