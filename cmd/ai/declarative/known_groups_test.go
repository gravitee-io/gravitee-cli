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

package declarative

import (
	"encoding/json"
	"errors"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/testutil"
)

const (
	groupDoc = "kind: AuthzEntity\nhrid: acme-support\nentityId: acme-support\nentityType: Group\n"
	namedDoc = "kind: AuthzPolicy\nhrid: acme-tools\nname: acme-tools\n" +
		"policyText: \"permit(principal in Group::\\\"acme-support\\\", action, resource == MCPTool::\\\"read_status\\\");\"\n"
)

// GAPL-001 in apply: a policy may name a group its own files define or the
// server holds (an `ai export --all` applies again); any other readable id
// stops the plan, also when the groups cannot be read.
func TestApplyPolicyNamingAGroup(t *testing.T) {
	policy := map[string]string{"policy.yaml": namedDoc}
	bundle := map[string]string{"group.yaml": groupDoc, "policy.yaml": namedDoc}

	for name, c := range map[string]struct {
		files  map[string]string
		stored string
		err    error
		want   clierr.Code
		reads  int
	}{
		"in the files":  {files: bundle, want: clierr.CodeOK},
		"on the server": {files: policy, stored: `{"entityId":"acme-support"}`, want: clierr.CodeOK, reads: 1},
		"unknown":       {files: policy, stored: `{"entityId":"other"}`, want: clierr.CodeInvalid, reads: 1},
		"unreadable":    {files: policy, err: errors.New("403"), want: clierr.CodeInvalid, reads: 1},
	} {
		reads := 0

		r := runCmd(t, newStore().client(), "json", func(tc *testutil.TestContext) {
			m, _ := tc.Factory.AI().(*gamma.MockService)
			m.ListAuthzEntitiesFunc = func(_ gamma.ListOpts, f gamma.AuthzEntityFilter) (gamma.Page, error) {
				reads++

				if f.EntityType != "Group" {
					t.Errorf("%s: listed %q, want the groups only", name, f.EntityType)
				}

				return gamma.Page{Items: []json.RawMessage{json.RawMessage(c.stored)}}, c.err
			}
		}, "apply", "-f", writeFiles(t, c.files), "--dry-run")

		if r.code() != c.want || reads != c.reads || len(r.mutating()) != 0 && c.want != clierr.CodeOK {
			t.Errorf("%s: code %v (want %v), %d group reads, err %v", name, r.code(), c.want, reads, r.err)
		}
	}
}
