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

package sharedpolicygroup

import (
	"bytes"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const crossGroup = `{"id":"` + gid + `","crossId":"cross-77","name":"common-headers","apiType":"PROXY","phase":"REQUEST","lifecycleState":"UNDEPLOYED","steps":[]}`

// Flow steps name a group by crossId; the help said "group id".
func TestCrossIDInHelpCreateAndGet(t *testing.T) {
	long := NewSharedPolicyGroupCmd(testutil.NewFactory(&testutil.NoOpClient).Factory).Long
	for _, want := range []string{"<group crossId>", "NOT its id", "skipped", "exits 2"} {
		if !strings.Contains(long, want) {
			t.Errorf("help lacks %q", want)
		}
	}

	tc, r := apimtest.Context(map[string][]apimtest.Reply{
		listQ: apimtest.OK(apimtest.Page()), "POST " + base: apimtest.OK(crossGroup), getG: apimtest.OK(crossGroup),
	}, "json")

	err := testutil.Execute(NewSharedPolicyGroupCmd(tc.Factory), "create", "--name", "common-headers", "--api-type", "PROXY",
		"--phase", "REQUEST", "-o", "json")
	if err != nil || len(r.Writes()) != 1 {
		t.Fatalf("create: %v %v", err, r.Writes())
	}

	errBuf, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	stderr := errBuf.String()
	if !strings.Contains(tc.Out.String(), `"crossId": "cross-77"`) || !strings.Contains(stderr, `"sharedPolicyGroupId": "<crossId>"`) {
		t.Errorf("create out %s stderr %s", tc.Out.String(), stderr)
	}

	out, _, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(crossGroup)}, "table", "get", gid)
	if err != nil || !strings.Contains(out, "crossId:        cross-77") {
		t.Errorf("get: %v %q", err, out)
	}
}
