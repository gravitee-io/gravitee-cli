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

package sharedpolicygroup

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const (
	base  = "/management/v2/environments/DEFAULT/shared-policy-groups"
	gid   = "11111111-2222-4333-8444-555555555555"
	getG  = "GET " + base + "/" + gid
	listQ = "GET " + base + "?page=1&perPage=100&q=common-headers"
	group = `{"id":"` + gid + `","name":"common-headers","apiType":"PROXY","phase":"REQUEST","lifecycleState":"UNDEPLOYED","version":0,` +
		`"steps":[{"name":"add headers","policy":"transform-headers","enabled":true,"configuration":{}}]}`
	deployd = `{"id":"` + gid + `","name":"common-headers","apiType":"PROXY","phase":"REQUEST","lifecycleState":"DEPLOYED","version":1,"steps":[]}`
)

func run(t *testing.T, routes map[string][]apimtest.Reply, format string, args ...string) (string, *apimtest.Fake, error) {
	t.Helper()

	tc, r := apimtest.Context(routes, format)
	cmd := NewSharedPolicyGroupCmd(tc.Factory)
	err := testutil.Execute(cmd, append(args, "-o", format)...)

	return tc.Out.String(), r, err
}

func TestListGoldenAndJSONPage(t *testing.T) {
	out, _, err := run(t, map[string][]apimtest.Reply{"GET " + base + "?page=1&perPage=10": apimtest.OK(apimtest.Page(group, deployd))}, "table", "list")
	if err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "list.table.golden"), []byte(out))

	out, _, err = run(t, map[string][]apimtest.Reply{"GET " + base + "?page=1&perPage=100&q=hdr": apimtest.OK(apimtest.Page(group))}, "json",
		"list", "--query", "hdr", "--all", "--per-page", "100")
	if err != nil || !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("--all: %v %s", err, out)
	}
}

func TestGetPrintsSteps(t *testing.T) {
	out, _, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(group)}, "table", "get", gid)
	if err != nil || !strings.Contains(out, "step 1:") || !strings.Contains(out, "transform-headers") {
		t.Fatalf("%v %q", err, out)
	}

	if _, _, err := run(t, map[string][]apimtest.Reply{getG: apimtest.Fail(404, `{}`)}, "json", "get", gid); apimtest.Exit(err) != 5 {
		t.Fatalf("absent: exit %d", apimtest.Exit(err))
	}
}

func TestCreateFromFlagsReadsBackAndRefusesADuplicate(t *testing.T) {
	routes := map[string][]apimtest.Reply{
		listQ:          apimtest.OK(apimtest.Page()),
		"POST " + base: apimtest.OK(group),
		getG:           apimtest.OK(group),
	}

	out, r, err := run(t, routes, "json", "create", "--name", "common-headers", "--api-type", "PROXY", "--phase", "REQUEST",
		"--steps", `[{"name":"add headers","policy":"transform-headers","enabled":true,"configuration":{}}]`)
	if err != nil {
		t.Fatal(err)
	}

	if w := r.Writes(); len(w) != 1 || !strings.Contains(out, `"created"`) || !strings.Contains(out, `"UNDEPLOYED"`) {
		t.Fatalf("writes %v out %s", w, out)
	}

	_, r, err = run(t, map[string][]apimtest.Reply{listQ: apimtest.OK(apimtest.Page(group))}, "json",
		"create", "--name", "common-headers", "--api-type", "PROXY", "--phase", "REQUEST")
	if apimtest.Exit(err) != 6 || len(r.Writes()) != 0 {
		t.Fatalf("duplicate: exit %d writes %v", apimtest.Exit(err), r.Writes())
	}
}

func TestCreateUsageAndExample(t *testing.T) {
	out, _, err := run(t, nil, "json", "create", "--example")
	if err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("example: %v %s", err, out)
	}

	for _, args := range [][]string{
		{"create"},
		{"create", "--name", "x", "--api-type", "NOPE", "--phase", "REQUEST"},
		{"create", "--name", "x", "--api-type", "PROXY", "--phase", "REQUEST", "--steps", "{}"},
		{"create", "--name", " ", "--api-type", "PROXY", "--phase", "REQUEST"},
		{"create", "-f", "x.json", "--name", "x"},
	} {
		if _, r, err := run(t, nil, "json", args...); apimtest.Exit(err) != 2 || len(r.Calls) != 0 {
			t.Errorf("%v: exit %d calls %v", args, apimtest.Exit(err), r.Calls)
		}
	}
}

func TestUpdateIsIdempotent(t *testing.T) {
	put := "PUT " + base + "/" + gid
	changed := strings.Replace(group, `"name":"common-headers"`, `"name":"common-headers","description":"v2"`, 1)

	out, r, err := run(t, map[string][]apimtest.Reply{getG: {{Body: group}, {Body: changed}}, put: apimtest.OK(changed)}, "json",
		"update", gid, "--description", "v2")
	if err != nil || len(r.Writes()) != 1 || !strings.Contains(out, `"updated"`) {
		t.Fatalf("%v writes %v out %s", err, r.Writes(), out)
	}

	out, r, err = run(t, map[string][]apimtest.Reply{getG: apimtest.OK(changed)}, "json", "update", gid, "--description", "v2")
	if err != nil || len(r.Writes()) != 0 || !strings.Contains(out, `"unchanged"`) {
		t.Fatalf("rerun: %v writes %v out %s", err, r.Writes(), out)
	}

	if _, _, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(group)}, "json", "update", gid); apimtest.Exit(err) != 2 {
		t.Fatalf("nothing to change: exit %d", apimtest.Exit(err))
	}
}

func TestDeployIsIdempotentAndUndeployNeedsConfirmation(t *testing.T) {
	dep := "POST " + base + "/" + gid + "/_deploy"
	undep := "POST " + base + "/" + gid + "/_undeploy"

	out, r, err := run(t, map[string][]apimtest.Reply{getG: {{Body: group}, {Body: deployd}}, dep: apimtest.OK(deployd)}, "json", "deploy", gid)
	if err != nil || len(r.Writes()) != 1 || !strings.Contains(out, `"DEPLOYED"`) {
		t.Fatalf("deploy: %v %v %s", err, r.Writes(), out)
	}

	out, r, err = run(t, map[string][]apimtest.Reply{getG: apimtest.OK(deployd)}, "json", "deploy", gid)
	if err != nil || len(r.Writes()) != 0 || !strings.Contains(out, `"unchanged"`) {
		t.Fatalf("redeploy: %v %v %s", err, r.Writes(), out)
	}

	if _, r, err = run(t, map[string][]apimtest.Reply{getG: apimtest.OK(deployd)}, "json", "undeploy", gid); apimtest.Exit(err) != 2 || len(r.Writes()) != 0 {
		t.Fatalf("undeploy without token: exit %d", apimtest.Exit(err))
	}

	out, _, err = run(t, map[string][]apimtest.Reply{getG: apimtest.OK(deployd)}, "json", "undeploy", gid, "--dry-run")
	token, tier := apimtest.ConfirmToken([]byte(out))

	if err != nil || token == "" || tier != "dangerous" {
		t.Fatalf("dry run: %v %s", err, out)
	}

	_, r, err = run(t, map[string][]apimtest.Reply{getG: {{Body: deployd}, {Body: group}}, undep: apimtest.OK(group)}, "json",
		"undeploy", gid, "--confirm", token)
	if err != nil || len(r.Writes()) != 1 {
		t.Fatalf("confirmed undeploy: %v %v", err, r.Writes())
	}
}

func TestDeleteNeedsConfirmationAndReadsBack(t *testing.T) {
	del := "DELETE " + base + "/" + gid

	if _, r, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(group)}, "json", "delete", gid); apimtest.Exit(err) != 2 || len(r.Writes()) != 0 {
		t.Fatalf("no token: exit %d", apimtest.Exit(err))
	}

	out, _, _ := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(group)}, "json", "delete", gid, "--dry-run")
	token, _ := apimtest.ConfirmToken([]byte(out))

	out, r, err := run(t, map[string][]apimtest.Reply{getG: {{Body: group}, {Status: 404, Body: `{}`}}, del: apimtest.OK("")}, "json",
		"delete", gid, "--confirm", token)
	if err != nil || len(r.Writes()) != 1 || !strings.Contains(out, `"deleted"`) {
		t.Fatalf("confirmed delete: %v %v %s", err, r.Writes(), out)
	}

	_, _, err = run(t, map[string][]apimtest.Reply{getG: {{Body: group}, {Body: group}}, del: apimtest.OK("")}, "json", "delete", gid, "--confirm", token)
	if apimtest.Exit(err) != 6 {
		t.Fatalf("still readable after delete: exit %d", apimtest.Exit(err))
	}
}
