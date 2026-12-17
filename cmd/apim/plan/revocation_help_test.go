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

// F3: the JWT notes agree with the plugin schema (revocationCheck is a
// revocation-list check, not AM revocation) and wrap at 80 columns.
func TestCreateHelpJWTRevocationIsConsistentAndWrapped(t *testing.T) {
	long := newCreateCmd(testutil.NewFactory(&testutil.NoOpClient).Factory).Long

	for _, want := range []string{"revocationCheck, off by default", "on a revocation list",
		"cannot see revocation by AM", "reads only the revocation list it is configured with"} {
		if !strings.Contains(long, want) {
			t.Errorf("plan create --help lacks %q", want)
		}
	}

	notes := long[strings.Index(long, "Security notes:"):]
	for _, line := range strings.Split(notes, "\n") {
		if len(line) > 80 {
			t.Errorf("security note line over 80 columns (%d): %q", len(line), line)
		}
	}
}
