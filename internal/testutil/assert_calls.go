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

package testutil

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// AssertNoCalls fails when the recording client saw any request at all, for
// commands that must refuse before touching the network (05 §4.2 Refusal).
func AssertNoCalls(t *testing.T, rec *client.RecordingClient) {
	t.Helper()

	if calls := rec.Calls(); len(calls) != 0 {
		t.Fatalf("expected zero HTTP calls, got %d: %s", len(calls), joinCalls(calls))
	}
}

// AssertOnlyReads fails when the recording client saw a non-GET request, for
// refusals that may read the state needed to build their plan.
func AssertOnlyReads(t *testing.T, rec *client.RecordingClient) {
	t.Helper()

	if m := rec.MutatingCalls(); len(m) != 0 {
		t.Fatalf("expected no mutating call, got %d: %s", len(m), joinCalls(m))
	}
}

// AssertCalls requires exactly this "METHOD path[?query]" sequence.
func AssertCalls(t *testing.T, rec *client.RecordingClient, want ...string) {
	t.Helper()

	calls := rec.Calls()
	got := make([]string, len(calls))

	for i, c := range calls {
		got[i] = c.String()
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls differ\n--- want\n%s\n--- got\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

func joinCalls(calls []client.Call) string {
	parts := make([]string, len(calls))
	for i, c := range calls {
		parts[i] = c.String()
	}

	return strings.Join(parts, ", ")
}
