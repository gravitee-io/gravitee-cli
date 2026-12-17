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
)

var checkArgs = []string{"authz", "check", "--principal", `User::"u1"`, "--action", "a", "--resource", `MCPTool::"a"`}

// A deny no policy decided is labelled default deny, the way
// the gateway decision log records it (NOT_APPLICABLE).
func TestCheckLabelsDefaultDeny(t *testing.T) {
	fk := newFake(t, map[string][]reply{"POST /evaluate": {
		{body: `{"results":[{"decision":"FORBID","reasons":[],"errors":[]}]}`},
		{body: `{"results":[{"decision":"FORBID","reasons":["policy0"],"errors":[]}]}`},
		{body: `{"results":[{"decision":"NOT_APPLICABLE","reasons":[],"errors":[]}]}`},
		{body: `{"results":[{"decision":"FORBID","reasons":[],"errors":[]}]}`},
	}})

	r := run(t, fk, append(checkArgs, "-o", "table")...)
	if r.err != nil || !strings.Contains(r.out, "FORBID (default deny)") || !strings.Contains(r.out, "the gateway decision log records NOT_APPLICABLE") {
		t.Fatalf("%v\n%s", r.err, r.out)
	}

	r = run(t, fk, checkArgs...)
	if res := arr(decodeOut(t, r)["results"]); len(res) != 1 || obj(res[0])["defaultDeny"] != nil {
		t.Fatalf("an explicit forbid is not a default deny: %s", r.out)
	}

	// NOT_APPLICABLE is a deny: --expect FORBID (and DENY) match it.
	r = run(t, fk, append(checkArgs, "--expect", "DENY")...)
	if r.err != nil || obj(arr(decodeOut(t, r)["results"])[0])["defaultDeny"] != true {
		t.Fatalf("%v %s", r.err, r.out)
	}

	if r = run(t, fk, append(checkArgs, "--expect", "PERMIT")...); r.err == nil {
		t.Fatal("a default deny matched --expect PERMIT")
	}
}
