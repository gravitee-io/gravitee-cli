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

package portal

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const (
	v2       = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
	portalID = "0f0f0f0f-0000-4000-8000-000000000001"
	navID    = "0f0f0f0f-0000-4000-8000-000000000002"
	formID   = "550e8400-e29b-41d4-a716-446655440000"
	apiID    = "6c530064-0b2c-4004-9300-640b2ca00499"
)

var tokenRE = regexp.MustCompile(`gct1\.\d+\.[0-9a-f]{16}`)

// fake is a small portal backend: a form, a navigation tree and one API.
type fake struct {
	form    map[string]any
	nav     []map[string]any
	posts   []any
	deleted bool
	stuck   bool // the server ignores writes (read-back mismatch)
}

func newFake() *fake {
	return &fake{
		form: map[string]any{"id": formID, "name": "f", "enabled": false, "gmdContent": "<gmd-input/>", "apiIds": []any{"a1"}},
		nav:  []map[string]any{{"id": navID, "type": "LINK", "title": "Docs"}},
	}
}

func (f *fake) client() *client.FakeClient {
	return &client.FakeClient{
		GetFunc: func(p string) ([]byte, error) {
			path, _, _ := strings.Cut(p, "?")

			switch {
			case path == v2+"/portals":
				return []byte(`{"data":[{"id":"` + portalID + `","name":"p"}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`), nil
			case strings.HasSuffix(path, "/navigation-items"):
				return json.Marshal(map[string]any{"items": f.nav})
			case strings.HasSuffix(path, "/apis/"+apiID):
				return []byte(`{"id":"` + apiID + `","name":"Support LLM"}`), nil
			case path == v2+"/subscription-forms":
				return json.Marshal([]any{f.form})
			case path == v2+"/subscription-forms/"+formID:
				if f.deleted {
					return nil, client.MapHTTPError(404, nil)
				}

				return json.Marshal(f.form)
			}

			return nil, client.MapHTTPError(404, nil)
		},
		PostFunc: func(p string, body any) ([]byte, error) {
			f.posts = append(f.posts, body)

			switch {
			case strings.HasSuffix(p, "/_enable") && !f.stuck:
				f.form["enabled"] = true
			case strings.HasSuffix(p, "/_disable") && !f.stuck:
				f.form["enabled"] = false
			case strings.HasSuffix(p, "/navigation-items"):
				return []byte(`{"id":"` + navID + `","apiId":"` + apiID + `","title":"Support LLM","published":false}`), nil
			case strings.HasSuffix(p, "/subscription-forms"):
				return json.Marshal(f.form)
			}

			return json.Marshal(f.form)
		},
		PutFunc: f.put,
		DeleteFunc: func(p string) error {
			if strings.Contains(p, "/navigation-items/") && !f.stuck {
				f.nav = nil
			}

			if strings.Contains(p, "/subscription-forms/") && !f.stuck {
				f.deleted = true
			}

			return nil
		},
	}
}

// put records a PUT; a form PUT replaces the stored fields unless the
// server is stuck.
func (f *fake) put(p string, body any) ([]byte, error) {
	f.posts = append(f.posts, body)

	if m, ok := body.(map[string]any); ok && strings.Contains(p, "/subscription-forms/") && !f.stuck {
		for k, v := range m {
			f.form[k] = v
		}
	}

	return json.Marshal(f.form)
}

type run struct {
	rec *client.RecordingClient
	tc  *testutil.TestContext
	err error
}

func (r run) calls() []string {
	var out []string
	for _, c := range r.rec.Calls() {
		out = append(out, c.String())
	}

	return out
}

func (r run) code() clierr.Code {
	if r.err == nil {
		return clierr.CodeOK
	}

	return clierr.Classify(r.err).Code
}

func runPortal(t *testing.T, f *fake, format string, args ...string) run {
	t.Helper()

	rec := client.NewRecordingClient(f.client())
	tc := testutil.NewFactory(rec)
	tc.Factory.OutputFormat = format
	tc.Factory.Version = "0.0.0-test"

	err := testutil.Execute(NewPortalCmd(tc.Factory), args...)

	return run{rec: rec, tc: tc, err: err}
}

func TestReadRoutesAndFormats(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "GET " + v2 + "/portals?page=1&perPage=10"},
		{[]string{"get", portalID}, "GET " + v2 + "/portals/" + portalID},
		{[]string{"nav", "list", portalID, "--area", "TOP_NAVBAR"}, "GET " + v2 + "/portals/" + portalID + "/navigation-items?area=TOP_NAVBAR"},
		{[]string{"category", "list"}, "GET " + v2 + "/portal-categories"},
		{[]string{"subscription-form", "list"}, "GET " + v2 + "/subscription-forms"},
		{[]string{"subscription-form", "get", formID}, "GET " + v2 + "/subscription-forms/" + formID},
		{[]string{"subscription-form", "template"}, "GET " + v2 + "/subscription-forms/_template"},
	} {
		t.Run(strings.Join(tc.args[:min(2, len(tc.args))], " "), func(t *testing.T) {
			r := runPortal(t, newFake(), "json", tc.args...)
			if calls := r.calls(); len(calls) != 1 || calls[0] != tc.want {
				t.Fatalf("calls = %v (err %v)", calls, r.err)
			}
		})
	}
}

func TestOutputsAgree(t *testing.T) {
	j := runPortal(t, newFake(), "json", "subscription-form", "get", formID)
	y := runPortal(t, newFake(), "yaml", "subscription-form", "get", formID)

	var jm, ym map[string]any
	if json.Unmarshal(j.tc.Out.Bytes(), &jm) != nil || yaml.Unmarshal(y.tc.Out.Bytes(), &ym) != nil {
		t.Fatalf("decode: %s / %s", j.tc.Out, y.tc.Out)
	}

	if !reflect.DeepEqual(jm["name"], ym["name"]) || !reflect.DeepEqual(jm["enabled"], ym["enabled"]) {
		t.Fatalf("json %v yaml %v", jm, ym)
	}

	id := runPortal(t, newFake(), "id", "subscription-form", "list")
	if id.tc.Out.String() != formID+"\n" {
		t.Fatalf("-o id = %q", id.tc.Out.String())
	}

	tbl := runPortal(t, newFake(), "table", "nav", "list", portalID)
	if !strings.Contains(tbl.tc.Out.String(), "LINK") || !strings.Contains(tbl.tc.Out.String(), "TITLE") {
		t.Fatalf("table = %s", tbl.tc.Out.String())
	}
}

func TestRefusalsMakeNoCall(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--page", "0"},
		{"subscription-form", "get", "not-a-uuid"},
		{"subscription-form", "enable", "not-a-uuid"},
		{"subscription-form", "delete", "../x"},
		{"nav", "remove", portalID, "not-a-uuid"},
		{"nav", "add-api", portalID, "--api", apiID, "--parent", "x"},
		{"nav", "add-api", portalID, "--api", apiID},
		{"nav", "add-api", portalID, "--api", apiID, "--area", "SIDEBAR"},
		{"nav", "list", portalID, "--area", "SIDEBAR"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			r := runPortal(t, newFake(), "json", args...)
			if r.code() != clierr.CodeUsage || len(r.rec.Calls()) != 0 {
				t.Fatalf("code %d (%v), calls %v", r.code(), r.err, r.calls())
			}
		})
	}
}

func TestNavAddAPI(t *testing.T) {
	f := newFake()

	dry := runPortal(t, f, "json", "nav", "add-api", portalID, "--api", apiID, "--parent", navID, "--dry-run")
	if dry.err != nil || len(dry.rec.MutatingCalls()) != 0 || !tokenRE.MatchString(dry.tc.Out.String()) {
		t.Fatalf("dry run: %v %v", dry.err, dry.calls())
	}

	r := runPortal(t, f, "json", "nav", "add-api", portalID, "--api", apiID, "--parent", navID)
	if r.err != nil {
		t.Fatal(r.err)
	}

	body, _ := f.posts[0].(map[string]any)
	if body["title"] != "Support LLM" || body["type"] != "API" || body["area"] != "TOP_NAVBAR" || body["parentId"] != navID {
		t.Fatalf("body = %v", body)
	}

	if !strings.Contains(r.tc.Out.String(), `"published": false`) {
		t.Fatalf("output = %s", r.tc.Out.String())
	}
}

func TestNavRemoveIsDangerous(t *testing.T) {
	f := newFake()

	r := runPortal(t, f, "json", "nav", "remove", portalID, navID)
	if r.code() != clierr.CodeUsage || len(r.rec.MutatingCalls()) != 0 {
		t.Fatalf("unconfirmed: %v %v", r.err, r.calls())
	}

	errBuf, _ := r.tc.Factory.IOStreams.Err.(*bytes.Buffer)
	tok := tokenRE.FindString(errBuf.String() + clierr.Classify(r.err).Hint)

	ok := runPortal(t, f, "json", "nav", "remove", portalID, navID, "--confirm", tok)
	if ok.err != nil || !strings.Contains(strings.Join(ok.calls(), "\n"), "DELETE "+v2+"/portals/"+portalID+"/navigation-items/"+navID) {
		t.Fatalf("confirmed: %v %v", ok.err, ok.calls())
	}

	f2 := newFake()
	f2.stuck = true
	dry := runPortal(t, f2, "json", "nav", "remove", portalID, navID, "--dry-run")
	stuck := runPortal(t, f2, "json", "nav", "remove", portalID, navID, "--confirm", tokenRE.FindString(dry.tc.Out.String()))

	if stuck.code() != clierr.CodeConflict {
		t.Fatalf("read-back mismatch: %v", stuck.err)
	}
}

// formNoops: an update re-run and a disable of a disabled form send
// nothing; an update the server ignores is a read-back conflict (exit 6).
func formNoops(t *testing.T, f *fake, file string) {
	t.Helper()

	// The same file again: the stored form holds it, nothing is sent.
	if again := runPortal(t, f, "json", "subscription-form", "update", formID, "-f", file); again.err != nil ||
		len(again.rec.MutatingCalls()) != 0 || !strings.Contains(again.tc.Out.String(), `"unchanged"`) {
		t.Fatalf("update re-run: %v %v", again.err, again.calls())
	}

	// A server that ignores the PUT: the read-back differs (exit 6).
	ignored := newFake()
	ignored.stuck = true

	if s := runPortal(t, ignored, "json", "subscription-form", "update", formID, "-f", file); s.code() != clierr.CodeConflict {
		t.Fatalf("update read-back mismatch: %v", s.err)
	}

	// Disabling a disabled form sends nothing and needs no token.
	if off := runPortal(t, f, "json", "subscription-form", "disable", formID); off.err != nil ||
		len(off.rec.MutatingCalls()) != 0 || !strings.Contains(off.tc.Out.String(), `"unchanged"`) {
		t.Fatalf("disable of a disabled form: %v %v", off.err, off.calls())
	}
}

func TestFormLifecycle(t *testing.T) {
	file := filepath.Join(t.TempDir(), "form.yaml")
	if err := os.WriteFile(file, []byte("name: f2\ngmdContent: '<gmd-input name=\"a\"/>'\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	f := newFake()

	c := runPortal(t, f, "json", "subscription-form", "create", "-f", file)
	if c.err != nil || !strings.Contains(strings.Join(c.calls(), "\n"), "POST "+v2+"/subscription-forms") {
		t.Fatalf("create: %v %v", c.err, c.calls())
	}

	u := runPortal(t, f, "json", "subscription-form", "update", formID, "-f", file)
	if u.err != nil {
		t.Fatal(u.err)
	}

	// The file has no apiIds: the update keeps the current mapping.
	if body, _ := f.posts[1].(map[string]any); !reflect.DeepEqual(body["apiIds"], []any{"a1"}) {
		t.Fatalf("update body = %v", body)
	}

	formNoops(t, f, file)

	e := runPortal(t, f, "json", "subscription-form", "enable", formID)
	if e.err != nil || f.form["enabled"] != true || !strings.Contains(e.tc.Out.String(), `"enabled": true`) {
		t.Fatalf("enable: %v %s", e.err, e.tc.Out.String())
	}

	if again := runPortal(t, f, "json", "subscription-form", "enable", formID); again.err != nil || len(again.rec.MutatingCalls()) != 0 {
		t.Fatalf("enable of an enabled form: %v %v", again.err, again.calls())
	}

	d := runPortal(t, f, "json", "subscription-form", "disable", formID)
	if d.code() != clierr.CodeUsage || f.form["enabled"] != true || len(d.rec.MutatingCalls()) != 0 {
		t.Fatalf("unconfirmed disable: %v", d.err)
	}

	stuck := newFake()
	stuck.stuck = true

	if s := runPortal(t, stuck, "json", "subscription-form", "enable", formID); s.code() != clierr.CodeConflict {
		t.Fatalf("enable read-back mismatch: %v", s.err)
	}

	dry := runPortal(t, f, "json", "subscription-form", "delete", formID, "--dry-run")
	del := runPortal(t, f, "json", "subscription-form", "delete", formID, "--confirm", tokenRE.FindString(dry.tc.Out.String()))

	if del.err != nil || !f.deleted {
		t.Fatalf("delete: %v %v", del.err, del.calls())
	}

	missing := filepath.Join(t.TempDir(), "x.yaml")
	if err := os.WriteFile(missing, []byte("name: only\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if bad := runPortal(t, newFake(), "json", "subscription-form", "create", "-f", missing); bad.code() != clierr.CodeUsage || len(bad.rec.Calls()) != 0 {
		t.Fatalf("form without gmdContent: %v", bad.err)
	}
}

// Portals 4.14.3 names an API item after the API (drift check, scratch
// stack): a --title the answer does not carry is reported, not implied.
func TestNavAddAPIWarnsWhenTheTitleIsNotApplied(t *testing.T) {
	r := runPortal(t, newFake(), "json", "nav", "add-api", portalID, "--api", apiID, "--parent", navID, "--title", "Other title")
	if r.err != nil {
		t.Fatal(r.err)
	}

	errOut, _ := r.tc.Factory.IOStreams.Err.(*bytes.Buffer)
	if errOut == nil || !strings.Contains(errOut.String(), `named the item "Support LLM"`) {
		t.Fatalf("stderr = %v", errOut)
	}

	same := runPortal(t, newFake(), "json", "nav", "add-api", portalID, "--api", apiID, "--parent", navID, "--title", "Support LLM")
	if e, _ := same.tc.Factory.IOStreams.Err.(*bytes.Buffer); e == nil || e.Len() != 0 {
		t.Fatalf("a matching title must not warn: %v", e)
	}
}
