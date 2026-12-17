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

package instance

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

// The HEARTBEAT column marks a STARTED instance whose heartbeat
// is older than --stale-after, and stderr names it.
func TestListHeartbeatColumnAndStaleHint(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	old := instanceNow
	instanceNow = func() time.Time { return now }

	t.Cleanup(func() { instanceNow = old })

	fresh := fmt.Sprintf(`{"id":"gw-f","hostname":"fresh","state":"STARTED","last_heartbeat_at":%d}`, now.Add(-3*time.Second).UnixMilli())
	late := fmt.Sprintf(`{"id":"gw-l","hostname":"late","state":"STARTED","last_heartbeat_at":%d}`, now.Add(-45*time.Second).UnixMilli())

	tc, _ := fake(t, map[string]func() ([]byte, error){
		base + "?includeStopped=true&page=0&size=10": body(pageOf(0, 3, fresh, late, gw2)),
	})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list", "--include-stopped"); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(tc.Out.String()), "\n")
	if len(lines) != 4 || !strings.HasSuffix(strings.TrimSpace(lines[1]), "ok") ||
		!strings.HasSuffix(strings.TrimSpace(lines[2]), "stale") || !strings.HasSuffix(strings.TrimSpace(lines[3]), "-") {
		t.Fatalf("table:\n%s", tc.Out.String())
	}

	if e := errOut(tc); !strings.Contains(e, "Hint: 1 STARTED instance(s) sent no heartbeat for over 30s (late)") {
		t.Fatalf("stderr %q", e)
	}

	// A wider threshold: nothing is stale (--all path).
	tc, _ = fake(t, map[string]func() ([]byte, error){
		base + "?includeStopped=false&page=0&size=10": body(pageOf(0, 2, fresh, late)),
	})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list", "--all", "--stale-after", "1m"); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(tc.Out.String(), "stale") || strings.Contains(errOut(tc), "heartbeat") {
		t.Fatalf("out %q, stderr %q", tc.Out.String(), errOut(tc))
	}

	tc, calls := fake(t, nil)
	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list", "--stale-after", "0s"); clierr.Classify(err).ExitCode() != 2 || len(*calls) != 0 {
		t.Fatalf("--stale-after 0: %v", err)
	}
}
