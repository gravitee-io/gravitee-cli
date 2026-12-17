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

package doctor

import (
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/gamma"
)

func gatewayReport(t *testing.T, f *fake) []Finding {
	t.Helper()

	return findings(run(t, f, Options{Only: []string{"AI-DEPLOY-003"}}), "AI-DEPLOY-003")
}

// A gateway whose last heartbeat is older than the latest deployment of an
// API is reported once per API, with counts and a deployments remediation.
func TestStaleGatewayIsReportedPerDeployedAPI(t *testing.T) {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) {
		return instancesJSON(testNow.Add(-time.Second), testNow.Add(-3*time.Hour), testNow.Add(-4*time.Hour)), nil
	}
	f.DoctorPublishEventsFunc = func(int64, int64, int) ([]byte, error) {
		return eventsJSON(publishAt("api1", "2", testNow.Add(-2*time.Hour)), publishAt("api1", "3", testNow.Add(-time.Hour)),
			publishAt("not-an-ai-api", "9", testNow.Add(-time.Hour))), nil
	}

	fs := gatewayReport(t, f)
	if len(fs) != 1 || fs[0].Status != StatusFail || fs[0].Resource == nil || fs[0].Resource.ID != "api1" {
		t.Fatalf("findings = %+v, want one failure on api1", fs)
	}

	if !strings.Contains(fs[0].Message, "2 running gateways have not reported since deployment #3") {
		t.Fatalf("message = %q", fs[0].Message)
	}

	if fs[0].Evidence["gateways.stale"] != 2 || fs[0].Evidence["gateways.reportedSinceDeployment"] != false {
		t.Fatalf("evidence = %v", fs[0].Evidence)
	}

	if fs[0].Remediation != "gctl apim api deployments api1" {
		t.Fatalf("remediation = %q", fs[0].Remediation)
	}
}

// A deployment younger than SyncGrace is not judged: the gateways sync
// every 5 seconds and may not have reported yet.
func TestFreshDeploymentIsNotJudged(t *testing.T) {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return instancesJSON(testNow.Add(-time.Hour)), nil }
	f.DoctorPublishEventsFunc = func(int64, int64, int) ([]byte, error) {
		return eventsJSON(publishAt("api1", "4", testNow.Add(-SyncGrace/2))), nil
	}

	if fs := gatewayReport(t, f); len(fs) != 1 || fs[0].Status != StatusPass {
		t.Fatalf("findings = %+v, want a pass", fs)
	}
}

// Without a running gateway nothing deployed reaches traffic.
func TestNoRunningGatewayFails(t *testing.T) {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) {
		return []byte(`{"content":[{"id":"gw","state":"STOPPED","last_heartbeat_at":1}],"totalElements":1}`), nil
	}
	f.DoctorPublishEventsFunc = func(int64, int64, int) ([]byte, error) { panic("no event read without a gateway") }

	fs := gatewayReport(t, f)
	if len(fs) != 1 || fs[0].Status != StatusFail || fs[0].Remediation != "gctl apim instance list --include-stopped" ||
		fs[0].Evidence["gateways.running"] != 0 {
		t.Fatalf("findings = %+v", fs)
	}
}

// An undeployed or unreadable API is AI-DEPLOY-001's, not this check's.
func TestUndeployedAPIIsLeftToDeploy001(t *testing.T) {
	f := healthy()
	f.DeploymentStateFunc = func(string) (string, error) { return "NEED_REDEPLOY", nil }
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return instancesJSON(testNow.Add(-5 * time.Hour)), nil }

	fs := gatewayReport(t, f)
	if len(fs) != 1 || fs[0].Status != StatusPass || !strings.Contains(fs[0].Message, "(0 APIs checked)") {
		t.Fatalf("findings = %+v", fs)
	}
}

// The events window starts at the oldest heartbeat, pages are read until
// the total is reached, and the newest event per API wins whatever the order.
func TestEventsArePagedFromTheOldestHeartbeat(t *testing.T) {
	oldest := testNow.Add(-3 * time.Hour)

	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return instancesJSON(testNow, oldest), nil }

	var pages []int

	f.DoctorPublishEventsFunc = func(from, to int64, page int) ([]byte, error) {
		if from != oldest.UnixMilli() || to != testNow.UnixMilli() {
			t.Errorf("window = %d..%d", from, to)
		}

		pages = append(pages, page)

		items := make([]string, 0, gamma.DoctorEventPageSize)
		for range gamma.DoctorEventPageSize {
			items = append(items, publishAt("api2", "1", testNow.Add(-4*time.Hour)))
		}

		if page == 1 {
			items = []string{publishAt("api2", "x", testNow.Add(-2*time.Hour))}
		}

		return []byte(`{"content":[` + strings.Join(items, ",") + `],"totalElements":` +
			`101}`), nil
	}

	fs := gatewayReport(t, f)
	if len(pages) != 2 || pages[0] != 0 || pages[1] != 1 {
		t.Fatalf("pages read = %v, want [0 1]", pages)
	}

	if len(fs) != 1 || fs[0].Status != StatusFail || fs[0].Resource.ID != "api2" ||
		!strings.Contains(fs[0].Message, "deployment #?") {
		t.Fatalf("findings = %+v", fs)
	}
}

// A read the check needs that fails is a skip, never a failure.
func TestGatewayCheckSkipsOnUnreadableData(t *testing.T) {
	for name, breakIt := range map[string]func(f *fake){
		"events 404": func(f *fake) {
			f.DoctorPublishEventsFunc = func(int64, int64, int) ([]byte, error) { return nil, apiErr(404) }
		},
		"events not json": func(f *fake) {
			f.DoctorPublishEventsFunc = func(int64, int64, int) ([]byte, error) { return []byte(`[`), nil }
		},
		"instances not json": func(f *fake) { f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return []byte(`nope`), nil } },
		"list 500":           func(f *fake) { f.ListAIAPIsFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(500) } },
	} {
		t.Run(name, func(t *testing.T) {
			f := healthy()
			breakIt(f)

			if fs := gatewayReport(t, f); len(fs) != 1 || fs[0].Status != StatusSkip {
				t.Fatalf("findings = %+v, want one skip", fs)
			}
		})
	}
}

// Without the discovery reads the check skips.
func TestGatewayCheckWithoutDiscoveryExtSkips(t *testing.T) {
	f := healthy()

	fs := findings(run(t, f.MockService, Options{Only: []string{"AI-DEPLOY-003"}}), "AI-DEPLOY-003")
	if len(fs) != 1 || fs[0].Status != StatusSkip {
		t.Fatalf("findings = %+v", fs)
	}
}
