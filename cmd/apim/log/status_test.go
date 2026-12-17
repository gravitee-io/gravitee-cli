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

package log

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

// R2-C21: log list --status filters by HTTP status (repeatable).
func TestLogListStatus(t *testing.T) {
	q := "GET /management/v2/environments/DEFAULT/apis/api-1/logs?page=1&perPage=10&statuses=500&statuses=502"
	tc, r := apimtest.Context(map[string][]apimtest.Reply{q: apimtest.OK(apimtest.Page())}, "json")

	if err := testutil.Execute(NewLogCmd(tc.Factory), "list", "--api", "api-1", "--status", "500", "--status", "502", "-o", "json"); err != nil {
		t.Fatalf("%v %v", err, r.Calls)
	}
}

// --follow prints each new entry once, oldest first, and stops on an error.
func TestLogListFollowStopsOnError(t *testing.T) {
	q := "GET /management/v2/environments/DEFAULT/apis/api-1/logs?page=1&perPage=100"
	entries := apimtest.Page(`{"requestId":"r2","method":"GET","status":200,"uri":"/b"}`, `{"requestId":"r1","method":"GET","status":500,"uri":"/a"}`)

	tc, _ := apimtest.Context(map[string][]apimtest.Reply{q: {{Body: entries}, {Status: 500, Body: `{}`}}}, "table")

	err := testutil.Execute(NewLogCmd(tc.Factory), "list", "--api", "api-1", "--follow")
	if err == nil {
		t.Fatal("follow did not stop on the error")
	}

	out := tc.Out.String()
	if strings.Count(out, "r1") != 1 || strings.Index(out, "r1") > strings.Index(out, "r2") {
		t.Fatalf("out %q", out)
	}
}
