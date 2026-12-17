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

package aicmd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

const testPath = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog/agents/a1"

// runPlanned is a minimal W/D leaf body: read the before-state, plan one
// mutating call, confirm, then call. It mirrors what area WPs will write.
func runPlanned(f *factory.Factory, tier string, opts ConfirmOpts) error {
	before, err := f.Client.Get(testPath)
	if err != nil {
		return err
	}

	plan := NewPlan("ai agent stop", tier, TargetOf(f)).Add(PlanItem{
		Action: "stop", Method: http.MethodPost, Path: testPath + "/_stop", ID: "a1", BeforeDigest: BeforeDigest(before),
	})

	proceed, err := Confirm(f, opts, plan)
	if err != nil || !proceed {
		return err
	}

	_, err = f.Client.Post(testPath+"/_stop", nil)

	return err
}

func agentServer(state string) *client.FakeClient {
	return &client.FakeClient{
		GetFunc:  func(string) ([]byte, error) { return []byte(`{"id":"a1","switchState":"` + state + `"}`), nil },
		PostFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil },
	}
}

func code(err error) int {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).ExitCode()
}

// tokenFor obtains a token the way an agent does: the exit-2 envelope.
func tokenFor(t *testing.T, ctx string, protected bool, tier string) string {
	t.Helper()

	f, _ := testFactory(client.NewRecordingClient(agentServer("RUNNING")), ctx, protected)

	err := runPlanned(f, tier, ConfirmOpts{})

	ce, ok := clierr.As(err)
	if !ok || ce.Code != clierr.CodeUsage {
		t.Fatalf("expected a confirmation-required usage error, got %v", err)
	}

	details, _ := ce.Details.(map[string]any)
	if details["reason"] != reasonConfirm {
		t.Fatalf("details.reason = %v", details["reason"])
	}

	tok, _ := details["confirmToken"].(string)

	return tok
}

// TestConfirmationMatrix is acceptance 6 / SEC-05: zero mutating calls on
// every refusal, exactly the planned call on a valid token.
func TestConfirmationMatrix(t *testing.T) {
	stdinIsTerminal = func(io.Reader) bool { return false }
	t.Cleanup(func() { stdinIsTerminal = defaultStdinIsTerminal })

	valid := tokenFor(t, "ctx-a", false, cmdmeta.TierDangerous)
	otherCtx := tokenFor(t, "ctx-b", false, cmdmeta.TierDangerous)

	tests := []struct {
		opts      ConfirmOpts
		name      string
		wantCode  int
		wantPosts int
	}{
		{name: "no flag", opts: ConfirmOpts{}, wantCode: 2},
		{name: "wrong token", opts: ConfirmOpts{Confirm: "gct1.1700000000.0000000000000000"}, wantCode: 6},
		{name: "malformed token", opts: ConfirmOpts{Confirm: "yes"}, wantCode: 6},
		{name: "non-TTY --yes", opts: ConfirmOpts{Yes: true}, wantCode: 2},
		{name: "token from another context", opts: ConfirmOpts{Confirm: otherCtx}, wantCode: 6},
		{name: "valid token", opts: ConfirmOpts{Confirm: valid}, wantCode: 0, wantPosts: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := client.NewRecordingClient(agentServer("RUNNING"))
			f, _ := testFactory(rec, "ctx-a", false)

			err := runPlanned(f, cmdmeta.TierDangerous, tt.opts)
			if got := code(err); got != tt.wantCode {
				t.Fatalf("exit = %d, want %d (%v)", got, tt.wantCode, err)
			}

			if got := len(rec.MutatingCalls()); got != tt.wantPosts {
				t.Fatalf("mutating calls = %d, want %d: %v", got, tt.wantPosts, rec.MutatingCalls())
			}

			if tt.wantPosts == 1 && rec.MutatingCalls()[0].String() != "POST "+testPath+"/_stop" {
				t.Fatalf("unexpected call %s", rec.MutatingCalls()[0])
			}
		})
	}
}

func TestExpiredTokenIsRefused(t *testing.T) {
	valid := tokenFor(t, "ctx-a", false, cmdmeta.TierDangerous)

	now = func() time.Time { return time.Now().Add(TokenTTL + time.Second) }
	t.Cleanup(func() { now = time.Now })

	rec := client.NewRecordingClient(agentServer("RUNNING"))
	f, _ := testFactory(rec, "ctx-a", false)

	if got := code(runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Confirm: valid})); got != 6 {
		t.Fatalf("expired token exit = %d, want 6", got)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("an expired token made a mutating call")
	}
}

func TestTokenFromTheFutureIsRefused(t *testing.T) {
	now = func() time.Time { return time.Now().Add(time.Hour) }
	future := tokenFor(t, "ctx-a", false, cmdmeta.TierDangerous)
	now = time.Now

	f, _ := testFactory(client.NewRecordingClient(agentServer("RUNNING")), "ctx-a", false)
	if got := code(runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Confirm: future})); got != 6 {
		t.Fatalf("future token exit = %d, want 6", got)
	}
}

// TestPlanChangeInvalidatesToken: the before-state is part of the plan, so a
// token issued before someone else changed the object no longer runs (TOCTOU).
func TestPlanChangeInvalidatesToken(t *testing.T) {
	tok := tokenFor(t, "ctx-a", false, cmdmeta.TierDangerous)

	rec := client.NewRecordingClient(agentServer("STOPPED"))
	f, _ := testFactory(rec, "ctx-a", false)

	if got := code(runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Confirm: tok})); got != 6 {
		t.Fatalf("changed plan exit = %d, want 6", got)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("a stale token made a mutating call")
	}
}

func TestTTYYesProceeds(t *testing.T) {
	stdinIsTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { stdinIsTerminal = defaultStdinIsTerminal })

	rec := client.NewRecordingClient(agentServer("RUNNING"))
	f, _ := testFactory(rec, "ctx-a", false)

	if err := runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Yes: true}); err != nil {
		t.Fatal(err)
	}

	if len(rec.MutatingCalls()) != 1 {
		t.Fatal("--yes on a TTY must proceed")
	}
}

func TestWriteTierNeedsConfirmationOnlyOnProtectedContexts(t *testing.T) {
	rec := client.NewRecordingClient(agentServer("RUNNING"))
	f, _ := testFactory(rec, "ctx-a", false)

	if err := runPlanned(f, cmdmeta.TierWrite, ConfirmOpts{}); err != nil || len(rec.MutatingCalls()) != 1 {
		t.Fatalf("unprotected W op must run: err=%v calls=%d", err, len(rec.MutatingCalls()))
	}

	rec = client.NewRecordingClient(agentServer("RUNNING"))
	f, _ = testFactory(rec, "prod", true)

	if got := code(runPlanned(f, cmdmeta.TierWrite, ConfirmOpts{})); got != 2 || len(rec.MutatingCalls()) != 0 {
		t.Fatalf("protected W op without token: exit=%d calls=%d, want 2/0", got, len(rec.MutatingCalls()))
	}

	tok := tokenFor(t, "prod", true, cmdmeta.TierWrite)
	rec = client.NewRecordingClient(agentServer("RUNNING"))
	f, _ = testFactory(rec, "prod", true)

	if err := runPlanned(f, cmdmeta.TierWrite, ConfirmOpts{Confirm: tok}); err != nil || len(rec.MutatingCalls()) != 1 {
		t.Fatalf("protected W op with token: err=%v calls=%d", err, len(rec.MutatingCalls()))
	}
}

// TestDryRunPrintsPlanAndSameTokenShape: --dry-run prints the plan with its
// token on stdout, exits 0 and makes no mutating call; the token confirms.
func TestDryRunPrintsPlanAndToken(t *testing.T) {
	rec := client.NewRecordingClient(agentServer("RUNNING"))
	f, s := testFactory(rec, "ctx-a", false)

	if err := runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{DryRun: true}); err != nil {
		t.Fatal(err)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("--dry-run made a mutating call")
	}

	var plan Plan
	if err := json.Unmarshal(s.out.Bytes(), &plan); err != nil {
		t.Fatalf("stdout is not a plan: %v\n%s", err, s.out.String())
	}

	if !plan.DryRun || !strings.HasPrefix(plan.ConfirmToken, "gct1.") || plan.Target.Host != "https://apim.example.com:8443" {
		t.Fatalf("plan = %+v", plan)
	}

	if strings.Contains(s.out.String(), "user") || strings.Contains(s.out.String(), "pw@") {
		t.Fatal("plan target leaks URL userinfo")
	}

	rec = client.NewRecordingClient(agentServer("RUNNING"))
	f, _ = testFactory(rec, "ctx-a", false)

	if err := runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Confirm: plan.ConfirmToken}); err != nil || len(rec.MutatingCalls()) != 1 {
		t.Fatalf("dry-run token did not confirm: %v", err)
	}
}

func TestVersionIsBoundIntoToken(t *testing.T) {
	tok := tokenFor(t, "ctx-a", false, cmdmeta.TierDangerous)

	f, _ := testFactory(client.NewRecordingClient(agentServer("RUNNING")), "ctx-a", false)
	f.Version = "2.0.0"

	var ce *clierr.Error
	if err := runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Confirm: tok}); !errors.As(err, &ce) || ce.Code != clierr.CodeConflict {
		t.Fatalf("token from another CLI version accepted: %v", err)
	}
}

// plannedWithBody is runPlanned for an update whose body and note come from
// the caller (a policy text, an -f file).
func plannedWithBody(f *factory.Factory, body map[string]any, note string, opts ConfirmOpts) error {
	before, err := f.Client.Get(testPath)
	if err != nil {
		return err
	}

	plan := NewPlan("ai authz policy update", cmdmeta.TierDangerous, TargetOf(f)).Add(PlanItem{
		Action: "update", Method: http.MethodPut, Path: testPath, ID: "a1",
		BeforeDigest: BeforeDigest(before), BodyDigest: BodyDigest(body),
	}).Note(note)

	proceed, err := Confirm(f, opts, plan)
	if err != nil || !proceed {
		return err
	}

	_, err = f.Client.Put(testPath, body)

	return err
}

// SR2-05: a token from a benign plan does not confirm a different body or a
// different note on the same path (exit 6, zero mutating calls).
func TestTokenBindsBodyAndNotes(t *testing.T) {
	benign := map[string]any{"policyText": `permit(principal == User::"a", action, resource);`}
	evil := map[string]any{"policyText": `permit(principal, action, resource);`}

	f, s := testFactory(client.NewRecordingClient(agentServer("RUNNING")), "ctx-a", false)
	if err := plannedWithBody(f, benign, "benign", ConfirmOpts{DryRun: true}); err != nil {
		t.Fatal(err)
	}

	var plan Plan
	if err := json.Unmarshal(s.out.Bytes(), &plan); err != nil || plan.ConfirmToken == "" {
		t.Fatalf("no dry-run plan: %v\n%s", err, s.out.String())
	}

	tests := []struct {
		body     map[string]any
		name     string
		note     string
		wantCode int
		wantPuts int
	}{
		{name: "same body and note", body: benign, note: "benign", wantCode: 0, wantPuts: 1},
		{name: "different body", body: evil, note: "benign", wantCode: 6},
		{name: "different note", body: benign, note: "evil", wantCode: 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := agentServer("RUNNING")
			srv.PutFunc = func(string, any) ([]byte, error) { return []byte(`{}`), nil }
			rec := client.NewRecordingClient(srv)
			f, _ := testFactory(rec, "ctx-a", false)

			err := plannedWithBody(f, tt.body, tt.note, ConfirmOpts{Confirm: plan.ConfirmToken})
			if got := code(err); got != tt.wantCode {
				t.Fatalf("exit = %d, want %d (%v)", got, tt.wantCode, err)
			}

			if got := len(rec.MutatingCalls()); got != tt.wantPuts {
				t.Fatalf("mutating calls = %d, want %d", got, tt.wantPuts)
			}
		})
	}
}

func TestBodyDigestIsCanonicalAndRedacted(t *testing.T) {
	a := BodyDigest(map[string]any{"a": 1, "b": "x"})
	if b := BodyDigest([]byte(`{"b":"x","a":1}`)); a != b {
		t.Errorf("key order changed the digest: %s vs %s", a, b)
	}

	if BodyDigest(map[string]any{"a": 1}) == BodyDigest(map[string]any{"a": 2}) {
		t.Error("different bodies share a digest")
	}

	// Redacted first: the digest never depends on a secret value alone.
	if BodyDigest(map[string]any{"clientSecret": "one"}) != BodyDigest(map[string]any{"clientSecret": "two"}) {
		t.Error("the digest depends on a secret value")
	}
}

// SR2-09(b): a dangerous leaf that builds a "write" plan is still confirmed
// as dangerous: the leaf's base tier is a floor.
func TestLeafTierIsAFloor(t *testing.T) {
	stdinIsTerminal = func(io.Reader) bool { return false }
	t.Cleanup(func() { stdinIsTerminal = defaultStdinIsTerminal })

	rec := client.NewRecordingClient(agentServer("RUNNING"))
	f, _ := testFactory(rec, "ctx-a", false)
	f.LeafTier = cmdmeta.TierDangerous

	if got := code(runPlanned(f, cmdmeta.TierWrite, ConfirmOpts{})); got != 2 {
		t.Fatalf("write plan from a dangerous leaf: exit %d, want 2", got)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("the under-tiered plan made a mutating call")
	}

	// A leaf tier lower than the plan never lowers the plan.
	f, _ = testFactory(client.NewRecordingClient(agentServer("RUNNING")), "ctx-a", false)
	f.LeafTier = cmdmeta.TierRead

	if got := code(runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{})); got != 2 {
		t.Fatalf("dangerous plan from a read leaf: exit %d, want 2", got)
	}
}

// F1 / SR2-01: in text mode the refusal prints the plan before the hint
// that carries the token; the hint names the right place in each mode.
func TestRefusalShowsThePlanInEveryFormat(t *testing.T) {
	stdinIsTerminal = func(io.Reader) bool { return false }
	t.Cleanup(func() { stdinIsTerminal = defaultStdinIsTerminal })

	for _, format := range []string{"table", "id", "json", "yaml"} {
		f, _ := testFactory(client.NewRecordingClient(agentServer("RUNNING")), "ctx-a", false)
		f.OutputFormat = format

		for _, opts := range []ConfirmOpts{{}, {Yes: true}} {
			ce, ok := clierr.As(runPlanned(f, cmdmeta.TierDangerous, opts))
			if !ok {
				t.Fatalf("%s: no refusal", format)
			}

			var buf strings.Builder
			if err := clierr.Render(&buf, ce, format); err != nil {
				t.Fatal(err)
			}

			out := buf.String()
			plan := strings.Index(out, testPath+"/_stop")
			token := strings.Index(out, "gct1.")

			if plan < 0 || token < 0 {
				t.Fatalf("%s: plan visible=%v token visible=%v:\n%s", format, plan >= 0, token >= 0, out)
			}

			if !IsStructured(format) && (plan > token || !strings.Contains(out, "review the plan above")) {
				t.Errorf("%s: the plan must precede the token and the hint must point at it:\n%s", format, out)
			}

			if IsStructured(format) && !strings.Contains(out, "error.details.plan") {
				t.Errorf("%s: hint must point at error.details.plan:\n%s", format, out)
			}
		}
	}
}

// SEC3-R3-04: a token minted for one APIM instance does not confirm the same
// plan on another instance served from the same host under a different path
// (exit 6, zero mutating calls); the same instance with a trailing slash is
// the same target.
func TestTokenBindsTheBasePath(t *testing.T) {
	staging, _ := testFactory(client.NewRecordingClient(agentServer("RUNNING")), "env", false)
	staging.Resolved.URL = "https://h.example.com/staging"

	err := runPlanned(staging, cmdmeta.TierDangerous, ConfirmOpts{})

	ce, ok := clierr.As(err)
	if !ok {
		t.Fatalf("expected a refusal, got %v", err)
	}

	tok, _ := ce.Details.(map[string]any)["confirmToken"].(string)

	for url, want := range map[string]int{
		"https://h.example.com/prod":     6,
		"https://h.example.com":          6,
		"https://h.example.com/staging/": 0,
	} {
		rec := client.NewRecordingClient(agentServer("RUNNING"))
		f, _ := testFactory(rec, "env", false)
		f.Resolved.URL = url

		if got := code(runPlanned(f, cmdmeta.TierDangerous, ConfirmOpts{Confirm: tok})); got != want {
			t.Errorf("%s: exit %d, want %d", url, got, want)
		}

		if posts := len(rec.Calls()) - 1; want != 0 && posts != 0 {
			t.Errorf("%s: %d mutating call(s) after a refused token", url, posts)
		}
	}
}
