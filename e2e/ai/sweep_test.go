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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/gamma"
)

// The sweeper finds the objects of ONE run: those whose identity field
// starts with dr-e2e-<runid8>- for the current run id (amendment 2026-12-14:
// several work packages run live e2e at the same time, so a run never
// deletes another run's objects). The current run id is random, or
// E2E_RUN_ID to clean up after a crashed run of your own.
//
// It runs in two places: at the end of every write-mode run (finish, which
// deletes and fails the run when something survives), and on demand with
// `make e2e-gamma-sweep E2E_RUN_ID=<runid8>` (a dry-run listing unless
// SWEEP=1, and deleting needs write mode).

// sweepRE is the shape of any run's prefix; runSweepRE is the current one.
var sweepRE = regexp.MustCompile(`^/?dr-e2e-[0-9a-f]{8}-`)

// sweepMatches reports whether v names an object of run (and of no other).
func sweepMatches(v, run string) bool {
	if !runIDRE.MatchString(run) {
		return false
	}

	return strings.HasPrefix(strings.TrimPrefix(v, "/"), "dr-e2e-"+run+"-")
}

// sweepTarget is one collection to sweep. list and deleteFmt may start with
// {GAMMA}, {V2} or {AUTO}, which expand to the org/env bases after TestMain
// has read GCTL_ORG and GCTL_ENV, so area WPs can register targets from
// init().
type sweepTarget struct {
	name      string
	list      string
	adapter   gamma.Adapter
	deleteFmt string // "" when no verified delete route exists
	fields    []string
}

// sweepMatchers replace sweepMatches for the names of one target: a name
// under a server namespace, such as custom.dr-e2e-<runid8>-… (wp12 metric
// definitions, amendment 2026-12-15). A matcher must accept only names of
// run.
var sweepMatchers = map[string]func(v, run string) bool{}

// matches applies the target's matcher.
func (st sweepTarget) matches(v, run string) bool {
	if m := sweepMatchers[st.name]; m != nil {
		return runIDRE.MatchString(run) && m(v, run)
	}

	return sweepMatches(v, run)
}

// sweepIDField names the item field a target's delete route takes when it
// is not "id" (authz entities are addressed by entityId; WP2 amendment).
var sweepIDField = map[string]string{"authz-entities": "entityId"}

// extraSweepTargets are registered by area WPs (registerSweepTarget).
var extraSweepTargets []sweepTarget

// earlySweepTargets run before every other target, whatever file registered
// them: a delete that must precede deletes of other areas (wp5: unlink the
// identities of the run's agents before any source or application delete,
// because a source delete cascades to a bound agent and leaves its identity
// behind for good, PG-WP5-1).
var earlySweepTargets []sweepTarget

// registerEarlySweepTarget adds a target that is swept first.
func registerEarlySweepTarget(st sweepTarget) {
	if st.name == "" || st.list == "" || st.adapter == nil || len(st.fields) == 0 || st.deleteFmt == "" {
		panic("registerEarlySweepTarget: name, list, adapter, deleteFmt and fields are required")
	}

	earlySweepTargets = append(earlySweepTargets, st)
}

// registerSweepTarget appends a sweep target. Call it from init() in
// e2e/ai/sweep_<area>_test.go.
func registerSweepTarget(st sweepTarget) {
	if st.name == "" || st.list == "" || st.adapter == nil || len(st.fields) == 0 {
		panic("registerSweepTarget: name, list, adapter and fields are required")
	}

	extraSweepTargets = append(extraSweepTargets, st)
}

func expandBase(p string) string {
	return strings.NewReplacer("{GAMMA}", gammaBase, "{V2}", v2Base, "{AUTO}", autoBase).Replace(p)
}

// sweepTargets is built after TestMain has set the bases from GCTL_ORG and
// GCTL_ENV.
func sweepTargets() []sweepTarget {
	base := []sweepTarget{
		{"mcp-proxies", "{GAMMA}/modules/aim/mcp-proxies", gamma.SpringPage{}, "{GAMMA}/modules/aim/mcp-proxies/%s", []string{"name", "contextPath", "entityId"}},
		{"llm-proxies", "{GAMMA}/modules/aim/llm-proxies", gamma.SpringPage{}, "", []string{"name", "contextPath"}},
		{"a2a-proxies", "{GAMMA}/modules/aim/a2a-proxies", gamma.SpringPage{}, "", []string{"name", "contextPath"}},
		{"authz-policies", "{GAMMA}/modules/authz/policies", gamma.AuthzPage{}, "{GAMMA}/modules/authz/policies/%s", []string{"name", "entityId"}},
		{"authz-entities", "{GAMMA}/modules/authz/entities", gamma.AuthzPage{}, "{GAMMA}/modules/authz/entities/%s", []string{"entityId"}},
		{"catalog-mcp-servers", "{GAMMA}/modules/aim/catalog/mcp-servers", gamma.AIMPage{}, "", []string{"name", "entityId"}},
		// A v4 API that was never started has no plan to close: DELETE works.
		{"v2-apis", "{V2}/apis", gamma.V2Page{}, "{V2}/apis/%s", []string{"name"}},
	}

	all := append(append(append([]sweepTarget{}, earlySweepTargets...), base...), extraSweepTargets...)

	out := make([]sweepTarget, 0, len(all))
	for _, st := range all {
		st.list = expandBase(st.list)
		st.deleteFmt = expandBase(st.deleteFmt)
		out = append(out, st)
	}

	return out
}

type sweepHit struct {
	kind, id, name string
}

// logFunc reports progress; tests pass t.Logf, TestMain stderr.
type logFunc func(format string, args ...any)

// find lists the target and returns the items of run. Listing goes through
// the safety proxy (GET). A list that fails is an error, never "nothing
// found" (review V-03).
func (st sweepTarget) find(run string) ([]sweepHit, error) {
	fetch := func(q url.Values) ([]byte, error) {
		status, body, err := rawRequest(http.MethodGet, st.list+"?"+q.Encode(), nil, "dr-e2e-"+runID+"-sweep")
		if err != nil {
			return nil, err
		}

		if status >= 400 {
			// An APIError, so FetchAll reads a 400 pagination.invalid past
			// the last page as the end of the data (amendment wp4-llm).
			return nil, client.MapHTTPError(status, body)
		}

		return body, nil
	}

	page, err := gamma.FetchAll(fetch, st.adapter, 100, gamma.FetchAllCap)
	if err != nil {
		return nil, fmt.Errorf("sweep %s: list failed: %w", st.name, err)
	}

	if page.Truncated {
		return nil, fmt.Errorf("sweep %s: list truncated at %d items", st.name, len(page.Items))
	}

	var hits []sweepHit

	for _, raw := range page.Items {
		var item map[string]any
		if json.Unmarshal(raw, &item) != nil {
			continue
		}

		for _, f := range st.fields {
			if v, ok := item[f].(string); ok && st.matches(v, run) {
				idField := "id"
				if k := sweepIDField[st.name]; k != "" {
					idField = k
				}

				id, _ := item[idField].(string)
				hits = append(hits, sweepHit{kind: st.name, id: id, name: v})

				break
			}
		}
	}

	return hits, nil
}

// findRun lists every target for the current run. It lists them all even
// when one fails, and returns an error naming every target it could not
// list: the caller then cannot tell how many objects of the run remain.
func findRun(logf logFunc) ([]sweepHit, error) {
	var (
		hits   []sweepHit
		failed []string
	)

	for _, st := range sweepTargets() {
		h, err := st.find(runID)
		if err != nil {
			logf("%v", err)

			failed = append(failed, st.name)

			continue
		}

		hits = append(hits, h...)
	}

	if len(failed) > 0 {
		return hits, fmt.Errorf("could not list %d sweep target(s): %s", len(failed), strings.Join(failed, ", "))
	}

	return hits, nil
}

// sweepRun finds this run's objects and, when del is set and the proxy is in
// write mode, deletes them; it returns how many it found and how many are
// still there afterwards. An error means a target could not be listed, so
// the remaining count is a lower bound only.
func sweepRun(logf logFunc, del bool) (found, remaining int, err error) {
	hits, err := findRun(logf)

	for _, h := range hits {
		logf("sweep candidate: %s id=%s name=%s", h.kind, h.id, h.name)
	}

	if len(hits) == 0 || !del || proxy == nil || proxy.mode != modeWrite {
		return len(hits), len(hits), err
	}

	sweepDelete(logf, hits)

	after, afterErr := findRun(logf)

	return len(hits), len(after), errors.Join(err, afterErr)
}

func TestSweep(t *testing.T) {
	if !strings.EqualFold(getenv("E2E_RUN_SWEEP"), "1") {
		t.Skip("sweeper runs only via make e2e-gamma-sweep (E2E_RUN_SWEEP=1)")
	}

	requireLive(t)

	if getenv("E2E_RUN_ID") != runID {
		t.Skip("set E2E_RUN_ID=<runid8> to the run whose objects you want to sweep")
	}

	if getenv("SWEEP") == "1" {
		requireWrite(t)
	}

	found, remaining, err := sweepRun(t.Logf, getenv("SWEEP") == "1")
	if err != nil {
		t.Fatalf("sweep run %s: %d candidate(s), remaining unknown: %v", runID, found, err)
	}

	t.Logf("sweep run %s: %d candidate(s), %d remaining", runID, found, remaining)
}

// sweepDelete deletes through the safety proxy, so the fence still applies:
// only an id it lists for this run is registered. A delete answered 409
// (the object is still in use by another of the run's objects, such as an
// Agent Identity Provider an agent of the run is bound to) is tried once
// more after every other delete, whatever order the areas registered.
func sweepDelete(logf logFunc, hits []sweepHit) {
	if conflicts := sweepDeletePass(logf, hits); len(conflicts) > 0 {
		logf("sweep: retrying %d delete(s) answered 409", len(conflicts))
		sweepDeletePass(logf, conflicts)
	}
}

// sweepDeletePass deletes hits once and returns those answered 409.
func sweepDeletePass(logf logFunc, hits []sweepHit) []sweepHit {
	routes := map[string]string{}
	targets := map[string]sweepTarget{}

	for _, st := range sweepTargets() {
		routes[st.name] = st.deleteFmt
		targets[st.name] = st
	}

	var conflicts []sweepHit

	for _, h := range hits {
		if !targets[h.kind].matches(h.name, runID) {
			logf("sweep refused: %s %s is not this run's", h.kind, h.name)

			continue
		}

		if routes[h.kind] == "" || h.id == "" {
			logf("manual cleanup needed: %s %s (no verified delete route)", h.kind, h.name)

			continue
		}

		if client.ValidatePrintableID(h.id) != nil {
			logf("manual cleanup needed: %s %s (unsafe id)", h.kind, h.name)

			continue
		}

		proxy.Register(h.id)

		status, _, err := rawRequest(http.MethodDelete, fmt.Sprintf(routes[h.kind], url.PathEscape(h.id)), nil, "dr-e2e-"+runID+"-sweep")
		if err != nil {
			logf("delete %s %s: %v", h.kind, h.id, err)

			continue
		}

		logf("deleted %s %s: %d", h.kind, h.id, status)

		if status == http.StatusConflict {
			conflicts = append(conflicts, h)
		}
	}

	return conflicts
}

func TestSweepPatternMatchesOnlyRunPrefixes(t *testing.T) {
	for v, want := range map[string]bool{
		"dr-e2e-0a1b2c3d-1": true, "/dr-e2e-0a1b2c3d-x": true, "dr-e2e-ZZZZZZZZ-1": false,
		"gctl-e2e-test-1": false, "demo-dr-e2e-0a1b2c3d-1": false, "dr-e2e-0a1b2c3-1": false,
	} {
		if sweepRE.MatchString(v) != want {
			t.Errorf("sweepRE(%q) = %v, want %v", v, !want, want)
		}
	}
}

// Amendment 2026-12-14: a run sweeps only its own objects. An object of
// another run (or a look-alike) never matches, whatever the current run is.
func TestSweepMatchesOnlyTheCurrentRun(t *testing.T) {
	const mine, theirs = "0a1b2c3d", "ffff0000"

	for v, want := range map[string]bool{
		"dr-e2e-0a1b2c3d-1": true, "/dr-e2e-0a1b2c3d-smoke": true,
		"dr-e2e-ffff0000-1": false, "dr-e2e-0a1b2c3d": false, "dr-e2e-0a1b2c3d1-x": false,
		"x-dr-e2e-0a1b2c3d-1": false, "DR-E2E-0A1B2C3D-1": false, "demo": false,
	} {
		if got := sweepMatches(v, mine); got != want {
			t.Errorf("sweepMatches(%q, mine) = %v, want %v", v, got, want)
		}
	}

	if sweepMatches("dr-e2e-ffff0000-1", mine) || !sweepMatches("dr-e2e-ffff0000-1", theirs) {
		t.Fatal("run ids must not cross")
	}

	for _, bad := range []string{"", "0A1B2C3D", "0a1b2c3", "0a1b2c3d0"} {
		if sweepMatches("dr-e2e-"+bad+"-1", bad) {
			t.Errorf("an invalid run id %q matched", bad)
		}
	}
}

// withSweepFake points the sweeper at a local fake behind a write-mode proxy
// for run 0a1b2c3d, with only the targets the test registers. The org/env
// base is the configured one, so the proxy's positional fence applies as
// it does live.
func withSweepFake(t *testing.T, handler http.HandlerFunc) *SafetyProxy {
	t.Helper()

	saved := struct {
		proxy           *SafetyProxy
		runID, token    string
		gamma, v2, auto string
		extra           []sweepTarget
		evidence        string
	}{proxy, runID, liveToken, gammaBase, v2Base, autoBase, extraSweepTargets, evidenceDir}

	t.Cleanup(func() {
		proxy, runID, liveToken = saved.proxy, saved.runID, saved.token
		gammaBase, v2Base, autoBase, extraSweepTargets = saved.gamma, saved.v2, saved.auto, saved.extra
		evidenceDir = saved.evidence
	})

	evidenceDir = t.TempDir()

	up := httptest.NewServer(handler)
	t.Cleanup(up.Close)

	p, err := NewSafetyProxy(up.URL, modeWrite, "0a1b2c3d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)

	proxy, runID, liveToken = p, "0a1b2c3d", "synthetic"
	setBases()

	extraSweepTargets = nil

	return p
}

// The sweeper lists a different run's object but never sweeps it: against a
// local fake, with this run's object and another run's object side by side,
// only this run's object is deleted.
func TestSweeperNeverDeletesAnotherRunsObject(t *testing.T) {
	var deleted []string

	var mu sync.Mutex

	p := withSweepFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			deleted = append(deleted, r.URL.Path)
			mu.Unlock()

			return
		}

		if r.URL.Path == gammaBase+"/modules/aim/agents" {
			_, _ = w.Write([]byte(`[{"id":"mine-1","name":"dr-e2e-0a1b2c3d-x"},{"id":"theirs-1","name":"dr-e2e-ffff0000-x"},{"id":"demo-1","name":"demo"}]`))

			return
		}

		w.WriteHeader(http.StatusNotFound)
	})

	registerSweepTarget(sweepTarget{"things", "{GAMMA}/modules/aim/agents", gamma.BareArray{}, "{GAMMA}/modules/aim/agents/%s", []string{"name"}})

	// The registered target is listed, with its base expanded.
	targets := sweepTargets()
	if last := targets[len(targets)-1]; last.name != "things" || last.list != gammaBase+"/modules/aim/agents" ||
		last.deleteFmt != gammaBase+"/modules/aim/agents/%s" {
		t.Fatalf("registered target not listed: %+v", last)
	}

	hits, err := targets[len(targets)-1].find(runID)
	if err != nil || len(hits) != 1 || hits[0].id != "mine-1" {
		t.Fatalf("hits = %+v (%v), want only this run's object", hits, err)
	}

	// Even a hit list that names another run's object deletes only ours.
	sweepDelete(t.Logf, append(hits, sweepHit{kind: "things", id: "theirs-1", name: "dr-e2e-ffff0000-x"}))

	if len(deleted) != 1 || deleted[0] != gammaBase+"/modules/aim/agents/mine-1" {
		t.Fatalf("deleted %v, want only the agent mine-1", deleted)
	}

	if len(p.Violations()) != 0 {
		t.Fatalf("fence violations: %v", p.Violations())
	}
}

// Review V-03: a target that cannot be listed is an error, never "0
// remaining", and the teardown then fails the run.
func TestSweepListFailureIsNotZeroRemaining(t *testing.T) {
	withSweepFake(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	found, remaining, err := sweepRun(t.Logf, true)
	if err == nil {
		t.Fatalf("every list failed, yet sweepRun reported found=%d remaining=%d and no error", found, remaining)
	}

	for _, st := range sweepTargets() {
		if !strings.Contains(err.Error(), st.name) {
			t.Errorf("error %q does not name target %s", err, st.name)
		}
	}

	if code := finish(0); code == 0 {
		t.Fatal("finish passed a write run whose teardown could not list its targets")
	}
}

// One failing target among good ones still makes the count unknown, and the
// good targets are still swept.
func TestSweepOneFailingTargetStillSweepsTheRest(t *testing.T) {
	var deleted []string

	var mu sync.Mutex

	gone := false

	withSweepFake(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		switch {
		case r.Method == http.MethodDelete:
			deleted = append(deleted, r.URL.Path)
			gone = true
		case r.URL.Path == gammaBase+"/modules/aim/agents" && !gone:
			_, _ = w.Write([]byte(`[{"id":"mine-1","name":"dr-e2e-0a1b2c3d-x"}]`))
		case r.URL.Path == gammaBase+"/modules/aim/agents":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	})

	registerSweepTarget(sweepTarget{"things", "{GAMMA}/modules/aim/agents", gamma.BareArray{}, "{GAMMA}/modules/aim/agents/%s", []string{"name"}})

	found, remaining, err := sweepRun(t.Logf, true)
	if err == nil || found != 1 || remaining != 0 || len(deleted) != 1 {
		t.Fatalf("found=%d remaining=%d err=%v deleted=%v; want 1, 0, an error and one delete", found, remaining, err, deleted)
	}
}
