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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

// Create and update carry worked EL conditions and say that a
// condition that does not evaluate skips its step; deploy explains the
// gateway sync.
func TestHelpCarriesConditionsAndGatewaySync(t *testing.T) {
	tc := testutil.NewFactory(&testutil.NoOpClient)

	for name, long := range map[string]string{
		"create": newCreateCmd(tc.Factory).Long,
		"update": newUpdateCmd(tc.Factory).Long,
	} {
		for _, want := range []string{"#context.attributes['jwt.claims']['iss'] != ", "#request.method.toString()",
			"skips its step without any error", "matches '(^|.* )orders:write( .*|$)'"} {
			if !strings.Contains(long, want) {
				t.Errorf("%s --help lacks %q", name, want)
			}
		}
	}

	for _, want := range []string{"--wait-gateways", "next sync", "not proof"} {
		if !strings.Contains(newDeployCmd(tc.Factory).Long, want) {
			t.Errorf("deploy --help lacks %q", want)
		}
	}
}
