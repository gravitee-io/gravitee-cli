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

package deployable_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai"
	"gravitee.io/gctl/internal/factory"
)

// R2-C4: audit is for any V4 API, and rollback --to points at the gctl
// commands that list the event ids (no raw management route).
func TestAuditAndRollbackHelp(t *testing.T) {
	tree := ai.NewAICmd(&factory.Factory{})

	long := func(path ...string) string {
		c, _, err := tree.Find(path)
		if err != nil {
			t.Fatal(err)
		}

		return c.Short + "\n" + c.Long
	}

	if audit := long("deployable", "audit"); !strings.Contains(audit, "any V4 API") || strings.Contains(audit, "an AI API") {
		t.Fatalf("audit help: %s", audit)
	}

	if rb := long("deployable", "rollback"); !strings.Contains(rb, "gctl apim api deployments <apiId>") ||
		!strings.Contains(rb, "gctl apim api events") || strings.Contains(rb, "…/apis/{apiId}/events") {
		t.Fatalf("rollback help: %s", rb)
	}
}
