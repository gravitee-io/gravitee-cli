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

package authz

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

// F5: a secret-shaped attribute reads back masked, so a re-run of bulk
// upsert re-sends the entity; the help says so.
func TestBulkUpsertHelpSaysMaskedAttributesAreResent(t *testing.T) {
	root := NewAuthzCmd(testutil.NewFactory(&testutil.NoOpClient).Factory)

	c, _, err := root.Find([]string{"entity", "bulk", "upsert"})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(c.Long, "always planned as a replace") || !strings.Contains(c.Long, "masked") {
		t.Fatalf("upsert --help: %s", c.Long)
	}
}
