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

package automation

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// The module-API surface: Get redacts, the …Unredacted methods pass the
// raw body through, and every path is built under the context's org/env.
func TestREST(t *testing.T) {
	var posted, put any

	fake := &client.FakeClient{
		GetFunc:    func(string) ([]byte, error) { return []byte(`{"name":"n","clientSecret":"literal-secret-0001"}`), nil },
		PostFunc:   func(_ string, b any) ([]byte, error) { posted = b; return []byte(`{"id":"1"}`), nil },
		PutFunc:    func(_ string, b any) ([]byte, error) { put = b; return []byte(`{"id":"1"}`), nil },
		DeleteFunc: func(string) error { return nil },
	}

	c, rec := newClient(fake)
	r := c.REST()

	coll, err := r.Module("aim").Lit("providers").Build()
	if err != nil || coll != "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/providers" {
		t.Fatalf("module path %q %v", coll, err)
	}

	if v2, _ := r.V2().Lit("apis").Build(); v2 != "/management/v2/organizations/DEFAULT/environments/DEFAULT/apis" {
		t.Fatalf("v2 path %q", v2)
	}

	if v1, _ := r.V1().Lit("applications").Build(); v1 != "/management/organizations/DEFAULT/environments/DEFAULT/applications" {
		t.Fatalf("v1 path %q", v1)
	}

	if g, _ := r.Gamma().Lit("guardrails").Build(); g != "/gamma/organizations/DEFAULT/environments/DEFAULT/guardrails" {
		t.Fatalf("gamma path %q", g)
	}

	red, err := r.Get(coll)
	if err != nil || strings.Contains(string(red), "literal-secret-0001") {
		t.Fatalf("Get is not redacted: %s %v", red, err)
	}

	raw, err := r.GetUnredacted(coll)
	if err != nil || !strings.Contains(string(raw), "literal-secret-0001") {
		t.Fatalf("GetUnredacted: %s %v", raw, err)
	}

	if _, err := r.PostUnredacted(coll, map[string]any{"a": 1}); err != nil || posted == nil {
		t.Fatalf("post: %v", err)
	}

	if _, err := r.PutUnredacted(coll+"/1", map[string]any{"a": 2}); err != nil || put == nil {
		t.Fatalf("put: %v", err)
	}

	if err := r.Delete(coll + "/1"); err != nil {
		t.Fatal(err)
	}

	want := []string{"GET " + coll, "GET " + coll, "POST " + coll, "PUT " + coll + "/1", "DELETE " + coll + "/1"}

	var got []string
	for _, call := range rec.Calls() {
		got = append(got, call.String())
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls =\n%s", strings.Join(got, "\n"))
	}

	fail := &client.FakeClient{GetFunc: func(string) ([]byte, error) { return nil, client.MapHTTPError(500, nil) }}
	if _, err := NewREST(fail, nil).Get("/x"); err == nil {
		t.Fatal("a failed GET returned no error")
	}
}

func TestRefKindsAndFindingsHelpers(t *testing.T) {
	for want, ref := range map[string]Ref{
		"h":                         {Hrid: "h"},
		"Application/app-1":         {Kind: KindByName("Application"), Hrid: "app-1"},
		"Subscription/api-1/sub-1":  {Kind: KindByName("Subscription"), Parent: "api-1", Hrid: "sub-1"},
		"PortalLink/portal-1/lnk-1": {Kind: KindByName("PortalLink"), Parent: "portal-1", Hrid: "lnk-1"},
	} {
		if got := ref.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}

	if KindByName("application") != nil || KindByName("Nope") != nil {
		t.Fatal("KindByName is not case-sensitive and exact")
	}

	names := Names()
	if len(names) != len(Kinds) || !sort.StringsAreSorted(names) {
		t.Fatalf("Names() = %v", names)
	}

	if ImperativeHint("LlmProxy") == "" || ImperativeHint("Application") != "" {
		t.Fatal("ImperativeHint")
	}

	f := Empty()
	f.Merge(Findings{Severe: []string{"a"}, Warning: []string{"b", "c"}})

	if !f.HasSevere() || len(f.Warning) != 2 {
		t.Fatalf("Merge = %+v", f)
	}

	if s := CleanFinding("bad token Bearer abcdefghijklmnopqrstuvwxyz0123"); strings.Contains(s, "abcdefghijklmnop") {
		t.Fatalf("CleanFinding leaked: %q", s)
	}
}

// Put and Delete refuse a dry run the server would persist, and pass a
// transport failure through; an invalid hrid never reaches the wire.
func TestPutAndDeleteErrors(t *testing.T) {
	boom := client.MapHTTPError(503, []byte(`{"message":"down"}`))
	fake := &client.FakeClient{
		PutFunc:    func(string, any) ([]byte, error) { return nil, boom },
		DeleteFunc: func(string) error { return boom },
	}

	c, rec := newClient(fake)
	sub := Ref{Kind: KindByName("Subscription"), Parent: "api-1", Hrid: "sub-1"}
	app := Ref{Kind: KindByName("Application"), Hrid: "app-1"}

	if _, err := c.Put(sub, json.RawMessage(`{}`), true); !errors.Is(err, ErrNoServerDryRun) {
		t.Fatalf("subscription dry-run PUT: %v", err)
	}

	if _, err := c.Put(Ref{Hrid: "x"}, json.RawMessage(`{}`), true); !errors.Is(err, ErrNoServerDryRun) {
		t.Fatalf("kindless dry-run PUT: %v", err)
	}

	if err := c.Delete(app, true); !errors.Is(err, ErrNoServerDryRun) {
		t.Fatalf("application dry-run DELETE: %v", err)
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("a refused dry run sent %v", rec.Calls())
	}

	if _, err := c.Put(app, json.RawMessage(`{}`), false); !errors.Is(err, boom) {
		t.Fatalf("PUT error: %v", err)
	}

	if err := c.Delete(app, false); !errors.Is(err, boom) {
		t.Fatalf("DELETE error: %v", err)
	}

	bad := Ref{Kind: KindByName("Subscription"), Parent: "../x", Hrid: "s-1"}
	before := len(rec.Calls())

	if _, err := c.Put(bad, json.RawMessage(`{}`), false); err == nil {
		t.Fatal("an invalid parent was accepted")
	}

	if err := c.Delete(Ref{Kind: KindByName("Application"), Hrid: "a/b"}, false); err == nil {
		t.Fatal("an invalid hrid was accepted")
	}

	if len(rec.Calls()) != before {
		t.Fatal("an invalid ref reached the wire")
	}

	// A PUT answer that is not JSON keeps its findings empty, no state.
	odd := &client.FakeClient{PutFunc: func(string, any) ([]byte, error) { return []byte("not json"), nil }}
	oc, _ := newClient(odd)

	r, err := oc.Put(app, json.RawMessage(`{}`), false)
	if err != nil || r.Findings.HasSevere() {
		t.Fatalf("odd answer: %+v %v", r, err)
	}
}
