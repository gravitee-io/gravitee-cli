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

package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const (
	spgList  = "GET " + v2 + "/shared-policy-groups?page=1&perPage=100"
	spgPage  = `{"data":[{"id":"g-id","crossId":"g-cross","name":"baseline"}],"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":1,"pageItemsCount":1}}`
	updateP  = "PUT " + v2 + "/apis/api-1"
	spgStepT = `{"name":"w","definitionVersion":"V4","type":"PROXY","flows":[{"request":[` +
		`{"name":"baseline","policy":"shared-policy-group-policy","enabled":true,"configuration":{"sharedPolicyGroupId":"%s"}}]}]}`
)

func spgDoc(t *testing.T, ref string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "api.json")
	if err := os.WriteFile(p, []byte(strings.Replace(spgStepT, "%s", ref, 1)), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// A step naming the group by its id was accepted and then skipped
// on every call by the gateway, which looks groups up by crossId.
func TestCreateAndUpdateCheckSharedPolicyGroupSteps(t *testing.T) {
	for _, c := range []struct {
		ref  string
		exit int
		want string
	}{
		{"g-id", 2, "error.details.crossId"},
		{"nope", 5, "shared-policy-group list"},
	} {
		tc, r := newTC(t, map[string][]reply{spgList: ok(spgPage)}, "json")
		err := testutil.Execute(newCreateCmd(tc.Factory), "-f", spgDoc(t, c.ref))

		if exitCode(err) != c.exit || len(writes(r)) != 0 || !strings.Contains(hintOf(err), c.want) {
			t.Errorf("create %s: exit %d, writes %v, err %v", c.ref, exitCode(err), writes(r), err)
		}

		tc, r = newTC(t, map[string][]reply{spgList: ok(spgPage)}, "json")
		err = testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", spgDoc(t, c.ref))

		if exitCode(err) != c.exit || len(writes(r)) != 0 {
			t.Errorf("update %s: exit %d, writes %v", c.ref, exitCode(err), writes(r))
		}
	}

	// The crossId passes; the write is sent.
	tc, r := newTC(t, map[string][]reply{spgList: ok(spgPage), createP: ok(`{"id":"api-9","name":"w"}`), instancesQ: ok(gwPage(0))}, "json")
	if err := testutil.Execute(newCreateCmd(tc.Factory), "-f", spgDoc(t, "g-cross")); err != nil || len(writes(r)) != 1 {
		t.Fatalf("crossId create: %v, writes %v", err, writes(r))
	}

	tc, r = newTC(t, map[string][]reply{spgList: ok(spgPage), updateP: ok(`{"id":"api-1","name":"w"}`)}, "json")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", spgDoc(t, "g-cross")); err != nil || len(writes(r)) != 1 {
		t.Fatalf("crossId update: %v, writes %v", err, writes(r))
	}
}

func hintOf(err error) string {
	return clierr.Classify(err).Hint
}
