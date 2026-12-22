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
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/testutil"
)

var testNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

// fake is the doctor's test service: the gamma mock plus the discovery
// reads.
type fake struct {
	*gamma.MockService
	gamma.MockDiscoveryExt
}

func apiErr(status int) error { return client.MapHTTPError(status, nil) }

const (
	pepOK    = `{"policy":"authz-pep","configuration":{"noSnapshotPolicy":"DENY","agentIdentityResolution":true,"subjectType":"User"}}`
	detailOK = `{"flows":[{"request":[` + pepOK + `]}],"analytics":{"logging":{"content":{"payload":false}}}}`
)

// healthy returns a service on which every check passes.
func healthy() *fake {
	modules := map[string]string{"apim": "4.14.3", "aim": "6.0.0", "authz": "3.25.3", "edge": "3.0.1"}
	apis := []json.RawMessage{
		json.RawMessage(`{"id":"api1","name":"mcp one","type":"MCP_PROXY","analytics":{"logging":{"content":{"payload":true}}}}`),
		json.RawMessage(`{"id":"api2","name":"llm two","type":"LLM_PROXY"}`),
	}

	f := &fake{MockService: &gamma.MockService{}}
	f.CapabilitiesFunc = func() (*gamma.Capabilities, error) {
		return &gamma.Capabilities{Modules: modules, APIM: "4.14.3", Verified: gamma.IsVerified(modules)}, nil
	}
	f.CurrentUserFunc = func() ([]byte, error) { return []byte(`{"id":"u1"}`), nil }
	f.ListAIAPIsFunc = func() (gamma.Page, error) { return gamma.Page{Items: apis, TotalCount: len(apis)}, nil }
	f.DeploymentStateFunc = func(string) (string, error) { return Deployed, nil }
	f.APIDefinitionFunc = func(string) ([]byte, error) { return []byte(detailOK), nil }
	f.APIPlansFunc = func(string) ([]byte, error) {
		return []byte(`{"data":[{"status":"PUBLISHED","security":{"type":"JWT"}},{"status":"PUBLISHED","security":{"type":"KEY_LESS"}}]}`), nil
	}
	f.DoctorPDPsFunc = func() ([]byte, error) { return []byte(`[{"id":"pdp1","name":"default","status":"PUBLISHED"}]`), nil }
	f.DoctorPoliciesFunc = func() (gamma.Page, error) {
		return gamma.Page{Items: []json.RawMessage{json.RawMessage(`{"id":"pol1","status":"DEPLOYED","policyText":"permit(principal, action, resource) when { context.agent == AgentIdentity::\"a\" };"}`)}}, nil
	}
	f.DoctorUsersSyncFunc = func() ([]byte, error) {
		return []byte(fmt.Sprintf(`{"status":"SUCCESS","completedAt":%d.5}`, testNow.Add(-time.Hour).Unix())), nil
	}
	f.DoctorMCPProxyFunc = func(string) ([]byte, error) { return []byte(`{"fgaEnabled":false}`), nil }
	f.DoctorLLMProxiesFunc = func() (gamma.Page, error) {
		return gamma.Page{Items: []json.RawMessage{json.RawMessage(`{"id":"api2"}`)}}, nil
	}
	f.EdgeValidationFunc = func() ([]byte, error) {
		return []byte(`{"apps":[{"name":"a","routes":[{"path":"/v1","outcomes":[{"id":"c1","severity":"FAIL","status":"MET"}]}]}]}`), nil
	}
	f.EdgeDaemonAuthFunc = func() ([]byte, error) { return []byte(`{"methods":{"mtls":true,"keyless":false}}`), nil }
	f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return instancesJSON(testNow.Add(-2 * time.Second)), nil }
	f.DoctorPublishEventsFunc = func(int64, int64, int) ([]byte, error) {
		return eventsJSON(publishAt("api1", "3", testNow.Add(-time.Hour))), nil
	}

	return f
}

// instancesJSON is a v1 instance page with one STARTED gateway per heartbeat.
func instancesJSON(heartbeats ...time.Time) []byte {
	items := make([]string, 0, len(heartbeats))
	for i, hb := range heartbeats {
		items = append(items, fmt.Sprintf(`{"id":"gw%d","hostname":"h%d","state":"STARTED","last_heartbeat_at":%d}`, i, i, hb.UnixMilli()))
	}

	return []byte(`{"content":[` + strings.Join(items, ",") + `],"pageNumber":0,"totalElements":` + fmt.Sprint(len(items)) + `}`)
}

// publishAt is one v1 PUBLISH_API platform event.
func publishAt(apiID, number string, at time.Time) string {
	return fmt.Sprintf(`{"id":"ev-%s-%s","type":"PUBLISH_API","properties":{"api_id":%q,"deployment_number":%q,"api_name":"n"},"created_at":%d}`,
		apiID, number, apiID, number, at.UnixMilli())
}

func eventsJSON(events ...string) []byte {
	return []byte(`{"content":[` + strings.Join(events, ",") + `],"pageNumber":0,"totalElements":` + fmt.Sprint(len(events)) + `}`)
}

func run(t *testing.T, svc gamma.Service, opts Options) Report {
	t.Helper()

	opts.Now = func() time.Time { return testNow }

	r, err := Run(svc, opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	return r
}

func findings(r Report, id string) []Finding {
	var out []Finding

	for _, f := range r.Checks {
		if f.ID == id {
			out = append(out, f)
		}
	}

	return out
}

func statusOf(t *testing.T, r Report, id string) string {
	t.Helper()

	fs := findings(r, id)
	if len(fs) == 0 {
		t.Fatalf("no finding for %s", id)
	}

	worst := StatusPass

	for _, f := range fs {
		if f.Status == StatusFail || (f.Status == StatusSkip && worst == StatusPass) {
			worst = f.Status
		}
	}

	return worst
}

func TestEveryCheckPassesOnAHealthyStack(t *testing.T) {
	r := run(t, healthy(), Options{})

	for _, c := range Checks() {
		if s := statusOf(t, r, c.ID); s != StatusPass {
			t.Errorf("%s = %s, want pass: %+v", c.ID, s, findings(r, c.ID))
		}
	}

	if r.Summary.Failed || r.Kind != "DoctorReport" || r.APIVersion != APIVersion {
		t.Fatalf("summary = %+v", r.Summary)
	}

	if len(Checks()) != 17 {
		t.Fatalf("%d checks registered, want 17 (AI-AUTHZ-003, AI-DEPLOY-003, AI-GW-001)", len(Checks()))
	}

	golden(t, "report.allpass.golden.json", r)
}

func golden(t *testing.T, name string, r Report) {
	t.Helper()

	data, err := aicmd.EncodeJSON(r)
	if err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", name), data)
}

// failCase breaks one check; skipCase gives it a 403.
type checkCase struct {
	breakIt  func(f *fake)
	forbid   func(f *fake)
	severity string
}

//nolint:funlen // one row per check
func cases() map[string]checkCase {
	return map[string]checkCase{
		"AI-CONN-001": {
			breakIt:  func(f *fake) { f.CurrentUserFunc = func() ([]byte, error) { return nil, apiErr(500) } },
			forbid:   func(f *fake) { f.CurrentUserFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-VER-001": {
			breakIt: func(f *fake) {
				f.CapabilitiesFunc = func() (*gamma.Capabilities, error) {
					return &gamma.Capabilities{Modules: map[string]string{"apim": "4.15.0", "aim": "6.1.1", "authz": "3.25.3", "edge": "3.0.1"}}, nil
				}
			},
			forbid:   func(f *fake) { f.CapabilitiesFunc = func() (*gamma.Capabilities, error) { return nil, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-MOD-001": {
			breakIt: func(f *fake) {
				f.CapabilitiesFunc = func() (*gamma.Capabilities, error) {
					return &gamma.Capabilities{Modules: map[string]string{"apim": "4.14.3", "aim": "6.0.0"}}, nil
				}
			},
			forbid:   func(f *fake) { f.CapabilitiesFunc = func() (*gamma.Capabilities, error) { return nil, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-DEPLOY-001": {
			breakIt: func(f *fake) {
				f.DeploymentStateFunc = func(id string) (string, error) {
					if id == "api1" {
						return "NEED_REDEPLOY", nil
					}

					return Deployed, nil
				}
			},
			forbid:   func(f *fake) { f.ListAIAPIsFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-DEPLOY-002": {
			breakIt: func(f *fake) {
				f.DeploymentStateFunc = func(string) (string, error) { return "NEED_REDEPLOY", nil }
				f.DoctorMCPProxyFunc = func(string) ([]byte, error) { return []byte(`{"fgaEnabled":true}`), nil }
			},
			forbid: func(f *fake) {
				f.DeploymentStateFunc = func(string) (string, error) { return "NEED_REDEPLOY", nil }
				f.DoctorMCPProxyFunc = func(string) ([]byte, error) { return nil, apiErr(403) }
			},
			severity: SeverityError,
		},
		"AI-DEPLOY-003": {
			breakIt: func(f *fake) {
				f.DoctorGatewayInstancesFunc = func() ([]byte, error) {
					return instancesJSON(testNow.Add(-time.Second), testNow.Add(-2*time.Hour)), nil
				}
			},
			forbid:   func(f *fake) { f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-GW-001": {
			breakIt: func(f *fake) {
				f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return instancesJSON(testNow.Add(-10 * time.Minute)), nil }
			},
			forbid:   func(f *fake) { f.DoctorGatewayInstancesFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-PEP-001": {
			breakIt: func(f *fake) {
				f.APIDefinitionFunc = func(string) ([]byte, error) {
					return []byte(strings.Replace(detailOK, `"DENY"`, `"PERMIT"`, 1)), nil
				}
			},
			forbid:   func(f *fake) { f.ListAIAPIsFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-PEP-002": {
			breakIt: func(f *fake) {
				f.APIDefinitionFunc = func(string) ([]byte, error) {
					return []byte(strings.Replace(detailOK, `"agentIdentityResolution":true`, `"agentIdentityResolution":false`, 1)), nil
				}
			},
			forbid:   func(f *fake) { f.DoctorPoliciesFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-PLAN-001": {
			breakIt: func(f *fake) {
				f.APIPlansFunc = func(string) ([]byte, error) {
					return []byte(`{"data":[{"status":"PUBLISHED","security":{"type":"KEY_LESS"}},{"status":"CLOSED","security":{"type":"JWT"}}]}`), nil
				}
			},
			forbid:   func(f *fake) { f.APIPlansFunc = func(string) ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-LOG-001": {
			breakIt: func(f *fake) {
				f.APIDefinitionFunc = func(string) ([]byte, error) {
					return []byte(strings.Replace(detailOK, `"payload":false`, `"messagePayload":true`, 1)), nil
				}
			},
			forbid:   func(f *fake) { f.ListAIAPIsFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-AUTHZ-001": {
			breakIt:  func(f *fake) { f.DoctorPDPsFunc = func() ([]byte, error) { return []byte(`[]`), nil } },
			forbid:   func(f *fake) { f.DoctorPDPsFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-AUTHZ-002": {
			breakIt: func(f *fake) {
				f.DoctorUsersSyncFunc = func() ([]byte, error) { return []byte(`{"status":"FAILED"}`), nil }
			},
			forbid:   func(f *fake) { f.DoctorUsersSyncFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-AUTHZ-003": {
			breakIt: func(f *fake) {
				f.DoctorPoliciesFunc = func() (gamma.Page, error) {
					return gamma.Page{Items: []json.RawMessage{json.RawMessage(`{"id":"pol1","status":"DEPLOYED","policyText":"permit(principal, action, resource);"}`)}}, nil
				}
			},
			forbid:   func(f *fake) { f.DoctorPoliciesFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-EDGE-001": {
			breakIt: func(f *fake) {
				f.EdgeValidationFunc = func() ([]byte, error) {
					return []byte(`{"apps":[{"name":"a","routes":[{"path":"/v1","outcomes":[{"id":"c1","severity":"FAIL","status":"NOT_MET"}]}]}]}`), nil
				}
			},
			forbid:   func(f *fake) { f.EdgeValidationFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityError,
		},
		"AI-EDGE-002": {
			breakIt: func(f *fake) {
				f.EdgeDaemonAuthFunc = func() ([]byte, error) { return []byte(`{"methods":{"keyless":true}}`), nil }
			},
			forbid:   func(f *fake) { f.EdgeDaemonAuthFunc = func() ([]byte, error) { return nil, apiErr(403) } },
			severity: SeverityWarning,
		},
		"AI-INV-001": {
			breakIt: func(f *fake) { f.DoctorLLMProxiesFunc = func() (gamma.Page, error) { return gamma.Page{}, nil } },
			forbid: func(f *fake) {
				f.DoctorLLMProxiesFunc = func() (gamma.Page, error) { return gamma.Page{}, apiErr(403) }
			},
			severity: SeverityInfo,
		},
	}
}

// Every check has a pass (above), a fail and a skip-on-403 fixture.
func TestEachCheckFailsAndSkipsOn403(t *testing.T) {
	all := cases()

	for _, c := range Checks() {
		cc, ok := all[c.ID]
		if !ok {
			t.Errorf("%s has no fail/skip fixture", c.ID)

			continue
		}

		t.Run(c.ID+"/fail", func(t *testing.T) {
			f := healthy()
			cc.breakIt(f)

			r := run(t, f, Options{Only: []string{c.ID}})
			if s := statusOf(t, r, c.ID); s != StatusFail {
				t.Fatalf("status = %s, want fail: %+v", s, r.Checks)
			}

			for _, fd := range findings(r, c.ID) {
				if fd.Status == StatusFail && (fd.Severity != cc.severity || fd.Remediation == "" || len(fd.RemediationArgv) == 0) {
					t.Fatalf("finding = %+v (want severity %s and a remediation)", fd, cc.severity)
				}
			}

			if wantFailed := cc.severity == SeverityError; r.Summary.Failed != wantFailed {
				t.Fatalf("summary.failed = %v, want %v", r.Summary.Failed, wantFailed)
			}
		})

		t.Run(c.ID+"/skip-on-403", func(t *testing.T) {
			f := healthy()
			cc.forbid(f)

			r := run(t, f, Options{Only: []string{c.ID}})
			if s := statusOf(t, r, c.ID); s != StatusSkip {
				t.Fatalf("status = %s, want skip: %+v", s, r.Checks)
			}

			if r.Summary.Failed {
				t.Fatal("a skip must never fail the run")
			}
		})
	}
}

// A missing module gates its checks to skip, never fail.
func TestMissingModuleSkips(t *testing.T) {
	f := healthy()
	f.CapabilitiesFunc = func() (*gamma.Capabilities, error) {
		return &gamma.Capabilities{Modules: map[string]string{"apim": "4.14.3", "aim": "6.0.0"}}, nil
	}
	f.EdgeValidationFunc = func() ([]byte, error) { panic("edge must not be called without the edge module") }

	r := run(t, f, Options{Only: []string{"AI-EDGE-001", "AI-EDGE-002", "AI-AUTHZ-001", "AI-AUTHZ-002", "AI-PEP-002"}})

	for _, fd := range r.Checks {
		if fd.Status != StatusSkip || !strings.Contains(fd.Message, "module is absent") {
			t.Fatalf("finding = %+v", fd)
		}
	}

	golden(t, "report.skips.golden.json", r)
}

// AI-CONN-001: a 401 stops the run with exit 3, not exit 10.
func TestUnauthorizedAbortsTheRun(t *testing.T) {
	f := healthy()
	f.CurrentUserFunc = func() ([]byte, error) { return nil, apiErr(401) }

	_, err := Run(f, Options{})
	if err == nil || clierr.Classify(err).Code != clierr.CodeAuth {
		t.Fatalf("err = %v, want an auth error", err)
	}

	f2 := healthy()
	f2.DeploymentStateFunc = func(string) (string, error) { return "", apiErr(401) }

	if _, err := Run(f2, Options{Only: []string{"AI-DEPLOY-001"}}); clierr.Classify(err).Code != clierr.CodeAuth {
		t.Fatalf("per-API 401: err = %v", err)
	}
}

// Mutant guard: FAIL with NOT_APPLICABLE is not a failure.
func TestEdgeNotApplicableIsNotAFailure(t *testing.T) {
	f := healthy()
	f.EdgeValidationFunc = func() ([]byte, error) {
		return []byte(`{"apps":[{"name":"a","routes":[{"path":"/v1","outcomes":[{"id":"c1","severity":"FAIL","status":"NOT_APPLICABLE"},{"id":"c2","severity":"WARNING","status":"NOT_MET"}]}]}]}`), nil
	}

	if s := statusOf(t, run(t, f, Options{Only: []string{"AI-EDGE-001"}}), "AI-EDGE-001"); s != StatusPass {
		t.Fatalf("status = %s, want pass", s)
	}
}

// Mutant guard: AI-LOG-001 reads the v2 detail, never the list item
// (the healthy list item has payload true, the detail false).
func TestPayloadLoggingReadsTheDetail(t *testing.T) {
	r := run(t, healthy(), Options{Only: []string{"AI-LOG-001"}})
	if s := statusOf(t, r, "AI-LOG-001"); s != StatusPass {
		t.Fatalf("status = %s: the list item was read", s)
	}

	f := healthy()
	cases()["AI-LOG-001"].breakIt(f)

	for _, fd := range findings(run(t, f, Options{Only: []string{"AI-LOG-001"}}), "AI-LOG-001") {
		for k, v := range fd.Evidence {
			if !strings.HasPrefix(k, "analytics.logging.content.") || v != true {
				t.Fatalf("evidence holds a detail field beyond the boolean: %s=%v", k, v)
			}
		}
	}
}

// Mutant guard: the deploy comparison is "!= DEPLOYED", per API.
func TestDeployReportsOnlyUndeployedAPIs(t *testing.T) {
	f := healthy()
	cases()["AI-DEPLOY-001"].breakIt(f)

	fs := findings(run(t, f, Options{Only: []string{"AI-DEPLOY-001"}}), "AI-DEPLOY-001")
	if len(fs) != 1 || fs[0].Resource.ID != "api1" || fs[0].Remediation != "gctl ai mcp-proxy deploy api1" {
		t.Fatalf("findings = %+v", fs)
	}

	if strings.Join(fs[0].RemediationArgv, " ") != fs[0].Remediation {
		t.Fatalf("argv %v does not match %q", fs[0].RemediationArgv, fs[0].Remediation)
	}
}

func TestLegacyAgentResolutionWarns(t *testing.T) {
	f := healthy()
	f.APIDefinitionFunc = func(string) ([]byte, error) {
		return []byte(strings.Replace(detailOK, `"subjectType":"User"`, `"subjectType":"User","agentResolution":"AUTO"`, 1)), nil
	}

	r := run(t, f, Options{Only: []string{"AI-PEP-002"}})
	fs := findings(r, "AI-PEP-002")

	if len(fs) != 2 || fs[0].Severity != SeverityWarning || fs[0].Status != StatusFail || r.Summary.Failed {
		t.Fatalf("findings = %+v summary = %+v", fs, r.Summary)
	}

	if !run(t, f, Options{Only: []string{"AI-PEP-002"}, Strict: true}).Summary.Failed {
		t.Fatal("--strict must fail on a warning")
	}
}

// a server-supplied name never reaches a remediation; an unsafe id
// falls back to an id-free template.
func TestRemediationNeverCarriesServerText(t *testing.T) {
	f := healthy()
	f.ListAIAPIsFunc = func() (gamma.Page, error) {
		return gamma.Page{Items: []json.RawMessage{json.RawMessage(`{"id":"bad id; rm -rf /","name":"$(reboot)","type":"LLM_PROXY"}`)}}, nil
	}
	f.DeploymentStateFunc = func(string) (string, error) { return "NEED_REDEPLOY", nil }

	fs := findings(run(t, f, Options{Only: []string{"AI-DEPLOY-001"}}), "AI-DEPLOY-001")
	if len(fs) != 1 || fs[0].Remediation != "gctl ai status --not-deployed" {
		t.Fatalf("findings = %+v", fs)
	}

	for _, fd := range fs {
		if strings.Contains(fd.Message, "reboot") || strings.Contains(fd.Remediation, "rm -rf") {
			t.Fatalf("server text in gctl-authored fields: %+v", fd)
		}
	}
}

func TestEvidenceHoldsOnlyBooleansAndCounts(t *testing.T) {
	for id, cc := range cases() {
		f := healthy()
		cc.breakIt(f)

		for _, fd := range run(t, f, Options{Only: []string{id}}).Checks {
			for k, v := range fd.Evidence {
				switch v.(type) {
				case bool, int:
				default:
					t.Errorf("%s evidence %s has a %T value", id, k, v)
				}
			}
		}
	}
}

func TestSelectAndUnknownIDs(t *testing.T) {
	if _, err := Select([]string{"AI-NOPE-001"}, nil); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("unknown --check: %v", err)
	}

	got, _ := Select(nil, []string{"AI-CONN-001"})
	if len(got) != len(Checks())-1 {
		t.Fatalf("--skip kept %d", len(got))
	}

	got, _ = Select([]string{"AI-EDGE-001", "AI-EDGE-002"}, []string{"AI-EDGE-002"})
	if len(got) != 1 || got[0].ID != "AI-EDGE-001" {
		t.Fatalf("--check minus --skip = %v", got)
	}
}

func TestAPIFilterLimitsAPIScopedChecks(t *testing.T) {
	f := healthy()

	var reads atomic.Int64

	f.DeploymentStateFunc = func(id string) (string, error) {
		reads.Add(1)

		if id != "api2" {
			t.Errorf("state read for %s with --api api2", id)
		}

		return "NEED_REDEPLOY", nil
	}

	fs := findings(run(t, f, Options{Only: []string{"AI-DEPLOY-001"}, API: "api2"}), "AI-DEPLOY-001")
	if len(fs) != 1 || fs[0].Resource.ID != "api2" || reads.Load() != 1 {
		t.Fatalf("findings = %+v reads = %d", fs, reads.Load())
	}
}

func TestStaleSyncFails(t *testing.T) {
	f := healthy()
	f.DoctorUsersSyncFunc = func() ([]byte, error) {
		return []byte(fmt.Sprintf(`{"status":"SUCCESS","completedAt":%d}`, testNow.Add(-8*24*time.Hour).UnixMilli())), nil
	}

	if s := statusOf(t, run(t, f, Options{Only: []string{"AI-AUTHZ-002"}}), "AI-AUTHZ-002"); s != StatusFail {
		t.Fatalf("8-day-old sync: %s", s)
	}

	if s := statusOf(t, run(t, f, Options{Only: []string{"AI-AUTHZ-002"}, SyncMaxAge: 10 * 24 * time.Hour}), "AI-AUTHZ-002"); s != StatusPass {
		t.Fatalf("with --sync-max-age 10d: %s", s)
	}
}

func TestUnhealthyPDPWarns(t *testing.T) {
	f := healthy()
	f.DoctorPDPsFunc = func() ([]byte, error) { return []byte(`[{"id":"p1","status":"DEGRADED"}]`), nil }

	r := run(t, f, Options{Only: []string{"AI-AUTHZ-001"}})
	if fs := findings(r, "AI-AUTHZ-001"); len(fs) != 1 || fs[0].Severity != SeverityWarning || r.Summary.Failed {
		t.Fatalf("findings = %+v", fs)
	}
}

func TestMixedReportGolden(t *testing.T) {
	f := healthy()
	for _, id := range []string{"AI-DEPLOY-001", "AI-EDGE-002", "AI-INV-001"} {
		cases()[id].breakIt(f)
	}

	f.DoctorUsersSyncFunc = func() ([]byte, error) { return nil, apiErr(403) }

	r := run(t, f, Options{})
	if !r.Summary.Failed || r.Summary.Errors != 1 || r.Summary.Warnings != 1 || r.Summary.Infos != 1 || r.Summary.Skip != 1 {
		t.Fatalf("summary = %+v", r.Summary)
	}

	golden(t, "report.mixed.golden.json", r)
}

// Concurrency 4 under -race, one read per API.
func TestConcurrentReads(t *testing.T) {
	f := healthy()

	items := make([]json.RawMessage, 0, 40)
	for i := range 40 {
		items = append(items, json.RawMessage(fmt.Sprintf(`{"id":"x%02d","name":"n","type":"MCP_PROXY"}`, i)))
	}

	f.ListAIAPIsFunc = func() (gamma.Page, error) { return gamma.Page{Items: items}, nil }

	var states, details atomic.Int64

	f.DeploymentStateFunc = func(string) (string, error) { states.Add(1); return Deployed, nil }
	f.APIDefinitionFunc = func(string) ([]byte, error) { details.Add(1); return []byte(detailOK), nil }

	r := run(t, f, Options{})
	if r.Summary.Failed || states.Load() != 40 || details.Load() != 40 {
		t.Fatalf("states %d details %d summary %+v", states.Load(), details.Load(), r.Summary)
	}
}

// V1-01: an API deleted between the v2 list and its per-API reads (the
// deployable general and the v2 detail both 404) produces no finding in the
// deploy and detail checks; a 404 on the deployable read of an API whose
// detail still answers stays a per-API skip.
func TestAPIDeletedDuringTheRunIsIgnored(t *testing.T) {
	f := healthy()
	f.DeploymentStateFunc = func(id string) (string, error) {
		if id == "api1" {
			return "", apiErr(404)
		}

		return Deployed, nil
	}
	f.APIDefinitionFunc = func(id string) ([]byte, error) {
		if id == "api1" {
			return nil, apiErr(404)
		}

		return []byte(detailOK), nil
	}

	r := run(t, f, Options{Only: []string{"AI-DEPLOY-001", "AI-DEPLOY-002", "AI-PEP-001", "AI-LOG-001"}})
	for _, id := range []string{"AI-DEPLOY-001", "AI-DEPLOY-002", "AI-PEP-001", "AI-LOG-001"} {
		if got := statusOf(t, r, id); got != StatusPass {
			t.Fatalf("%s = %s, want PASS (findings %+v)", id, got, findings(r, id))
		}
	}

	if fs := findings(r, "AI-DEPLOY-001"); !strings.Contains(fs[0].Message, "1 API checked") {
		t.Fatalf("message = %q", fs[0].Message)
	}

	f2 := healthy()
	f2.DeploymentStateFunc = func(id string) (string, error) {
		if id == "api1" {
			return "", apiErr(404)
		}

		return Deployed, nil
	}

	fs := findings(run(t, f2, Options{Only: []string{"AI-DEPLOY-001"}}), "AI-DEPLOY-001")
	if len(fs) != 1 || fs[0].Status != StatusSkip || fs[0].Resource == nil || fs[0].Resource.ID != "api1" {
		t.Fatalf("existing API with a deployable 404: findings = %+v", fs)
	}
}
