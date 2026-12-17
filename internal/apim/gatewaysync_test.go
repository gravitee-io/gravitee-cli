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

package apim

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

var t0 = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func instancePageOf(items ...string) *PaginatedResponse {
	data := make([]json.RawMessage, 0, len(items))
	for _, it := range items {
		data = append(data, json.RawMessage(it))
	}

	return &PaginatedResponse{Data: data, Pagination: Pagination{Page: 1, PerPage: 100, PageCount: 1, TotalCount: len(items)}}
}

func gw(id, tags string, hb time.Time) string {
	return fmt.Sprintf(`{"id":%q,"hostname":"h-%s","tags":[%s],"last_heartbeat_at":%d}`, id, id, tags, hb.UnixMilli())
}

// clock is a fake Now/Sleep pair starting at t0.
func clock() (func() time.Time, func(time.Duration)) {
	now := t0

	return func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
}

func TestSyncWaitStates(t *testing.T) {
	for name, tc := range map[string]struct {
		apiTags  string
		pages    [][]string
		timeout  time.Duration
		want     bool
		reason   string
		statuses []string
	}{
		"synced after one poll": {`"aws"`, [][]string{{gw("a", `"aws"`, t0.Add(3*time.Second))}, {gw("a", `"aws"`, t0.Add(10*time.Second))}},
			time.Minute, true, "", []string{SyncSynced}},
		"untagged gateway serves all": {`"aws"`, [][]string{{gw("u", ``, t0.Add(11*time.Second)), gw("o", `"onprem"`, t0)}},
			time.Minute, true, "", []string{SyncSynced}},
		"untagged on tagged gateways": {``, [][]string{{gw("a", `"aws"`, t0)}}, time.Minute, false, "it has no sharding tag and every running gateway carries tags", nil},
		"none serves":                 {`"edge"`, [][]string{{gw("a", `"aws"`, t0)}}, time.Minute, false, "no running gateway deploys this API (its sharding tags are [edge])", nil},
		"stale":                       {`"aws"`, [][]string{{gw("a", `"aws"`, t0.Add(-time.Hour)), gw("b", `"aws"`, t0.Add(20*time.Second))}}, time.Minute, false, "1 gateway(s) that deploy this API have a stale heartbeat", []string{SyncStale, SyncSynced}},
		"timeout":                     {`"aws"`, [][]string{{gw("a", `"aws"`, t0)}}, 4 * time.Second, false, "1 gateway(s) showed no heartbeat 10s after the deployment within 4s", []string{SyncWaiting}},
	} {
		t.Run(name, func(t *testing.T) {
			n := 0
			svc := &MockService{
				GetAPIFunc: func(string) (json.RawMessage, error) { return json.RawMessage(`{"tags":[` + tc.apiTags + `]}`), nil },
				ListInstancesFunc: func(ListInstancesParams) (*PaginatedResponse, error) {
					p := tc.pages[min(n, len(tc.pages)-1)]
					n++

					return instancePageOf(p...), nil
				},
			}

			now, sleep := clock()
			rep := SyncWait{Now: now, Sleep: sleep, Timeout: tc.timeout}.Wait(svc, "api-1", t0)

			got := []string{}
			for _, g := range rep.Gateways {
				got = append(got, g.Status)
			}

			if rep.Confirmed != tc.want || !strings.Contains(rep.Reason, tc.reason) || (tc.statuses != nil && !slices.Equal(got, tc.statuses)) {
				t.Fatalf("report %+v (statuses %v)", rep, got)
			}
		})
	}
}

func TestSyncWaitReadErrors(t *testing.T) {
	boom := errors.New("boom")

	rep := SyncWait{}.Wait(&MockService{GetAPIFunc: func(string) (json.RawMessage, error) { return nil, boom }}, "a", t0)
	if rep.Confirmed || !strings.Contains(rep.Reason, "the API could not be read: boom") {
		t.Fatalf("%+v", rep)
	}

	rep = SyncWait{}.Wait(&MockService{GetAPIFunc: func(string) (json.RawMessage, error) { return json.RawMessage(`[`), nil }}, "a", t0)
	if rep.Confirmed || !strings.Contains(rep.Reason, "could not be read") {
		t.Fatalf("%+v", rep)
	}

	rep = SyncWait{}.Wait(&MockService{
		GetAPIFunc:        func(string) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
		ListInstancesFunc: func(ListInstancesParams) (*PaginatedResponse, error) { return nil, boom },
	}, "a", t0)
	if rep.Confirmed || !strings.Contains(rep.Reason, "the gateway instances could not be read") || rep.DeployedAt != "2026-12-16T12:00:00Z" {
		t.Fatalf("%+v", rep)
	}
}

func TestInstanceTimeAndHeartbeatAge(t *testing.T) {
	ms := t0.UnixMilli()

	for _, v := range []any{float64(ms), json.Number(fmt.Sprint(ms)), fmt.Sprint(ms), "2026-12-16T12:00:00Z"} {
		if got, ok := InstanceTime(v); !ok || !got.Equal(t0) {
			t.Errorf("%T %v → %v %v", v, v, got, ok)
		}
	}

	for _, v := range []any{nil, true, "yesterday", json.Number("x")} {
		if _, ok := InstanceTime(v); ok {
			t.Errorf("%v parsed", v)
		}
	}

	if age, ok := HeartbeatAge(map[string]any{"last_heartbeat_at": float64(ms)}, t0.Add(time.Minute)); !ok || age != time.Minute {
		t.Errorf("age %v %v", age, ok)
	}

	if _, ok := HeartbeatAge(map[string]any{}, t0); ok {
		t.Error("no heartbeat has an age")
	}
}

func TestUnknownGatewayTagsAndOrgTagKeys(t *testing.T) {
	insts := []map[string]any{
		{"id": "g1", "hostname": "a", "tags": []any{"aws", "!legacy", " "}},
		{"id": "g2", "tags": []any{"onprem", "t-x"}},
	}

	got := UnknownGatewayTags(insts, []string{"t-x", "onprem", "legacy"})
	if len(got) != 1 || !slices.Equal(got["a"], []string{"aws"}) {
		t.Fatalf("%v", got)
	}

	got = UnknownGatewayTags(insts, nil)
	if !slices.Equal(got["g2"], []string{"onprem", "t-x"}) {
		t.Fatalf("%v", got)
	}

	keys, err := OrgTagKeys(&MockService{ListTagsFunc: func() (json.RawMessage, error) {
		return json.RawMessage(`[{"id":"t1","key":"aws"}]`), nil
	}})
	if err != nil || !slices.Equal(keys, []string{"t1", "aws"}) {
		t.Fatalf("%v %v", keys, err)
	}

	if _, err := OrgTagKeys(&MockService{ListTagsFunc: func() (json.RawMessage, error) { return json.RawMessage(`{}`), nil }}); err == nil {
		t.Fatal("bad tag list parsed")
	}

	if _, err := OrgTagKeys(&MockService{}); err == nil {
		t.Fatal("no error from a failed read")
	}
}

func TestResolveTagKeys(t *testing.T) {
	svc := &MockService{ListTagsFunc: func() (json.RawMessage, error) {
		return json.RawMessage(`[{"id":"t1","key":"aws"},{"id":"t2","key":""}]`), nil
	}}

	keys, err := ResolveTagKeys(svc, []string{"t1", "aws", "t2"})
	if err != nil || !slices.Equal(keys, []string{"aws", "t2"}) {
		t.Fatalf("%v %v", keys, err)
	}

	if none, noErr := ResolveTagKeys(&MockService{}, nil); noErr != nil || len(none) != 0 {
		t.Fatalf("no refs: %v %v", none, noErr)
	}

	_, err = ResolveTagKeys(svc, []string{"eu"})
	if ce := clierr.Classify(err); ce.ExitCode() != 5 || !strings.Contains(ce.Hint, "gctl apim tag create eu") {
		t.Fatalf("unknown: %v", err)
	}

	if _, err := ResolveTagKeys(&MockService{}, []string{"x"}); err == nil {
		t.Fatal("failed read: no error")
	}

	bad := &MockService{ListTagsFunc: func() (json.RawMessage, error) { return json.RawMessage(`{`), nil }}
	if _, err := ResolveTagKeys(bad, []string{"x"}); err == nil {
		t.Fatal("bad list: no error")
	}
}

func TestSetAPITags(t *testing.T) {
	var sent json.RawMessage

	svc := &MockService{
		GetAPIWithETagFunc: func(string) (json.RawMessage, string, error) {
			return json.RawMessage(`{"id":"a","tags":["aws"],"n":12345678901234567}`), `"e1"`, nil
		},
		UpdateAPIIfMatchFunc: func(_ string, b json.RawMessage, etag string) (json.RawMessage, error) {
			if etag != `"e1"` {
				t.Errorf("etag %s", etag)
			}

			sent = b

			return b, nil
		},
	}

	if changed, err := SetAPITags(svc, "a", []string{"aws"}); err != nil || changed || sent != nil {
		t.Fatalf("unchanged: %v %v %s", changed, err, sent)
	}

	if changed, err := SetAPITags(svc, "a", []string{"onprem"}); err != nil || !changed ||
		!strings.Contains(string(sent), `"tags":["onprem"]`) || !strings.Contains(string(sent), "12345678901234567") {
		t.Fatalf("changed: %v %v %s", changed, err, sent)
	}

	svc.UpdateAPIIfMatchFunc = func(string, json.RawMessage, string) (json.RawMessage, error) {
		return nil, &client.APIError{Status: http.StatusPreconditionFailed}
	}

	if _, err := SetAPITags(svc, "a", []string{"x"}); clierr.Classify(err).ExitCode() != 6 {
		t.Fatalf("412: %v", err)
	}

	svc.UpdateAPIIfMatchFunc = func(string, json.RawMessage, string) (json.RawMessage, error) { return nil, errors.New("down") }
	if _, err := SetAPITags(svc, "a", []string{"x"}); err == nil || clierr.Classify(err).ExitCode() == 6 {
		t.Fatalf("other error: %v", err)
	}

	svc.GetAPIWithETagFunc = func(string) (json.RawMessage, string, error) { return json.RawMessage(`[`), "", nil }
	if _, err := SetAPITags(svc, "a", []string{"x"}); err == nil {
		t.Fatal("bad read parsed")
	}

	svc.GetAPIWithETagFunc = func(string) (json.RawMessage, string, error) { return nil, "", errors.New("gone") }
	if _, err := SetAPITags(svc, "a", []string{"x"}); err == nil {
		t.Fatal("failed read: no error")
	}
}
