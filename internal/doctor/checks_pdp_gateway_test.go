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
	"errors"
	"strings"
	"testing"
)

const gwInstances = `{"content":[` +
	`{"event":"11111111-1111-4111-8111-111111111111","id":"gw-on","hostname":"on","state":"STARTED"},` +
	`{"event":"22222222-2222-4222-8222-222222222222","id":"gw-off","hostname":"off","state":"STARTED"},` +
	`{"event":"33333333-3333-4333-8333-333333333333","id":"gw-stopped","hostname":"st","state":"STOPPED"},` +
	`{"event":"44444444-4444-4444-8444-444444444444","id":"gw-noplugins","hostname":"np","state":"STARTED"},` +
	`{"event":"55555555-5555-4555-8555-555555555555","id":"gw-err","hostname":"er","state":"STARTED"},` +
	`{"id":"gw-noevent","state":"STARTED"}]}`

func pdpGatewayFake() *fake {
	f := healthy()
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return []byte(gwInstances), nil }
	f.DoctorGatewayInstanceFunc = func(event string) ([]byte, error) {
		switch event {
		case "11111111-1111-4111-8111-111111111111":
			return []byte(`{"plugins":[{"id":"heartbeat"},{"id":"service-authz-pdp"}]}`), nil
		case "22222222-2222-4222-8222-222222222222":
			return []byte(`{"plugins":[{"id":"heartbeat"},{"id":"mcp-proxy"}]}`), nil
		case "44444444-4444-4444-8444-444444444444":
			return []byte(`{"plugins":[]}`), nil
		}

		return nil, errors.New("boom")
	}

	return f
}

// FB-35: no PDP -> the remediation creates one (not a read).
func TestNoPDPRemediationCreatesOne(t *testing.T) {
	f := healthy()
	f.DoctorPDPsFunc = func() ([]byte, error) { return []byte(`[]`), nil }

	fs := findings(run(t, f, Options{Only: []string{"AI-AUTHZ-001"}}), "AI-AUTHZ-001")
	if len(fs) != 1 || fs[0].Status != StatusFail {
		t.Fatalf("findings = %+v", fs)
	}

	if fs[0].Remediation != "gctl ai authz pdp create --name default --target-pdp-id default" {
		t.Fatalf("remediation = %q", fs[0].Remediation)
	}

	if !strings.Contains(fs[0].Message, "not enforced") {
		t.Fatalf("message = %q", fs[0].Message)
	}
}

// FB-35: a running gateway whose plugins lack the PDP service is a warning
// naming gravitee_gamma_enabled; gateways with the plugin, stopped ones,
// unknown plugin lists and unreadable details give nothing.
func TestGatewayWithoutPDPServiceIsWarned(t *testing.T) {
	r := run(t, pdpGatewayFake(), Options{Only: []string{"AI-AUTHZ-001"}})

	fs := findings(r, "AI-AUTHZ-001")
	if len(fs) != 1 || fs[0].Status != StatusFail || fs[0].Severity != SeverityWarning || r.Summary.Failed {
		t.Fatalf("findings = %+v", fs)
	}

	if fs[0].Resource == nil || fs[0].Resource.ID != "gw-off" || !strings.Contains(fs[0].Message, "gravitee_gamma_enabled=true") {
		t.Fatalf("finding = %+v", fs[0])
	}

	if fs[0].Remediation != "gctl apim instance get 22222222-2222-4222-8222-222222222222" {
		t.Fatalf("remediation = %q", fs[0].Remediation)
	}
}

// Unreadable or unparsable instance lists leave the PDP verdict alone.
func TestGatewayPDPPartIsBestEffort(t *testing.T) {
	for name, data := range map[string]struct {
		body []byte
		err  error
	}{
		"error":    {err: errors.New("boom")},
		"not json": {body: []byte(`[`)},
	} {
		t.Run(name, func(t *testing.T) {
			f := healthy()
			f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return data.body, data.err }

			fs := findings(run(t, f, Options{Only: []string{"AI-AUTHZ-001"}}), "AI-AUTHZ-001")
			if len(fs) != 1 || fs[0].Status != StatusPass {
				t.Fatalf("findings = %+v", fs)
			}
		})
	}

	f := pdpGatewayFake()
	f.DoctorGatewayInstanceFunc = func(string) ([]byte, error) { return []byte(`{"plugins":[{"id":"service-authz-pdp"}]}`), nil }

	if fs := findings(run(t, f, Options{Only: []string{"AI-AUTHZ-001"}}), "AI-AUTHZ-001"); len(fs) != 1 || fs[0].Status != StatusPass {
		t.Fatalf("all gateways run the PDP: %+v", fs)
	}
}
