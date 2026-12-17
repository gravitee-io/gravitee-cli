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

package approval_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

// FB-41: the list table shows the verdict and who decided.
func TestListTableShowsDecision(t *testing.T) {
	const decided = `{"data":[{"id":"a1","status":"EXECUTED","toolName":"t","caller":{"applicationName":"app-1"},` +
		`"decision":{"verdict":"APPROVE","decidedByName":"alice"}}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`

	s := leaftest.New(leaftest.R("GET", "approvals", decided))

	r := leaftest.Run(t, s, "", false, "approval", "list", "-o", "table")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	for _, want := range []string{"VERDICT", "DECIDED BY", "APPROVE", "alice", "app-1"} {
		if !strings.Contains(r.Stdout, want) {
			t.Fatalf("missing %q in\n%s", want, r.Stdout)
		}
	}
}
