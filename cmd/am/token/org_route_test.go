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

package token

import (
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

const (
	orgRoute    = "/management/organizations/DEFAULT/users/user-1/tokens"
	domainRoute = "/management/organizations/DEFAULT/environments/DEFAULT/domains/test-domain/users/user-1/tokens"
)

func notFound() error { return &client.APIError{Status: 404, Message: "resource not found (HTTP 404)"} }

// am token called a route under the security domain that AM does
// not serve (bare 404). It now calls the organization route.
func TestTokenCommandsUseTheOrganizationRoute(t *testing.T) {
	var calls []string

	fake := &client.FakeClient{
		GetFunc: func(p string) ([]byte, error) { calls = append(calls, "GET "+p); return []byte(`[{"id":"t-1"}]`), nil },
		PostFunc: func(p string, _ any) ([]byte, error) {
			calls = append(calls, "POST "+p)
			return []byte(`{"id":"t-2"}`), nil
		},
		DeleteFunc: func(p string) error { calls = append(calls, "DELETE "+p); return nil },
	}

	f, out := newTestFactory(fake, false)

	for _, args := range [][]string{{"list", "--user", "user-1"}, {"create", "--user", "user-1"}, {"revoke", "t-1", "--user", "user-1"}} {
		cmd := NewTokenCmd(f)
		cmd.SetArgs(args)

		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}

	want := []string{"GET " + orgRoute, "POST " + orgRoute, "DELETE " + orgRoute + "/t-1"}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls %v, want %v", calls, want)
	}

	if !strings.Contains(out.String(), "t-1") || !strings.Contains(out.String(), "revoked") {
		t.Errorf("output %q", out.String())
	}
}

func TestTokenListFallsBackOnceThenExplains(t *testing.T) {
	var calls []string

	fake := &client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		calls = append(calls, p)
		if p == domainRoute {
			return []byte(`[{"id":"legacy"}]`), nil
		}

		return nil, notFound()
	}}

	f, out := newTestFactory(fake, false)
	if err := runList(f, "user-1"); err != nil || !strings.Contains(out.String(), "legacy") {
		t.Fatalf("fallback: %v %q", err, out.String())
	}

	if strings.Join(calls, "|") != orgRoute+"|"+domainRoute {
		t.Errorf("calls %v", calls)
	}

	// Both routes 404: one not-found error naming what the command manages.
	fake.GetFunc = func(string) ([]byte, error) { return nil, notFound() }
	f, _ = newTestFactory(fake, false)

	ce := clierr.Classify(runList(f, "user-1"))
	if ce.Code != clierr.CodeNotFound || !strings.Contains(ce.Hint, "am user disable") {
		t.Errorf("both 404: %+v", ce)
	}

	// No domain: no fallback call.
	calls = nil
	fake.GetFunc = func(p string) ([]byte, error) { calls = append(calls, p); return nil, notFound() }
	f, _ = newTestFactory(fake, false)
	f.Resolved.Domain = ""

	if err := runList(f, "user-1"); clierr.Classify(err).Code != clierr.CodeNotFound || len(calls) != 1 {
		t.Errorf("no domain: %v, calls %v", err, calls)
	}

	// Another error on either route is returned as is.
	fake.GetFunc = func(p string) ([]byte, error) {
		if p == orgRoute {
			return nil, notFound()
		}

		return nil, errors.New("boom")
	}
	f, _ = newTestFactory(fake, false)

	if err := runList(f, "user-1"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("domain error: %v", err)
	}

	fake.GetFunc = func(string) ([]byte, error) { return nil, errors.New("down") }
	f, _ = newTestFactory(fake, false)

	if err := runList(f, "user-1"); err == nil || !strings.Contains(err.Error(), "down") {
		t.Errorf("org error: %v", err)
	}
}

func TestTokenRevokeNotFoundAndHelp(t *testing.T) {
	fake := &client.FakeClient{DeleteFunc: func(string) error { return notFound() }}
	f, _ := newTestFactory(fake, false)

	ce := clierr.Classify(runRevoke(f, "user-1", "t-9"))
	if ce.Code != clierr.CodeNotFound || !strings.Contains(ce.Hint, "am token list") {
		t.Errorf("revoke 404: %+v", ce)
	}

	fake.DeleteFunc = func(string) error { return errors.New("down") }
	f, _ = newTestFactory(fake, false)

	if err := runRevoke(f, "user-1", "t-9"); err == nil || clierr.Classify(err).Code == clierr.CodeNotFound {
		t.Errorf("revoke error: %v", err)
	}

	long := NewTokenCmd(f).Long
	for _, want := range []string{"organization user", "not the OAuth tokens", "am user disable"} {
		if !strings.Contains(long, want) {
			t.Errorf("am token --help lacks %q", want)
		}
	}

	if NewTokenCmdRO(f).Long != long {
		t.Error("gctl-ro am token help differs")
	}
}
