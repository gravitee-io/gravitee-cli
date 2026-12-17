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

package plan

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

// The JWT leeway, the revocation route and the MTLS
// truststore need are stated where plans are created.
func TestCreateHelpStatesLeewayRevocationAndTruststore(t *testing.T) {
	long := newCreateCmd(testutil.NewFactory(&testutil.NoOpClient).Factory).Long

	for _, want := range []string{"fixed 60 s", "clock skew", "issuer or audience", "OAUTH2 plan", "introspection",
		"cannot see revocation", "truststore", "expired certificate is accepted"} {
		if !strings.Contains(long, want) {
			t.Errorf("plan create --help lacks %q", want)
		}
	}
}
