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

package tag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const (
	tagsPath = "/management/organizations/DEFAULT/configuration/tags"
	apisPath = "/management/v2/environments/DEFAULT/apis/_search?page=1&perPage=100"
	twoTags  = `[{"id":"t-1","key":"internal","name":"Internal","description":"private network","restricted_groups":["g-1"]},` +
		`{"id":"t-2","key":"eu","name":"EU"}]`
)

type fakeServer struct {
	gets    map[string][]func() ([]byte, error)
	posts   map[string]func(any) ([]byte, error)
	deletes map[string]error
	calls   []string
}

func (s *fakeServer) client() *client.FakeClient {
	return &client.FakeClient{
		GetFunc: func(p string) ([]byte, error) {
			s.calls = append(s.calls, "GET "+p)

			hs := s.gets[p]
			if len(hs) == 0 {
				return nil, fmt.Errorf("unexpected GET %s", p)
			}

			h := hs[0]
			if len(hs) > 1 {
				s.gets[p] = hs[1:]
			}

			return h()
		},
		PostFunc: func(p string, b any) ([]byte, error) {
			s.calls = append(s.calls, "POST "+p)

			if h, ok := s.posts[p]; ok {
				return h(b)
			}

			return nil, fmt.Errorf("unexpected POST %s", p)
		},
		DeleteFunc: func(p string) error {
			s.calls = append(s.calls, "DELETE "+p)

			if err, ok := s.deletes[p]; ok {
				return err
			}

			return fmt.Errorf("unexpected DELETE %s", p)
		},
	}
}

func (s *fakeServer) mutating() []string {
	var out []string

	for _, c := range s.calls {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}

	return out
}

func body(v string) func() ([]byte, error) { return func() ([]byte, error) { return []byte(v), nil } }

func status(code int) func() ([]byte, error) {
	return func() ([]byte, error) { return nil, &client.APIError{Status: code, Message: "x"} }
}

func run(t *testing.T, s *fakeServer, args ...string) (*testutil.TestContext, error) {
	t.Helper()

	tc := testutil.NewFactory(s.client())

	return tc, testutil.Execute(NewTagCmd(tc.Factory), args...)
}

func code(err error) int {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).ExitCode()
}

func TestListTableGolden(t *testing.T) {
	s := &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(twoTags)}}}

	tc, err := run(t, s, "list")
	if err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "list.table.golden"), tc.Out.Bytes())
}

func TestListJSONIsTheServerArray(t *testing.T) {
	s := &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(twoTags)}}}

	tc, err := run(t, s, "list", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}

	var arr []map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &arr); err != nil || len(arr) != 2 {
		t.Fatalf("out = %s", tc.Out.String())
	}
}

func TestListErrors(t *testing.T) {
	for i, h := range []func() ([]byte, error){status(500), body(`{`)} {
		s := &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {h}}}
		if _, err := run(t, s, "list"); err == nil {
			t.Errorf("case %d: no error", i)
		}
	}

	s := &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(twoTags)}}}
	if _, err := run(t, s, "list", "-o", "xml"); err == nil {
		t.Error("-o xml: no error")
	}

	tc := testutil.NewFactory(&testutil.NoOpClient)
	tc.Factory.Resolved = nil

	for _, args := range [][]string{{"list"}, {"create", "k"}, {"delete", "k"}} {
		if err := testutil.Execute(NewTagCmd(tc.Factory), args...); err == nil {
			t.Errorf("%v without context: no error", args)
		}
	}
}

func TestCreateSendsTheTag(t *testing.T) {
	var sent []byte

	s := &fakeServer{
		gets: map[string][]func() ([]byte, error){tagsPath: {body(twoTags)}},
		posts: map[string]func(any) ([]byte, error){tagsPath: func(b any) ([]byte, error) { //nolint:unparam // the fake route type fixes the signature
			sent, _ = json.Marshal(b)

			return []byte(`{"id":"t-3","key":"partner","name":"Partner"}`), nil
		}},
	}

	tc, err := run(t, s, "create", "partner", "--name", "Partner", "--description", "d", "--restricted-group", "g-2")
	if err != nil {
		t.Fatal(err)
	}

	if string(sent) != `{"key":"partner","name":"Partner","description":"d","restricted_groups":["g-2"]}` {
		t.Errorf("body = %s", sent)
	}

	if !strings.Contains(tc.Out.String(), "Sharding tag 'partner' created (id t-3).") {
		t.Errorf("out = %q", tc.Out.String())
	}

	s.gets[tagsPath] = []func() ([]byte, error){body(twoTags)}

	tc, err = run(t, s, "create", "partner2", "-o", "json")
	if err != nil || !strings.Contains(tc.Out.String(), `"id": "t-3"`) || !strings.Contains(string(sent), `"name":"partner2"`) {
		t.Errorf("json create: %v %s %s", err, tc.Out.String(), sent)
	}
}

func TestCreateExistingKey(t *testing.T) {
	s := &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(twoTags), body(twoTags)}}}

	tc, err := run(t, s, "create", "internal", "--name", "Internal", "--description", "private network", "--restricted-group", "g-1", "-o", "json")
	if err != nil || len(s.mutating()) != 0 || !strings.Contains(tc.Out.String(), `"status": "exists"`) {
		t.Fatalf("same values: %v %v %s", err, s.mutating(), tc.Out.String())
	}

	_, err = run(t, s, "create", "internal", "--name", "Other")
	if code(err) != 6 || len(s.mutating()) != 0 {
		t.Fatalf("other values: %v", err)
	}
}

func TestCreateErrors(t *testing.T) {
	s := &fakeServer{}
	if _, err := run(t, s, "create", strings.Repeat("k", 65)); code(err) != 2 || len(s.calls) != 0 {
		t.Errorf("long key: %v", err)
	}

	if _, err := run(t, s, "create", ""); err == nil || len(s.calls) != 0 {
		t.Errorf("empty key: %v", err)
	}

	s = &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {status(500)}}}
	if _, err := run(t, s, "create", "k"); err == nil {
		t.Error("list 500: no error")
	}

	s = &fakeServer{
		gets:  map[string][]func() ([]byte, error){tagsPath: {body(`[]`)}},
		posts: map[string]func(any) ([]byte, error){tagsPath: func(any) ([]byte, error) { return nil, &client.APIError{Status: 400} }}, //nolint:unparam // the fake route type fixes the signature
	}
	if _, err := run(t, s, "create", "k"); err == nil {
		t.Error("POST 400: no error")
	}

	s = &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(`[]`)}}}
	if _, err := run(t, s, "create", "k", "-o", "xml"); err == nil || len(s.mutating()) != 0 {
		t.Error("-o xml: no error, or a POST")
	}

	s = &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(`["x"]`)}}}
	if _, err := run(t, s, "create", "k"); err == nil {
		t.Error("bad tag JSON: no error")
	}
}

func deleteServer() *fakeServer {
	return &fakeServer{
		gets: map[string][]func() ([]byte, error){
			tagsPath: {body(twoTags)},
			apisPath: {body(`{"data":[{"id":"a-1","name":"Weather","tags":["internal"]},{"id":"a-2","name":"Other","tags":["eu"]},` +
				`{"id":"a-3","name":"Legacy","tags":["t-1"]}],"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":3}}`)},
			tagsPath + "/t-1": {status(404)},
		},
		posts: map[string]func(any) ([]byte, error){
			apisPath: func(any) ([]byte, error) { //nolint:unparam // the fake route type fixes the signature
				return []byte(`{"data":[{"id":"a-1","name":"Weather","tags":["internal"]},{"id":"a-2","name":"Other","tags":["eu"]},` +
					`{"id":"a-3","name":"Legacy","tags":["t-1"]}],"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":3}}`), nil
			},
		},
		deletes: map[string]error{tagsPath + "/t-1": nil},
	}
}

func dryRun(t *testing.T) string {
	t.Helper()

	s := deleteServer()

	tc, err := run(t, s, "delete", "internal", "--dry-run", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}

	var plan struct {
		Tier         string   `json:"tier"`
		Command      string   `json:"command"`
		ConfirmToken string   `json:"confirmToken"`
		Notes        []string `json:"notes"`
		Items        []struct{ Method, Path string }
	}

	if err := json.Unmarshal(tc.Out.Bytes(), &plan); err != nil {
		t.Fatal(tc.Out.String())
	}

	notes := strings.Join(plan.Notes, "\n")
	if plan.Tier != "dangerous" || plan.Command != "delete" || len(plan.Items) != 1 || plan.Items[0].Method != "DELETE" ||
		plan.Items[0].Path != tagsPath+"/t-1" || !strings.Contains(notes, "2 API(s)") || !strings.Contains(notes, "a-1 (Weather)") ||
		!strings.Contains(notes, "a-3 (Legacy)") || !strings.Contains(notes, "every environment") {
		t.Fatalf("plan = %+v", plan)
	}

	if len(s.mutating()) != 1 || !strings.HasPrefix(s.mutating()[0], "POST "+apisPath) {
		t.Fatalf("the dry run made writes: %v", s.mutating())
	}

	return plan.ConfirmToken
}

func TestDeleteDryRunThenConfirm(t *testing.T) {
	token := dryRun(t)
	s := deleteServer()

	tc, err := run(t, s, "delete", "internal", "--confirm", token, "-o", "json")
	if err != nil {
		t.Fatal(err)
	}

	var res map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &res); err != nil || res["status"] != "deleted" || res["id"] != "t-1" || res["key"] != "internal" {
		t.Fatalf("out = %s", tc.Out.String())
	}

	deletes := 0

	for _, c := range s.calls {
		if strings.HasPrefix(c, "DELETE ") {
			deletes++
		}
	}

	if deletes != 1 {
		t.Errorf("calls = %v", s.calls)
	}
}

func TestDeleteRefusesWithoutToken(t *testing.T) {
	for _, extra := range [][]string{nil, {"--yes"}} {
		s := deleteServer()

		_, err := run(t, s, append([]string{"delete", "t-1"}, extra...)...)
		if code(err) != 2 {
			t.Fatalf("%v: %v", extra, err)
		}

		for _, c := range s.calls {
			if strings.HasPrefix(c, "DELETE ") {
				t.Fatalf("%v: deleted before confirmation", extra)
			}
		}
	}
}

func TestDeleteErrors(t *testing.T) {
	s := &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {body(twoTags)}}}
	if _, err := run(t, s, "delete", "nope"); code(err) != 5 || !strings.Contains(err.Error(), "not found") {
		t.Errorf("unknown tag: %v", err)
	}

	s = &fakeServer{gets: map[string][]func() ([]byte, error){tagsPath: {status(500)}}}
	if _, err := run(t, s, "delete", "x"); err == nil {
		t.Error("list 500: no error")
	}

	s = &fakeServer{
		gets:  map[string][]func() ([]byte, error){tagsPath: {body(twoTags)}},
		posts: map[string]func(any) ([]byte, error){apisPath: func(any) ([]byte, error) { return nil, &client.APIError{Status: 500} }}, //nolint:unparam // the fake route type fixes the signature
	}
	if _, err := run(t, s, "delete", "t-1", "--dry-run"); err == nil {
		t.Error("API list 500: no error")
	}

	token := dryRun(t)

	s = deleteServer()
	s.deletes[tagsPath+"/t-1"] = &client.APIError{Status: 500}

	if _, err := run(t, s, "delete", "internal", "--confirm", token); err == nil {
		t.Error("DELETE 500: no error")
	}

	s = deleteServer()
	s.gets[tagsPath+"/t-1"] = []func() ([]byte, error){body(`{"id":"t-1"}`)}

	if _, err := run(t, s, "delete", "internal", "--confirm", token); code(err) != 6 {
		t.Errorf("still present after delete: %v", err)
	}

	s = deleteServer()
	s.gets[tagsPath+"/t-1"] = []func() ([]byte, error){status(500)}

	if _, err := run(t, s, "delete", "internal", "--confirm", token); err == nil {
		t.Error("read-back 500: no error")
	}
}

func TestFindTagPrefersID(t *testing.T) {
	tags := []tagEntry{{ID: "a", Key: "b"}, {ID: "b", Key: "c"}}

	if got, _ := findTag(tags, "b"); got.ID != "b" {
		t.Errorf("findTag by id = %+v", got)
	}

	if got, _ := findTag(tags, "c"); got.ID != "b" {
		t.Errorf("findTag by key = %+v", got)
	}

	if _, found := findTag(tags, "z"); found {
		t.Error("found z")
	}

	if stringList("x", "k") != nil || sameSet([]string{"a", "b"}, []string{"b"}) {
		t.Error("helpers")
	}
}

func TestTreeAndAnnotations(t *testing.T) {
	f := testutil.NewFactory(&testutil.NoOpClient).Factory

	ro := NewTagCmdRO(f)
	if len(ro.Commands()) != 1 || ro.Commands()[0].Name() != "list" {
		t.Fatalf("RO tree = %v", ro.Commands())
	}

	want := map[string]string{"list": "read", "create": "write", "delete": "dangerous"}
	for _, c := range NewTagCmd(f).Commands() {
		if c.Annotations["gctl.io/tier"] != want[c.Name()] {
			t.Errorf("%s tier = %q", c.Name(), c.Annotations["gctl.io/tier"])
		}
	}
}

func TestUnknownSubcommandIsAnError(t *testing.T) {
	f := testutil.NewFactory(&testutil.NoOpClient).Factory

	if err := testutil.Execute(NewTagCmdRO(f), "create", "x"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("gctl-ro tag create: %v", err)
	}

	var help bytes.Buffer

	cmd := NewTagCmd(f)
	cmd.SetOut(&help)

	if err := testutil.Execute(cmd); err != nil || !strings.Contains(help.String(), "Usage:") {
		t.Fatalf("bare group: %v %q", err, help.String())
	}
}
