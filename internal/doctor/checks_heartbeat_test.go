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
	"strconv"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/client"
)

func heartbeatReport(t *testing.T, f *fake) []Finding {
	t.Helper()

	return findings(run(t, f, Options{Only: []string{"AI-GW-001"}}), "AI-GW-001")
}

func TestHeartbeatFreshGatewaysPass(t *testing.T) {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) {
		return instancesJSON(testNow.Add(-2*time.Second), testNow.Add(-10*time.Second)), nil
	}

	fs := heartbeatReport(t, f)
	if len(fs) != 1 || fs[0].Status != StatusPass || !strings.Contains(fs[0].Message, "2 running gateways") {
		t.Fatalf("findings = %+v", fs)
	}
}

func TestHeartbeatStaleOrUnknownGatewayFails(t *testing.T) {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) {
		return []byte(`{"content":[` +
			`{"id":"gw0","state":"STARTED","last_heartbeat_at":` + ms(testNow.Add(-time.Second)) + `},` +
			`{"id":"gw1","state":"STARTED","last_heartbeat_at":` + ms(testNow.Add(-5*time.Minute)) + `},` +
			`{"id":"gw2","state":"UNKNOWN","last_heartbeat_at":` + ms(testNow.Add(-2*time.Second)) + `},` +
			`{"id":"gw3","state":"STOPPED","last_heartbeat_at":1}]}`), nil
	}

	fs := heartbeatReport(t, f)
	if len(fs) != 2 || fs[0].Status != StatusFail || fs[0].Severity != SeverityWarning {
		t.Fatalf("findings = %+v", fs)
	}

	ids := []string{fs[0].Resource.ID, fs[1].Resource.ID}
	if strings.Join(ids, ",") != "gw1,gw2" || fs[0].Evidence["gateway.heartbeatAgeSeconds"] != 300 {
		t.Fatalf("ids %v evidence %v", ids, fs[0].Evidence)
	}

	if fs[0].Remediation != "gctl apim instance list --include-stopped" {
		t.Fatalf("remediation = %q", fs[0].Remediation)
	}
}

func TestHeartbeatNoGatewayOrUnreadable(t *testing.T) {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return []byte(`{"content":[]}`), nil }

	if fs := heartbeatReport(t, f); len(fs) != 1 || fs[0].Status != StatusFail || fs[0].Evidence["gateways.running"] != 0 {
		t.Fatalf("no gateway: %+v", fs)
	}

	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return nil, &client.APIError{Status: 403} }
	if fs := heartbeatReport(t, f); len(fs) != 1 || fs[0].Status != StatusSkip {
		t.Fatalf("403: %+v", fs)
	}

	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return []byte(`not json`), nil }
	if fs := heartbeatReport(t, f); len(fs) != 1 || fs[0].Status != StatusSkip {
		t.Fatalf("unparsable: %+v", fs)
	}
}

func ms(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }
