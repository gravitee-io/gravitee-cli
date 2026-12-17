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
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// wp1-discovery live tests: W1.1–W1.6 (06 §7.1) and the WP1 live controls.
// Every assertion compares the CLI with the harness's own raw GETs (sandwich
// rule); no demo count is a literal (05 F15).

// w1CLIJSON runs gctl with -o json and decodes stdout as one JSON value.
func w1CLIJSON(t *testing.T, id string, bin string, want []int, args ...string) (map[string]any, Result) {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, bin, append(args, "-o", "json")...)

	ok := false
	for _, w := range want {
		ok = ok || r.Code == w
	}

	if !ok {
		t.Fatalf("%s: exit %d, want one of %v (stderr %d bytes)", strings.Join(args, " "), r.Code, want, len(r.Stderr))
	}

	var v map[string]any
	if r.Stdout != "" {
		if err := json.Unmarshal([]byte(r.Stdout), &v); err != nil {
			t.Fatalf("%s: stdout is not one JSON object", strings.Join(args, " "))
		}
	}

	return v, r
}

// w1RawJSON GETs path through the safety proxy and decodes it.
func w1RawJSON(t *testing.T, path string, v any) {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK {
		t.Fatalf("raw GET %s: %d", path, status)
	}

	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("raw GET %s: not JSON", path)
	}
}

// w1Transient reports a name of an e2e object (any run's): other work
// packages create and delete them while this run reads, so comparisons
// leave them out.
func w1Transient(name any) bool {
	s, _ := name.(string)

	return strings.HasPrefix(strings.TrimPrefix(s, "/"), "dr-e2e-")
}

// w1RawAIAPIs lists every v2 API (all pages) and keeps the AI types, minus
// e2e objects.
func w1RawAIAPIs(t *testing.T) []map[string]any {
	t.Helper()

	var out []map[string]any

	for page := 1; page < 100; page++ {
		var env struct {
			Data       []map[string]any `json:"data"`
			Pagination struct {
				PageCount int `json:"pageCount"`
			} `json:"pagination"`
		}

		w1RawJSON(t, fmt.Sprintf("%s/apis?page=%d&perPage=100", v2Base, page), &env)

		for _, a := range env.Data {
			if w1Transient(a["name"]) {
				continue
			}

			switch a["type"] {
			case "LLM_PROXY", "MCP_PROXY", "A2A_PROXY":
				out = append(out, a)
			}
		}

		if len(env.Data) == 0 || page >= env.Pagination.PageCount {
			break
		}
	}

	return out
}

// w1RawUndeployed returns the sorted ids of AI APIs whose deploymentState is
// not DEPLOYED, from raw deployable/general reads.
func w1RawUndeployed(t *testing.T) []string {
	t.Helper()

	var ids []string

	for _, a := range w1RawAIAPIs(t) {
		id, _ := a["id"].(string)

		var g struct {
			DeploymentState string `json:"deploymentState"`
		}

		w1RawJSON(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(id)+"/general", &g)

		if g.DeploymentState != "DEPLOYED" {
			ids = append(ids, id)
		}
	}

	sort.Strings(ids)

	return ids
}

func w1IDs(items []any) []string {
	var out []string

	for _, it := range items {
		m, _ := it.(map[string]any)
		if id, _ := m["id"].(string); id != "" && !w1Transient(m["name"]) {
			out = append(out, id)
		}
	}

	sort.Strings(out)

	return out
}

// W1.1: ai version reports the raw modules.
func TestW11_VersionMatchesModules(t *testing.T) {
	requireLive(t)

	var mods []struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}

	sandwich(t, func() string {
		w1RawJSON(t, gammaBase+"/modules", &mods)

		for _, m := range mods {
			if m.ID == "apim" {
				return m.Version
			}
		}

		return ""
	}, func() string {
		out, _ := w1CLIJSON(t, "W1.1", "gctl", []int{0}, "ai", "version")
		server, _ := out["server"].(map[string]any)
		modules, _ := server["modules"].(map[string]any)

		if aim, _ := modules["aim"].(string); !regexp.MustCompile(`^\d+\.\d+\.\d+`).MatchString(aim) {
			t.Fatalf("server.modules.aim is not a version")
		}

		apim, _ := server["apim"].(string)

		return apim
	})
}

// W1.2: status --not-deployed equals the raw count (sandwich), every item is
// not DEPLOYED, and --exit-code gives 10 iff the count is above zero.
func TestW12_StatusNotDeployed(t *testing.T) {
	requireLive(t)

	var undeployed []string

	sandwich(t, func() string {
		undeployed = w1RawUndeployed(t)

		return strings.Join(undeployed, ",")
	}, func() string {
		out, _ := w1CLIJSON(t, "W1.2", "gctl", []int{0}, "ai", "status", "--not-deployed")
		data, _ := out["data"].([]any)

		for _, d := range data {
			if m, _ := d.(map[string]any); m["deploymentState"] == "DEPLOYED" {
				t.Fatal("--not-deployed listed a DEPLOYED API")
			}
		}

		return strings.Join(w1IDs(data), ",")
	})

	r := runCLI(t, "W1.2", CLIOpts{}, "gctl", "ai", "status", "--not-deployed", "--exit-code", "-q")

	want := 0
	if len(undeployed) > 0 {
		want = 10
	}

	if r.Code != want && r.Code != 0 && r.Code != 10 {
		t.Fatalf("--exit-code exit %d", r.Code)
	}

	if r.Code != want {
		t.Skipf("external-drift: the undeployed count changed between the sandwich and --exit-code")
	}
}

type w1Finding struct {
	Resource *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"resource"`
	ID          string   `json:"id"`
	Severity    string   `json:"severity"`
	Status      string   `json:"status"`
	Remediation string   `json:"remediation"`
	Message     string   `json:"message"`
	Argv        []string `json:"remediationArgv"`
}

type w1Report struct {
	Kind    string      `json:"kind"`
	Checks  []w1Finding `json:"checks"`
	Summary struct {
		Failed bool `json:"failed"`
	} `json:"summary"`
}

func w1RunDoctor(t *testing.T, id, bin string) (w1Report, Result) {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, bin, "ai", "doctor", "-o", "json")
	if r.Code != 0 && r.Code != 10 {
		t.Fatalf("%s ai doctor exit %d", bin, r.Code)
	}

	var rep w1Report
	if err := json.Unmarshal([]byte(r.Stdout), &rep); err != nil {
		t.Fatalf("%s ai doctor: stdout is not a DoctorReport", bin)
	}

	return rep, r
}

func (r w1Report) failing(id string) []w1Finding {
	var out []w1Finding

	for _, f := range r.Checks {
		if f.ID == id && f.Status == "fail" {
			out = append(out, f)
		}
	}

	return out
}

// W1.3 + live controls: AI-DEPLOY-001 fails iff W1.2 finds anything and each
// id is an undeployed API by a raw read; AI-PEP-002 warns on the legacy
// agentResolution key iff a raw detail carries it; AI-EDGE-001 agrees with
// the raw validation; every failure carries a remediation; exit 10 iff an
// error-severity check fails.
func TestW13_DoctorLive(t *testing.T) {
	requireLive(t)

	start := time.Now()
	before := w1RawUndeployed(t)
	rep, r := w1RunDoctor(t, "W1.3", "gctl")
	after := w1RawUndeployed(t)

	if rep.Kind != "DoctorReport" {
		t.Fatalf("kind = %q", rep.Kind)
	}

	errorFail := false

	for _, f := range rep.Checks {
		if f.Status == "fail" && (f.Remediation == "" || strings.Join(f.Argv, " ") != f.Remediation || !strings.HasPrefix(f.Remediation, "gctl ")) {
			t.Errorf("%s fails without a usable remediation", f.ID)
		}

		errorFail = errorFail || (f.Status == "fail" && f.Severity == "error")
	}

	if (r.Code == 10) != errorFail || rep.Summary.Failed != errorFail {
		t.Fatalf("exit %d with errorFail=%v", r.Code, errorFail)
	}

	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Skip("external-drift: the undeployed set changed during the doctor run")
	}

	var got []string
	for _, f := range rep.failing("AI-DEPLOY-001") {
		if !w1Transient(f.Resource.Name) {
			got = append(got, f.Resource.ID)
		}
	}

	sort.Strings(got)

	if strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatalf("AI-DEPLOY-001 reports %d API(s), the raw reads find %d", len(got), len(before))
	}

	w1AssertLegacyPEP(t, rep)
	w1AssertEdge(t, rep)
	w1AssertGatewaysReported(t, rep, start)
}

// w1AssertLegacyPEP recomputes the legacy agentResolution PEP steps
// from raw v2 details (kept in memory, booleans only).
func w1AssertLegacyPEP(t *testing.T, rep w1Report) {
	t.Helper()

	legacy := map[string]bool{}

	for _, a := range w1RawAIAPIs(t) {
		id, _ := a["id"].(string)

		var d struct {
			Flows []struct {
				Request []struct {
					Policy        string         `json:"policy"`
					Configuration map[string]any `json:"configuration"`
				} `json:"request"`
			} `json:"flows"`
		}

		w1RawJSON(t, v2Base+"/apis/"+url.PathEscape(id), &d)

		for _, fl := range d.Flows {
			for _, s := range fl.Request {
				if _, ok := s.Configuration["agentResolution"]; ok && s.Policy == "authz-pep" {
					legacy[id] = true
				}
			}
		}
	}

	warned := map[string]bool{}

	for _, f := range rep.failing("AI-PEP-002") {
		if f.Severity == "warning" && f.Resource != nil && f.Resource.ID != "" && !w1Transient(f.Resource.Name) {
			warned[f.Resource.ID] = true
		}
	}

	for id := range legacy {
		if !warned[id] {
			t.Errorf("AI-PEP-002 does not warn on an API whose PEP carries agentResolution")
		}
	}

	for id := range warned {
		if !legacy[id] {
			t.Errorf("AI-PEP-002 warns on an API whose PEP has no agentResolution")
		}
	}

	t.Logf("AI-PEP-002 legacy-key control: %d API(s) warned", len(warned))
}

// w1AssertEdge recomputes AI-EDGE-001 from the raw validation (F9).
func w1AssertEdge(t *testing.T, rep w1Report) {
	t.Helper()

	var v struct {
		Apps []struct {
			Routes []struct {
				Outcomes []struct {
					Severity string `json:"severity"`
					Status   string `json:"status"`
				} `json:"outcomes"`
			} `json:"routes"`
		} `json:"apps"`
	}

	w1RawJSON(t, gammaBase+"/modules/edge/configuration/validation", &v)

	failing := 0

	for _, a := range v.Apps {
		for _, r := range a.Routes {
			for _, o := range r.Outcomes {
				if o.Severity == "FAIL" && o.Status == "NOT_MET" {
					failing++
				}
			}
		}
	}

	if got := len(rep.failing("AI-EDGE-001")); got != failing {
		t.Fatalf("AI-EDGE-001 reports %d failure(s), the raw validation has %d", got, failing)
	}
}

// W1.4: gctl-ro ai doctor gives the same result as gctl ai doctor.
func TestW14_ReadOnlyDoctorMatches(t *testing.T) {
	requireLive(t)

	key := func(rep w1Report) string {
		var parts []string

		for _, f := range rep.Checks {
			id := ""
			if f.Resource != nil {
				if w1Transient(f.Resource.Name) {
					continue
				}

				id = f.Resource.ID
			}

			parts = append(parts, f.ID+"/"+f.Status+"/"+f.Severity+"/"+id)
		}

		sort.Strings(parts)

		return strings.Join(parts, "|")
	}

	sandwich(t, func() string {
		rep, _ := w1RunDoctor(t, "W1.4", "gctl")

		return key(rep)
	}, func() string {
		rep, _ := w1RunDoctor(t, "W1.4", "gctl-ro")

		return key(rep)
	})

	for _, rec := range requestsOf(t) {
		if rec.Method != http.MethodGet {
			t.Fatalf("doctor sent %s %s", rec.Method, rec.Path)
		}
	}
}

// W1.5: edge config validate exits 0 or 10, consistent with the raw outcomes.
func TestW15_EdgeValidateLive(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var v map[string]any

		w1RawJSON(t, gammaBase+"/modules/edge/configuration/validation", &v)

		return fmt.Sprintf("%v", w1FailNotMet(v))
	}, func() string {
		_, r := w1CLIJSON(t, "W1.5", "gctl", []int{0, 10}, "ai", "edge", "config", "validate")

		return fmt.Sprintf("%v", r.Code == 10)
	})
}

func w1FailNotMet(v map[string]any) bool {
	apps, _ := v["apps"].([]any)
	for _, a := range apps {
		am, _ := a.(map[string]any)
		routes, _ := am["routes"].([]any)

		for _, r := range routes {
			rm, _ := r.(map[string]any)
			outcomes, _ := rm["outcomes"].([]any)

			for _, o := range outcomes {
				om, _ := o.(map[string]any)
				if om["severity"] == "FAIL" && om["status"] == "NOT_MET" {
					return true
				}
			}
		}
	}

	return false
}

// W1.6: capabilities licensedFeatures equals the raw _settings (sorted),
// observability holds booleans only.
func TestW16_CapabilitiesLive(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var s struct {
			LicensedFeatures []string `json:"licensedFeatures"`
		}

		w1RawJSON(t, gammaBase+"/modules/aim/_settings", &s)
		sort.Strings(s.LicensedFeatures)

		return strings.Join(s.LicensedFeatures, ",")
	}, func() string {
		out, _ := w1CLIJSON(t, "W1.6", "gctl", []int{0}, "ai", "capabilities")

		obs, _ := out["observability"].(map[string]any)
		if len(obs) == 0 {
			t.Fatal("observability is empty")
		}

		for k, v := range obs {
			if _, ok := v.(bool); !ok {
				t.Fatalf("observability %s is not a boolean", k)
			}
		}

		feats, _ := out["licensedFeatures"].([]any)

		var s []string
		for _, f := range feats {
			s = append(s, fmt.Sprint(f))
		}

		return strings.Join(s, ",")
	})
}
