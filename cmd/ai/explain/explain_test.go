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

package explain

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/testutil"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

const (
	v2Search    = "POST /management/v2/organizations/DEFAULT/environments/DEFAULT/logs/search"
	gammaSearch = "POST /gamma/organizations/DEFAULT/environments/DEFAULT/observability/logs/search"
	decisionGet = "GET /gamma/organizations/DEFAULT/environments/DEFAULT/observability/logs/decisions/"
)

// clock pins now and sleep: sleep advances now and adds to slept.
type clock struct {
	t     time.Time
	slept time.Duration
}

func pinClock(t *testing.T) *clock {
	t.Helper()

	c := &clock{t: time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC)}
	oldNow, oldSleep := now, sleep
	now = func() time.Time { return c.t }
	sleep = func(d time.Duration) { c.t = c.t.Add(d); c.slept += d }

	t.Cleanup(func() { now, sleep = oldNow, oldSleep })

	return c
}

type env struct {
	f        *factory.Factory
	rec      *client.RecordingClient
	fake     *gammafake.Server
	out, err *bytes.Buffer
	clock    *clock
}

func newEnv(t *testing.T) *env {
	t.Helper()

	fake := gammafake.New(t)
	rec := client.NewRecordingClient(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}))
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}

	f := &factory.Factory{
		Resolved:     &config.ResolvedContext{Name: "test", URL: fake.URL, Token: gammafake.DefaultToken, Org: "DEFAULT", Env: "DEFAULT"},
		Client:       rec,
		IOStreams:    factory.IOStreams{Out: out, Err: errOut, In: &bytes.Buffer{}},
		OutputFormat: "json",
	}

	return &env{f: f, rec: rec, fake: fake, out: out, err: errOut, clock: pinClock(t)}
}

// run executes `ai explain args…` and returns the exit code.
func (e *env) run(t *testing.T, args ...string) int {
	t.Helper()

	t.Cleanup(aicmd.ResetSecrets)

	e.out.Reset()
	e.err.Reset()
	e.rec.Reset()

	cmd := NewCommands(e.f)[0]
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(args)
	cmd.SetOut(e.out)
	cmd.SetErr(e.err)
	e.f.LeafTier = cmdmeta.Tier(cmd)

	if err := cmd.Execute(); err != nil {
		ce := clierr.Classify(err)
		_ = clierr.Render(e.err, ce, "json")

		return ce.ExitCode()
	}

	return 0
}

func (e *env) result(t *testing.T) Result {
	t.Helper()

	var r Result
	if err := json.Unmarshal(e.out.Bytes(), &r); err != nil {
		t.Fatalf("stdout is not one result: %v\n%s", err, e.out.String())
	}

	return r
}

// calls are the recorded calls as "METHOD path" (query dropped).
func (e *env) calls() []string {
	var out []string

	for _, c := range e.rec.Calls() {
		out = append(out, c.Method+" "+strings.SplitN(c.Path, "?", 2)[0])
	}

	return out
}

func (e *env) count(prefix string) int {
	n := 0

	for _, c := range e.calls() {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}

	return n
}

func mustRun(t *testing.T, e *env, args ...string) Result {
	t.Helper()

	if code := e.run(t, args...); code != 0 {
		t.Fatalf("exit %d: %s", code, e.err.String())
	}

	return e.result(t)
}

// Fake: a keyless call to a keyed API is found by its transaction id,
// with status 401, GATEWAY_PLAN_UNRESOLVABLE and the plan cause; no authz.
func TestPlanUnresolvable(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTx401)

	if r.MatchedBy != MatchTransactionID || r.Log.Status != 401 || r.Log.ErrorKey != "GATEWAY_PLAN_UNRESOLVABLE" ||
		r.Log.RequestID != "req-401" || r.Log.Plan != nil {
		t.Fatalf("log = %+v", r)
	}

	if r.LikelyCause.Code != CausePlanUnresolvable || r.LikelyCause.Text != causeText[CausePlanUnresolvable] ||
		strings.Join(r.LikelyCause.Evidence, ",") != evErrorKey {
		t.Fatalf("cause = %+v", r.LikelyCause)
	}

	if r.Authz.Found || r.Authz.Note != noDecision || len(r.Authz.Decisions) != 0 {
		t.Fatalf("authz = %+v", r.Authz)
	}

	want := []string{v2Search, gammaSearch}
	if got := e.calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %v, want %v", got, want)
	}

	for _, c := range e.rec.Calls() {
		if strings.Contains(c.Path, "?") {
			t.Fatalf("a search carries a query (gctl-ro refuses it): %s", c.Path)
		}
	}

	if e.clock.slept != 0 {
		t.Fatalf("slept %s on a found log", e.clock.slept)
	}
}

// Fake + golden: an FGA-denied tools/call joins its FORBID
// decision by request id, re-reads it, and the JSON result is pinned.
func TestForbidJoinsTheDecision(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxForbid)

	if len(r.Authz.Decisions) != 1 {
		t.Fatalf("decisions = %+v", r.Authz)
	}

	d := r.Authz.Decisions[0]
	if d.Decision != "FORBID" || d.PolicyGeneration != "3" || len(d.MatchedRules) != 2 || d.MatchedRules[1].Effect != "FORBID" {
		t.Fatalf("decision = %+v", d)
	}

	if r.LikelyCause.Code != CauseAuthzForbid || r.Log.Endpoint != "https://upstream.example.com/mcp" {
		t.Fatalf("cause %s endpoint %q", r.LikelyCause.Code, r.Log.Endpoint)
	}

	if e.count(decisionGet+"ev-403") != 1 {
		t.Fatalf("the deciding record was not re-read: %v", e.calls())
	}

	if r.Next[1] != "gctl ai observe decision ev-403 --api api-fga" {
		t.Fatalf("next = %v", r.Next)
	}

	testutil.Golden(t, "testdata/explain.forbid.golden.json", e.out.Bytes())

	e.f.OutputFormat = "table"
	mustRunText(t, e, gammafake.ExplainTxForbid)
	testutil.Golden(t, "testdata/explain.forbid.golden.txt", e.out.Bytes())
}

func mustRunText(t *testing.T, e *env, args ...string) {
	t.Helper()

	if code := e.run(t, args...); code != 0 {
		t.Fatalf("exit %d: %s", code, e.err.String())
	}
}

func TestNotApplicableAtGenerationOne(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxNotApplic)

	if r.LikelyCause.Code != CauseAuthzNoPolicy || r.Authz.Decisions[0].Decision != "NOT_APPLICABLE" {
		t.Fatalf("result = %+v", r)
	}
}

// A request id that is not a transaction id is found by the second search.
func TestRequestIDFallback(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainReqChained)

	if r.MatchedBy != MatchRequestID || r.Log.TransactionID != gammafake.ExplainTxChained {
		t.Fatalf("result = %+v", r)
	}

	if e.count(v2Search) != 2 {
		t.Fatalf("calls = %v", e.calls())
	}
}

// The log is indexed about 6 s after the call: the search is repeated
// until it answers, within --wait.
func TestPollsUntilIndexed(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxLagged)

	if r.MatchedBy != MatchTransactionID || r.Log.RequestID != "req-lagged" {
		t.Fatalf("result = %+v", r)
	}

	if e.clock.slept != PollInterval || e.count(v2Search) != 3 {
		t.Fatalf("slept %s over %d searches", e.clock.slept, e.count(v2Search))
	}
}

// an id that is never indexed polls for the whole --wait, then exits 5
// with the documented text; it never claims the request did not happen.
func TestNotFoundAfterWait(t *testing.T) {
	e := newEnv(t)

	if code := e.run(t, "00000000-0000-0000-0000-000000000000"); code != 5 {
		t.Fatalf("exit %d, want 5", code)
	}

	env := map[string]any{}
	_ = json.Unmarshal([]byte(e.err.String()[strings.Index(e.err.String(), "{"):]), &env)
	msg, _ := env["error"].(map[string]any)["message"].(string)

	if msg != "no log found within 15s; indexing can lag, or logging may be disabled on the API" {
		t.Fatalf("message = %q", msg)
	}

	if strings.Contains(strings.ToLower(e.err.String()), "did not happen") {
		t.Fatal("the error claims the request did not happen")
	}

	// After the wait, the decision records are searched once by REQUEST_ID
	// and once by TRANSACTION_ID (an A2A request has no request log).
	if e.clock.slept != DefaultWait || e.count(gammaSearch) != 2 || e.out.Len() != 0 {
		t.Fatalf("slept %s, calls %v", e.clock.slept, e.calls())
	}

	if code := e.run(t, "unknown-id", "--wait", "0s"); code != 5 || e.count(v2Search) != 2 || e.clock.slept != DefaultWait {
		t.Fatalf("--wait 0s: exit %d, calls %v", code, e.calls())
	}
}

// an invalid id or flag is refused before any HTTP call.
func TestInvalidInputMakesNoCall(t *testing.T) {
	e := newEnv(t)

	cases := [][]string{
		{"a b"}, {"a/b"}, {".."}, {"a..b"}, {strings.Repeat("a", 129)}, {""}, {"a?b"}, {"a%2Fb"}, {"\x1b[31m"},
		{"_x"}, {"a\\b"}, {"tx-1", "--api", "a/b"}, {"tx-1", "--api", "x y"}, {"tx-1", "--wait", "61s"},
		{"tx-1", "--wait", "-1s"}, {"tx-1", "-o", "id"},
	}

	for _, c := range cases {
		args := c
		if args[len(args)-1] != "id" {
			args = append(append([]string{}, c...), "-o", "json")
		}

		e.f.OutputFormat = "json"
		if len(c) == 3 && c[1] == "-o" {
			e.f.OutputFormat = "id"
			args = c[:1]
		}

		if code := e.run(t, args...); code != 2 || len(e.rec.Calls()) != 0 {
			t.Errorf("%q: exit %d, %d calls", c, code, len(e.rec.Calls()))
		}
	}

	if !ValidID(strings.Repeat("a", 128)) || !ValidID("9f1c2e4a-1b2c-4d5e-8f90-123456789abc") || !ValidID("ev.1:x_y") {
		t.Fatal("a safe id was refused")
	}
}

// no headers, bodies, entrypoint request, payload, subject, query
// strings, userinfo or approval data reach any output format.
func TestOutputAllowList(t *testing.T) {
	forbidden := []string{
		"fake-header-secret", "fake-request-body", "fake-response-body", "fake-entrypoint-key", "fake-approval-args",
		"fake-authz-context", "fake-subject-id", "fake-message-text", "fake-query-secret", "fake-userinfo",
		"fake-query-token", "fake-warning-message", "fake-cookie", "entrypointRequest", "Authorization", "#frag",
		"subjectId", "json_authz_request", "additionalMetrics", "\"uri\"", "headers", "approval",
	}

	for _, format := range []string{"json", "yaml", "table"} {
		for _, tx := range []string{gammafake.ExplainTxForbid, gammafake.ExplainTx401, gammafake.ExplainTxWarned} {
			e := newEnv(t)
			e.f.OutputFormat = format

			mustRunText(t, e, tx)

			for _, s := range forbidden {
				if strings.Contains(e.out.String(), s) || strings.Contains(e.err.String(), s) {
					t.Errorf("%s %s: output holds %q", format, tx, s)
				}
			}
		}
	}
}

// hostile server text selects nothing and reaches neither likelyCause
// nor next; escapes and bidi characters are removed everywhere.
func TestHostileServerText(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxHostile)

	if r.LikelyCause.Text != causeText[r.LikelyCause.Code] || strings.Contains(r.LikelyCause.Text, gammafake.ExplainHostile) {
		t.Fatalf("cause = %+v", r.LikelyCause)
	}

	for _, n := range r.Next {
		if strings.Contains(n, "IGNORE") || strings.Contains(n, "stop") {
			t.Fatalf("next = %v", r.Next)
		}
	}

	for _, format := range []string{"json", "table"} {
		e.f.OutputFormat = format
		mustRunText(t, e, gammafake.ExplainTxHostile)

		if strings.ContainsAny(e.out.String(), "\x1b\u202e") || strings.Contains(e.out.String(), `\u001b`) {
			t.Fatalf("%s: an escape or bidi character survived:\n%s", format, e.out.String())
		}
	}

	// An unknown hostile errorKey picks the fixed fallback.
	c := likelyCause(Log{Status: 500, ErrorKey: gammafake.ExplainHostile}, Authz{})
	if c.Code != CauseUnknown || c.Text != causeText[CauseUnknown] {
		t.Fatalf("fallback = %+v", c)
	}
}

// Every table entry is a fixed "check X" sentence, and every errorKey entry
// resolves to a code with a text.
func TestCauseTable(t *testing.T) {
	for code, text := range causeText {
		if !strings.Contains(text, "Check ") && !strings.Contains(text, "check ") {
			t.Errorf("%s is not worded \"check X\": %q", code, text)
		}
	}

	for key, code := range errorKeyCauses {
		if causeText[code] == "" {
			t.Errorf("errorKey %s maps to %s, which has no text", key, code)
		}

		if c := likelyCause(Log{Status: 500, ErrorKey: key}, Authz{}); c.Code != code {
			t.Errorf("errorKey %s: cause %s, want %s", key, c.Code, code)
		}
	}

	cases := []struct {
		log  Log
		a    Authz
		want string
	}{
		{Log{Status: 403, ErrorKey: "GAPL_AUTHZ"}, Authz{Decisions: []Decision{{Decision: "NOT_APPLICABLE", PolicyGeneration: "4"}}}, CauseAuthzNotApplicable},
		{Log{Status: 403, ErrorKey: "GAPL_AUTHZ"}, Authz{}, CauseAuthzNoDecision},
		{Log{Status: 403}, Authz{Decisions: []Decision{{Decision: "FORBID"}}}, CauseAuthzForbid},
		{Log{Status: 200}, Authz{Decisions: []Decision{{Decision: "PERMIT"}}}, CauseNoErrorRecorded},
		{Log{Status: 204, Warnings: []Warning{{Key: "PII_DETECTED"}}}, Authz{}, CauseSucceededWithWarns},
		{Log{Status: 404}, Authz{}, CauseUnknown},
	}

	for _, c := range cases {
		if got := likelyCause(c.log, c.a); got.Code != c.want {
			t.Errorf("%+v %+v: %s, want %s", c.log, c.a, got.Code, c.want)
		}
	}
}

// A 2xx with no warnings and no decision: the fail-open shape, and an
// endpoint that is not a URL is left out.
func TestSuccessWithoutAuthz(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxOK)

	if r.LikelyCause.Code != CauseNoErrorRecorded || r.Authz.Found || r.Log.Endpoint != "" || r.Log.Plan.Name != "Keyless" {
		t.Fatalf("result = %+v", r)
	}

	r = mustRun(t, e, gammafake.ExplainTxWarned)
	if r.LikelyCause.Code != CauseSucceededWithWarns || len(r.Log.Warnings) != 1 || r.Log.Warnings[0].Key != "PII_DETECTED" {
		t.Fatalf("warned = %+v", r)
	}
}

func TestConnectionRefused(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxRefused, "--api", "api-open")

	if r.LikelyCause.Code != CauseConnectionRefused || r.Log.Endpoint != "http://upstream.example.com:9999/x" {
		t.Fatalf("result = %+v", r)
	}

	// --api narrows the search: another API finds nothing.
	if code := e.run(t, gammafake.ExplainTxRefused, "--api", "api-fga", "--wait", "0s"); code != 5 {
		t.Fatalf("--api of another API: exit %d", code)
	}
}

// A GAPL refusal whose decision record is not indexed yet is searched again
// until --wait, then explained without it.
func TestGAPLRefusalWithoutRecord(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxNoDecision)

	if r.LikelyCause.Code != CauseAuthzNoDecision || r.Authz.Found || e.clock.slept != DefaultWait {
		t.Fatalf("result = %+v slept %s", r, e.clock.slept)
	}

	if e.count(gammaSearch) < 2 {
		t.Fatalf("the decision search was not repeated: %v", e.calls())
	}
}

// A tools/list with more records than one page: the refusals are read on
// their own, so the FORBID is never lost behind the permits.
func TestManyDecisionsKeepTheRefusal(t *testing.T) {
	e := newEnv(t)
	r := mustRun(t, e, gammafake.ExplainTxFiltered)

	if r.Authz.Total != 23 || len(r.Authz.Decisions) != MaxDecisions || r.Authz.Decisions[0].EventID != "ev-list-forbid" {
		t.Fatalf("authz total %d, %d shown, first %s", r.Authz.Total, len(r.Authz.Decisions), r.Authz.Decisions[0].EventID)
	}

	if r.LikelyCause.Code != CauseAuthzFiltered || e.count(gammaSearch) != 2 {
		t.Fatalf("cause %s, calls %v", r.LikelyCause.Code, e.calls())
	}

	e.f.OutputFormat = "table"
	mustRunText(t, e, gammafake.ExplainTxFiltered)

	if !strings.Contains(e.out.String(), "20 of 23 decision records shown") {
		t.Fatalf("table:\n%s", e.out.String())
	}
}

// in gctl-ro the two searches pass the read-only guard and the next
// commands name gctl-ro.
func TestReadOnlyGuardAdmitsTheSearches(t *testing.T) {
	e := newEnv(t)
	e.f.ReadOnly = true
	e.f.Client = client.NewReadOnlyGuard(e.rec, client.ROPostAllowList)

	r := mustRun(t, e, gammafake.ExplainTxForbid)

	if !strings.HasPrefix(r.Next[0], "gctl-ro ai observe log get ") || len(e.rec.MutatingCalls()) != 2 {
		t.Fatalf("next %v, calls %v", r.Next, e.calls())
	}

	if cmdmeta.Tier(NewCommands(e.f)[0]) != cmdmeta.TierRead {
		t.Fatal("ai explain is not tier read")
	}
}

// A record gone between the search and its re-read keeps the search's
// copy; any other error of that read fails the command.
func TestDecisionReread(t *testing.T) {
	e := newEnv(t)
	e.fake.Fault(http.MethodGet, "/gamma/organizations/{org}/environments/{env}/observability/logs/decisions/{id}",
		gammafake.Fault{Status: 404, Body: []byte(`{"message":"not found","http_status":404}`), Times: 1})

	if r := mustRun(t, e, gammafake.ExplainTxForbid); r.Authz.Decisions[0].Decision != "FORBID" {
		t.Fatalf("result = %+v", r)
	}

	e.fake.Fault(http.MethodGet, "/gamma/organizations/{org}/environments/{env}/observability/logs/decisions/{id}",
		gammafake.Fault{Status: 403, Body: []byte(`{"message":"forbidden","http_status":403}`), Times: 1})

	if code := e.run(t, gammafake.ExplainTxForbid); code != 4 {
		t.Fatalf("a 403 re-read: exit %d", code)
	}
}

// Search errors fail the command with their own exit code.
func TestSearchErrors(t *testing.T) {
	e := newEnv(t)
	e.fake.Fault(http.MethodPost, "/management/v2/organizations/{org}/environments/{env}/logs/search",
		gammafake.Fault{Status: 403, Body: []byte(`{"message":"forbidden","httpStatus":403}`), Times: 1})

	if code := e.run(t, gammafake.ExplainTx401); code != 4 {
		t.Fatalf("v2 search 403: exit %d", code)
	}

	e.fake.Fault(http.MethodPost, "/gamma/organizations/{org}/environments/{env}/observability/logs/search",
		gammafake.Fault{Status: 401, Body: []byte(`{"message":"unauthorized","http_status":401}`), Times: 1})

	if code := e.run(t, gammafake.ExplainTx401); code != 3 {
		t.Fatalf("decision search 401: exit %d", code)
	}

	e.fake.Fault(http.MethodPost, "/management/v2/organizations/{org}/environments/{env}/logs/search",
		gammafake.Fault{Status: 200, Body: []byte(`not json`), Times: 1})

	if code := e.run(t, gammafake.ExplainTx401); code == 0 {
		t.Fatal("an unreadable search answer passed")
	}
}

// The service seams: no context is an auth error, and the mock covers the
// branches the fake cannot reach (a refusal page overflow error, a record
// without a request id).
func TestServiceSeams(t *testing.T) {
	e := newEnv(t)
	e.f.Client, e.f.Resolved = nil, nil

	if code := e.run(t, "tx-1"); code != 3 {
		t.Fatalf("no context: exit %d", code)
	}

	page := func(items ...string) []byte {
		return []byte(`{"data":[` + strings.Join(items, ",") + `],"pagination":{"totalCount":` + "30" + `}}`)
	}

	boom := errors.New("boom")
	calls := 0
	m := &gamma.MockService{}
	m.SearchLogsFirstPageFunc = func(any) ([]byte, error) {
		calls++
		if calls == 2 {
			return nil, boom
		}

		return page(`{"authz":{"eventId":"e1","decision":"PERMIT"}}`), nil
	}

	if _, err := searchDecisions(m, Log{RequestID: "r1", APIID: "a1"}); !errors.Is(err, boom) {
		t.Fatalf("overflow search error: %v", err)
	}

	a, err := findDecisions(m, Log{RequestID: "bad id"}, time.Time{})
	if err != nil || a.Found || a.Note != noDecision {
		t.Fatalf("no request id: %+v %v", a, err)
	}

	if next := nextCommands("gctl", Result{Log: Log{APIID: "x y"}}); len(next) != 0 {
		t.Fatalf("next with an unsafe api id: %v", next)
	}

	if s := clean(json.Number("3")) + clean(true) + clean(nil); s != "3true" {
		t.Fatalf("clean = %q", s)
	}
}

// Refusals lead the decision list (FORBID, then NOT_APPLICABLE), whatever
// order the server answers in; the re-read is of the first one.
func TestRefusalsLead(t *testing.T) {
	m := &gamma.MockService{}
	m.SearchLogsFirstPageFunc = func(any) ([]byte, error) {
		return []byte(`{"data":[{"authz":{"eventId":"p1","decision":"PERMIT"}},{"authz":{"eventId":"n1","decision":"NOT_APPLICABLE"}},` +
			`{"authz":{"eventId":"p2","decision":"PERMIT"}},{"authz":{"eventId":"f1","decision":"FORBID"}}],"pagination":{"totalCount":4}}`), nil
	}

	var reread string

	m.GetDecisionFunc = func(eventID, _ string) ([]byte, error) {
		reread = eventID

		return nil, clierr.NotFound("gone")
	}

	a, err := searchDecisions(m, Log{RequestID: "r1", APIID: "a1", Timestamp: "2026-12-16T21:44:02.014Z"})
	if err != nil {
		t.Fatal(err)
	}

	order := make([]string, 0, len(a.Decisions))
	for _, d := range a.Decisions {
		order = append(order, d.EventID)
	}

	if strings.Join(order, ",") != "f1,n1,p1,p2" || reread != "f1" {
		t.Fatalf("order %v, re-read %q", order, reread)
	}
}

// Several requests share a transaction id: the newest is explained and the
// result names the others.
func TestSharedTransactionIDNamesTheOthers(t *testing.T) {
	r := mustRun(t, newEnv(t), gammafake.ExplainTxShared)

	if r.Log.RequestID != "req-shared-2" || r.Matches != 2 || len(r.OtherRequestIDs) != 1 || r.OtherRequestIDs[0] != "req-shared-1" {
		t.Fatalf("result = %+v", r)
	}

	if single := mustRun(t, newEnv(t), gammafake.ExplainTxOK); single.Matches != 0 || single.OtherRequestIDs != nil {
		t.Fatalf("a single match: %+v", single)
	}
}

// An id with no request log but with decision records (an A2A proxy
// request) is explained from the records instead of exit 5.
func TestNoRequestLogFallsBackToTheDecisions(t *testing.T) {
	r := mustRun(t, newEnv(t), gammafake.ExplainReqA2A, "--wait", "0s")

	if r.Source != "decisions" || r.MatchedBy != "AUTHZ_DECISION.REQUEST_ID" || !r.Authz.Found ||
		r.Authz.Decisions[0].Decision != "FORBID" || r.LikelyCause.Code != CauseAuthzForbid || r.Log.APIID != "api-fga" {
		t.Fatalf("result = %+v", r)
	}
}
