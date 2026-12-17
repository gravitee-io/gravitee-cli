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

package instance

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

const base = "/management/organizations/DEFAULT/environments/DEFAULT/instances"

const gw1 = `{"event":"ev-1","id":"gw-1","hostname":"gw-a","ip":"10.0.0.1","port":"8082",` +
	`"version":"4.14.3 (build: 1) revision#abc","tags":["internal","eu"],"state":"STARTED",` +
	`"started_at":1796748417174,"last_heartbeat_at":1797354926049}`

const gw2 = `{"event":"ev-2","id":"gw-2","hostname":"gw-b","version":"4.14.3","state":"STOPPED","started_at":1,"stopped_at":2}`

func fake(t *testing.T, routes map[string]func() ([]byte, error)) (*testutil.TestContext, *[]string) {
	t.Helper()

	var calls []string

	tc := testutil.NewFactory(&client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		calls = append(calls, path)

		if h, ok := routes[path]; ok {
			return h()
		}

		return nil, fmt.Errorf("unexpected call: %s", path)
	}})

	return tc, &calls
}

func body(s string) func() ([]byte, error) { return func() ([]byte, error) { return []byte(s), nil } }

func status(code int) func() ([]byte, error) {
	return func() ([]byte, error) { return nil, &client.APIError{Status: code, Message: "x"} }
}

func pageOf(pageNumber, total int, items ...string) string {
	return fmt.Sprintf(`{"content":[%s],"pageNumber":%d,"pageElements":%d,"totalElements":%d}`,
		strings.Join(items, ","), pageNumber, len(items), total)
}

func errOut(tc *testutil.TestContext) string {
	if b, ok := tc.Factory.IOStreams.Err.(*bytes.Buffer); ok {
		return b.String()
	}

	return ""
}

func TestListTableGolden(t *testing.T) {
	tc, calls := fake(t, map[string]func() ([]byte, error){
		base + "?includeStopped=false&page=0&size=10": body(pageOf(0, 1, gw1)),
	})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list"); err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "list.table.golden"), tc.Out.Bytes())

	if len(*calls) != 1 || !strings.Contains(errOut(tc), "Showing 1-1 of 1") {
		t.Errorf("calls %v, stderr %q", *calls, errOut(tc))
	}
}

func TestListJSONIsTheHouseEnvelope(t *testing.T) {
	tc, _ := fake(t, map[string]func() ([]byte, error){
		base + "?includeStopped=true&page=1&size=1": body(pageOf(1, 2, gw2)),
	})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "json", "list", "--include-stopped", "--page", "2", "--per-page", "1"); err != nil {
		t.Fatal(err)
	}

	var env struct {
		Data       []map[string]any `json:"data"`
		Pagination map[string]int   `json:"pagination"`
	}

	if err := json.Unmarshal(tc.Out.Bytes(), &env); err != nil || len(env.Data) != 1 || env.Pagination["page"] != 2 || env.Pagination["pageCount"] != 2 {
		t.Fatalf("out = %s", tc.Out.String())
	}
}

func TestListAll(t *testing.T) {
	routes := map[string]func() ([]byte, error){
		base + "?includeStopped=true&page=0&size=1": body(pageOf(0, 2, gw1)),
		base + "?includeStopped=true&page=1&size=1": body(pageOf(1, 2, gw2)),
	}

	tc, calls := fake(t, routes)

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "json", "list", "--include-stopped", "--per-page", "1", "--all"); err != nil {
		t.Fatal(err)
	}

	var arr []map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &arr); err != nil || len(arr) != 2 || len(*calls) != 2 {
		t.Fatalf("out %s calls %v", tc.Out.String(), *calls)
	}

	tc, _ = fake(t, routes)
	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list", "--include-stopped", "--per-page", "1", "--all"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(tc.Out.String(), "gw-b") || !strings.Contains(errOut(tc), "Showing 2 results.") {
		t.Errorf("table: %q %q", tc.Out.String(), errOut(tc))
	}
}

func TestListErrors(t *testing.T) {
	tc, _ := fake(t, map[string]func() ([]byte, error){base + "?includeStopped=false&page=0&size=10": status(403)})
	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list"); err == nil {
		t.Error("403: no error")
	}

	tc, _ = fake(t, map[string]func() ([]byte, error){base + "?includeStopped=false&page=0&size=10": status(500)})
	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list", "--all"); err == nil {
		t.Error("--all 500: no error")
	}

	tc, calls := fake(t, nil)
	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "list", "--page", "0"); err == nil || len(*calls) != 0 {
		t.Error("--page 0: no error")
	}

	tc, _ = fake(t, nil)

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "xml", "list"); err == nil {
		t.Error("-o xml: no error")
	}

	tc, _ = fake(t, nil)
	tc.Factory.Resolved = nil

	for _, args := range [][]string{{"list"}, {"get", "x"}} {
		if err := testutil.Execute(NewInstanceCmd(tc.Factory), args...); err == nil {
			t.Errorf("%v without context: no error", args)
		}
	}
}

const detail = `{"id":"gw-1","event":"ev-1","hostname":"gw-a","ip":"10.0.0.1","port":"8082","version":"4.14.3","state":"STARTED",` +
	`"tags":["internal"],"environments":["DEFAULT"],"clusterId":"standalone","started_at":1796748417174,` +
	`"last_heartbeat_at":1797354926049,"plugins":[{"id":"p1"},{"id":"p2"}],"systemProperties":{"java.version":"25","x.password":"SECRET-SYSPROP"}}`

func TestGetByEventTableGolden(t *testing.T) {
	tc, _ := fake(t, map[string]func() ([]byte, error){base + "/ev-1": body(detail)})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "get", "ev-1"); err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "get.table.golden"), tc.Out.Bytes())

	if strings.Contains(tc.Out.String(), "SECRET-SYSPROP") {
		t.Fatal("system properties printed")
	}
}

func TestGetSystemPropertiesOnlyOnRequest(t *testing.T) {
	routes := map[string]func() ([]byte, error){base + "/ev-1": body(detail)}

	tc, _ := fake(t, routes)

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "json", "get", "ev-1"); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(tc.Out.String(), "systemProperties") || !strings.Contains(tc.Out.String(), `"plugins"`) {
		t.Fatalf("default json: %s", tc.Out.String())
	}

	tc, _ = fake(t, routes)

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "json", "get", "ev-1", "--system-properties"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(tc.Out.String(), "java.version") {
		t.Fatalf("--system-properties: %s", tc.Out.String())
	}

	// Regression (review SEC-WP15-03): full gctl printed the -D values in
	// clear; secret-looking ones are masked like in gctl-ro.
	if strings.Contains(tc.Out.String(), "SECRET-SYSPROP") || !strings.Contains(tc.Out.String(), `"25"`) {
		t.Fatalf("--system-properties is not redacted: %s", tc.Out.String())
	}
}

func TestGetSystemPropertiesMasksSecretValues(t *testing.T) {
	const props = `{"id":"gw-1","event":"ev-1","systemProperties":{"management.mongodb.password":"PROBE-PW1",` +
		`"ds.mongodb.uri":"mongodb://u:PROBE-PW2@db:27017/gravitee","javax.net.ssl.keyStorePassword":"PROBE-PW3",` +
		`"jwt.secret":"PROBE-PW4","java.vendor":"Example Corp"}}`

	tc, _ := fake(t, map[string]func() ([]byte, error){base + "/ev-1": body(props)})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "json", "get", "ev-1", "--system-properties"); err != nil {
		t.Fatal(err)
	}

	out := tc.Out.String()
	if strings.Contains(out, "PROBE-PW") || !strings.Contains(out, "Example Corp") || !strings.Contains(out, "db:27017") {
		t.Fatalf("system properties: %s", out)
	}
}

func TestGetByGatewayIDFallsBackToTheList(t *testing.T) {
	tc, calls := fake(t, map[string]func() ([]byte, error){
		base + "/gw-1": status(404),
		base + "?includeStopped=true&page=0&size=100": body(pageOf(0, 2, gw2, gw1)),
		base + "/ev-1": body(detail),
	})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "get", "gw-1"); err != nil {
		t.Fatal(err)
	}

	if len(*calls) != 3 || !strings.Contains(tc.Out.String(), "Plugins:        2") {
		t.Errorf("calls %v out %q", *calls, tc.Out.String())
	}
}

func TestGetErrors(t *testing.T) {
	tc, _ := fake(t, map[string]func() ([]byte, error){
		base + "/nope": status(404),
		base + "?includeStopped=true&page=0&size=100": body(pageOf(0, 1, gw1)),
	})

	err := testutil.Execute(NewInstanceCmd(tc.Factory), "get", "nope")
	if ce := clierr.Classify(err); ce.ExitCode() != 5 || !strings.Contains(err.Error(), "not found") {
		t.Errorf("not found: %v", err)
	}

	cases := []map[string]func() ([]byte, error){
		{base + "/x": status(500)},
		{base + "/x": status(404), base + "?includeStopped=true&page=0&size=100": status(500)},
		{base + "/x": body(`[`)},
	}

	for i, routes := range cases {
		c, _ := fake(t, routes)
		if err := testutil.Execute(NewInstanceCmd(c.Factory), "get", "x"); err == nil {
			t.Errorf("case %d: no error", i)
		}
	}

	tc, _ = fake(t, map[string]func() ([]byte, error){base + "/x": body(`{}`)})

	if err := testutil.Execute(NewInstanceCmd(tc.Factory), "-o", "xml", "get", "x"); err == nil {
		t.Error("-o xml: no error")
	}
}

func TestHelpers(t *testing.T) {
	if shortVersion("4.14.3") != "4.14.3" || shortVersion("4.14.3 (build: 1)") != "4.14.3" {
		t.Error("shortVersion")
	}

	if listField("x", "tags") != "" || listField(map[string]any{"tags": "x"}, "tags") != "" {
		t.Error("listField on bad input")
	}

	if address(map[string]any{"ip": "1.2.3.4"}) != "1.2.3.4" || address(map[string]any{"ip": "1.2.3.4", "port": "1"}) != "1.2.3.4:1" {
		t.Error("address")
	}

	cmd := NewInstanceCmd(testutil.NewFactory(&testutil.NoOpClient).Factory)
	for _, leaf := range cmd.Commands() {
		if leaf.Annotations["gctl.io/tier"] != "read" {
			t.Errorf("%s is not annotated read", leaf.Name())
		}
	}
}

func TestUnknownSubcommandIsAnError(t *testing.T) {
	f := testutil.NewFactory(&testutil.NoOpClient).Factory

	if err := testutil.Execute(NewInstanceCmd(f), "delete", "x"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("instance delete: %v", err)
	}

	var help bytes.Buffer

	cmd := NewInstanceCmd(f)
	cmd.SetOut(&help)

	if err := testutil.Execute(cmd); err != nil || !strings.Contains(help.String(), "Usage:") {
		t.Fatalf("bare group: %v %q", err, help.String())
	}
}
