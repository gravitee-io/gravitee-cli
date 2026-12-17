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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/redact"
)

// w1AssertGatewaysReported recomputes AI-DEPLOY-003 from raw reads (RR-C3):
// the STARTED gateway instances, the PUBLISH_API platform events since the
// oldest heartbeat and the deployed AI APIs. The APIs the CLI reports must
// equal the APIs whose latest deployment (older than one minute) is newer
// than a running gateway's last heartbeat; on a pass the message must name
// the raw count of running gateways.
func w1AssertGatewaysReported(t *testing.T, rep w1Report, start time.Time) {
	t.Helper()

	var inst struct {
		Content []struct {
			State         string `json:"state"`
			LastHeartbeat int64  `json:"last_heartbeat_at"`
		} `json:"content"`
	}

	w1RawJSON(t, v1Base()+"/instances?includeStopped=false&page=0&size=100", &inst)

	var beats []int64

	for _, i := range inst.Content {
		if i.State == "STARTED" {
			beats = append(beats, i.LastHeartbeat)
		}
	}

	if len(beats) == 0 {
		t.Fatal("control: the stack has no running gateway")
	}

	oldest := beats[0]
	for _, b := range beats {
		oldest = min(oldest, b)
	}

	latest := w1RawLatestDeployments(t, oldest, time.Now().UnixMilli())

	deployed := map[string]bool{}
	for _, a := range w1RawAIAPIs(t) {
		deployed[fmt.Sprint(a["id"])] = true
	}

	for _, id := range w1RawUndeployed(t) {
		delete(deployed, id)
	}

	var want []string

	for id, at := range latest {
		if !deployed[id] || start.Sub(time.UnixMilli(at)) < time.Minute {
			continue
		}

		for _, b := range beats {
			if b < at {
				want = append(want, id)

				break
			}
		}
	}

	got := w1GatewayFindings(t, rep, len(beats))

	sort.Strings(got)
	sort.Strings(want)

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("AI-DEPLOY-003 reports %v, the raw reads give %v", got, want)
	}

	w1AssertEventShapeSurvivesRedaction(t)
	t.Logf("W1.3 AI-DEPLOY-003: %d running gateway(s), %d API(s) deployed since the oldest heartbeat, %d stale", len(beats), len(latest), len(want))
}

// w1GatewayFindings returns the non-transient API ids AI-DEPLOY-003 fails
// on, and checks a pass names the raw count of running gateways.
func w1GatewayFindings(t *testing.T, rep w1Report, running int) []string {
	t.Helper()

	var got []string

	for _, f := range rep.Checks {
		if f.ID != "AI-DEPLOY-003" {
			continue
		}

		switch f.Status {
		case "fail":
			if f.Severity != "warning" || f.Resource == nil {
				t.Fatalf("AI-DEPLOY-003 finding %+v", f)
			}

			if !w1Transient(f.Resource.Name) {
				got = append(got, f.Resource.ID)
			}
		case "pass":
			if !strings.HasPrefix(f.Message, strconv.Itoa(running)+" running gateway") {
				t.Fatalf("AI-DEPLOY-003 pass message %q, raw running gateways %d", f.Message, running)
			}
		default:
			t.Fatalf("AI-DEPLOY-003 status %q: %s", f.Status, f.Message)
		}
	}

	return got
}

// w1RawLatestDeployments pages the raw PUBLISH_API platform events between
// from and to and keeps the newest created_at per api_id.
func w1RawLatestDeployments(t *testing.T, from, to int64) map[string]int64 {
	t.Helper()

	out := map[string]int64{}

	for page := range 50 {
		var p struct {
			Content []struct {
				Properties map[string]any `json:"properties"`
				CreatedAt  int64          `json:"created_at"`
			} `json:"content"`
			TotalElements int `json:"totalElements"`
		}

		q := url.Values{}
		q.Set("type", "PUBLISH_API")
		q.Set("from", strconv.FormatInt(from, 10))
		q.Set("to", strconv.FormatInt(to, 10))
		q.Set("page", strconv.Itoa(page))
		q.Set("size", "100")
		w1RawJSON(t, v1Base()+"/platform/events?"+q.Encode(), &p)

		for _, ev := range p.Content {
			id, _ := ev.Properties["api_id"].(string)
			if id != "" && ev.CreatedAt > out[id] {
				out[id] = ev.CreatedAt
			}
		}

		if len(p.Content) == 0 || (page+1)*100 >= p.TotalElements {
			break
		}
	}

	return out
}

// w1AssertEventShapeSurvivesRedaction is the control for the event source
// AI-DEPLOY-003 reads: over the last 90 days of PUBLISH_API platform events,
// the (api_id, deployment_number, created_at) triples are the same before and
// after internal/redact (the gamma service redacts every body), and the newest
// event's deployment number equals the newest PUBLISH_API event of the v2
// per-API events route (the source of `gctl apim api deployments`).
func w1AssertEventShapeSurvivesRedaction(t *testing.T) {
	t.Helper()

	now := time.Now().UnixMilli()
	q := url.Values{}
	q.Set("type", "PUBLISH_API")
	q.Set("from", strconv.FormatInt(now-90*24*time.Hour.Milliseconds(), 10))
	q.Set("to", strconv.FormatInt(now, 10))
	q.Set("page", "0")
	q.Set("size", "100")

	status, raw := rawGet(t, v1Base()+"/platform/events?"+q.Encode())
	if status != http.StatusOK {
		t.Fatalf("control: platform events %d", status)
	}

	red, err := redact.JSON(raw)
	if err != nil {
		t.Fatalf("redact: %v", err)
	}

	before, after := w1EventTriples(t, raw), w1EventTriples(t, red)
	if len(before) == 0 {
		t.Skip("pending S#: no PUBLISH_API event in the last 90 days")
	}

	if strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("redaction changed the event fields AI-DEPLOY-003 reads")
	}

	// Newest first; an API deleted since its deployment (another run's
	// object) has no v2 events any more (404, or 200 with no data): try the
	// next one.
	sort.Sort(sort.Reverse(sort.StringSlice(before)))

	for _, tr := range before[:min(len(before), 10)] {
		parts := strings.Split(tr, "|")

		status, body := rawGet(t, v2Base+"/apis/"+url.PathEscape(parts[1])+"/events?types=PUBLISH_API&page=1&perPage=1")
		if status == http.StatusNotFound {
			continue
		}

		var v2 struct {
			Data []struct {
				Properties map[string]string `json:"properties"`
			} `json:"data"`
		}

		if status != http.StatusOK || json.Unmarshal(body, &v2) != nil {
			t.Fatalf("control: v2 events of an API: %d", status)
		}

		// The v2 route answers 200 with no data for an API id it does not
		// hold (live 4.14.3, all-zero id control): a deleted API, try the next.
		if len(v2.Data) == 0 {
			continue
		}

		if v2.Data[0].Properties["DEPLOYMENT_NUMBER"] != parts[2] {
			t.Fatalf("control: platform event deployment #%s, v2 events %v", parts[2], v2.Data)
		}

		return
	}

	t.Fatal("control: none of the 10 newest deployed APIs has v2 events")
}

// w1EventTriples returns "created_at|api_id|deployment_number" per event.
func w1EventTriples(t *testing.T, body []byte) []string {
	t.Helper()

	var p struct {
		Content []struct {
			Properties map[string]any `json:"properties"`
			CreatedAt  int64          `json:"created_at"`
		} `json:"content"`
	}

	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("platform events: not JSON")
	}

	out := make([]string, 0, len(p.Content))
	for _, ev := range p.Content {
		out = append(out, fmt.Sprintf("%015d|%v|%v", ev.CreatedAt, ev.Properties["api_id"], ev.Properties["deployment_number"]))
	}

	return out
}
