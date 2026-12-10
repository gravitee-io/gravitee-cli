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

package audit

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/testutil"
)

func TestResolveRange(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ms := func(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }

	t.Run("since hours", func(t *testing.T) {
		o := &listOptions{since: "6h"}
		testutil.AssertNoError(t, o.resolveRange(now))
		if o.fromMillis != ms(now.Add(-6*time.Hour)) {
			t.Errorf("fromMillis = %s", o.fromMillis)
		}
	})

	t.Run("since days", func(t *testing.T) {
		o := &listOptions{since: "2d"}
		testutil.AssertNoError(t, o.resolveRange(now))
		if o.fromMillis != ms(now.Add(-48*time.Hour)) {
			t.Errorf("fromMillis = %s", o.fromMillis)
		}
	})

	t.Run("from and to", func(t *testing.T) {
		o := &listOptions{from: "2026-12-01T09:00:00Z", to: "1796920153421"}
		testutil.AssertNoError(t, o.resolveRange(now))
		if o.fromMillis != ms(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) || o.toMillis != "1796920153421" {
			t.Errorf("range = %s..%s", o.fromMillis, o.toMillis)
		}
	})

	t.Run("a date-only to covers the whole day", func(t *testing.T) {
		o := &listOptions{from: "2026-12-01", to: "2026-12-01"}
		testutil.AssertNoError(t, o.resolveRange(now))
		start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
		if o.fromMillis != ms(start) || o.toMillis != ms(start.AddDate(0, 0, 1).Add(-time.Millisecond)) {
			t.Errorf("range = %s..%s", o.fromMillis, o.toMillis)
		}
	})

	for _, bad := range []listOptions{{since: "6x"}, {since: "-1h"}, {since: "0d"}, {from: "yesterday"}, {to: "12/01/2026"}} {
		if err := bad.resolveRange(now); err == nil {
			t.Errorf("resolveRange(%+v) should fail", bad)
		}
	}
}

func TestListAuditsFilters(t *testing.T) {
	events := []json.RawMessage{
		json.RawMessage(`{"id":"a1","type":"MFA_CHALLENGE","accessPoint":{"id":"app-1","alternativeId":"web"},"actor":{"id":"u-1","alternativeId":"jdoe"},"outcome":{"status":"failure"},"timestamp":1796920153421}`),
		json.RawMessage(`{"id":"a2","type":"MFA_CHALLENGE","accessPoint":{"id":"app-2","alternativeId":"mobile","displayName":"Mobile App"},"actor":{"id":"u-1","alternativeId":"jdoe"}}`),
		json.RawMessage(`{"id":"a3","type":"USER_UPDATED","actor":{"id":"admin"},"target":{"id":"u-2","alternativeId":"asmith"}}`),
	}

	run := func(t *testing.T, args ...string) (string, am.ListAuditsParams) {
		t.Helper()
		tc := testutil.NewFactory(&testutil.NoOpClient)
		var got am.ListAuditsParams
		tc.Factory.SetAMService(&am.MockService{
			ListAuditsFunc: func(_ string, p am.ListAuditsParams) (*am.PaginatedResponse, error) {
				got = p
				return &am.PaginatedResponse{Data: events, TotalCount: len(events)}, nil
			},
		})
		err := testutil.Execute(NewAuditCmd(tc.Factory), append([]string{"--domain", "dom-1", "list"}, args...)...)
		testutil.AssertNoError(t, err)
		return tc.Out.String(), got
	}

	t.Run("client by client ID", func(t *testing.T) {
		out, p := run(t, "--client", "web", "--type", "MFA_CHALLENGE", "--since", "6h")
		if !strings.Contains(out, "a1") || strings.Contains(out, "a2") || strings.Contains(out, "a3") {
			t.Errorf("output = %s", out)
		}
		if p.Type != "MFA_CHALLENGE" || p.From == "" {
			t.Errorf("params = %+v, want the type and a from time sent to AM", p)
		}
	})

	t.Run("rejects paging flags with a filter", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		err := testutil.Execute(NewAuditCmd(tc.Factory), "--domain", "dom-1", "list", "--user", "jdoe", "--per-page", "5")
		testutil.AssertErrorContains(t, err, "do not apply with --user or --client")
	})

	t.Run("client by application ID", func(t *testing.T) {
		out, _ := run(t, "--client", "app-2")
		if !strings.Contains(out, "a2") || strings.Contains(out, "a1") {
			t.Errorf("output = %s", out)
		}
	})

	t.Run("client by application name", func(t *testing.T) {
		out, _ := run(t, "--client", "Mobile App")
		if !strings.Contains(out, "a2") || strings.Contains(out, "a1") {
			t.Errorf("output = %s", out)
		}
	})

	t.Run("user as actor or target, by ID or username", func(t *testing.T) {
		out, _ := run(t, "--user", "u-1")
		if !strings.Contains(out, "a1") || !strings.Contains(out, "a2") || strings.Contains(out, "a3") {
			t.Errorf("output = %s", out)
		}
		out, _ = run(t, "--user", "asmith")
		if !strings.Contains(out, "a3") || strings.Contains(out, "a1") {
			t.Errorf("output = %s", out)
		}
	})

	t.Run("status column reads the outcome", func(t *testing.T) {
		out, _ := run(t, "--client", "web")
		if !strings.Contains(out, "failure") {
			t.Errorf("output = %s", out)
		}
	})

	t.Run("json output holds only the matches", func(t *testing.T) {
		out, _ := run(t, "--user", "asmith", "-o", "json")
		var got []map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 {
			t.Fatalf("output = %s (%v)", out, err)
		}
	})

	t.Run("since and from conflict", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		err := testutil.Execute(NewAuditCmd(tc.Factory), "--domain", "dom-1", "list", "--since", "1h", "--from", "2026-12-01")
		testutil.AssertErrorContains(t, err, "none of the others can be")
	})
}
