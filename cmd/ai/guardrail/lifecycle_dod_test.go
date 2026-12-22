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

package guardrail_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// guardrail list, get, deployments, deploy, undeploy, update and rollback
// against the unit classes.

// plainStore is a guardrail without resources (no masked secret), so an
// update can merge over it.
// unreferenced is st with no API referencing the guardrail: the only
// state in which the server lets it be undeployed.
func unreferenced(st *grStore) *grStore {
	st.apis = nil

	return st
}

func plainStore(state string) *grStore {
	st := newStore(state)
	delete(st.g, "resources")

	return st
}

// changedDraft is a DEPLOYED guardrail (revision d1) whose current version
// moved the creds rule to LOG: the draft differs from d1.
func changedDraft(state string) *grStore {
	st := deployedStore()
	st.g["lifecycleState"] = state
	st.g["policies"] = []any{
		map[string]any{"name": "creds", "policy": "guardrail-llm-rule", "enabled": true, "configuration": map[string]any{"action": "LOG"}},
		map[string]any{"name": "pii", "policy": "pii-filter", "enabled": true, "configuration": map[string]any{}},
	}

	return st
}

// confirmed runs args once for the token, then with it; it returns the
// confirmed run and the calls of both.
func confirmed(t *testing.T, srv *aioptest.Server, args ...string) aioptest.Result {
	t.Helper()

	refusal := aioptest.Run(t, srv, args...)
	if refusal.Code != 2 || len(srv.Mutating()) != 0 {
		t.Fatalf("%v: refusal exit %d, writes %v", args, refusal.Code, srv.Mutating())
	}

	return aioptest.Run(t, srv, append(args, "--confirm", aioptest.Token(t, refusal), "-o", "json")...)
}

// Route class: the exact calls of each leaf, its confirmed run and its
// re-run (W and D re-runs send nothing).
func TestGuardrailLifecycleDoDRoutes(t *testing.T) {
	reads := map[string]struct {
		args []string
		want []string
	}{
		"list":        {[]string{"guardrail", "list"}, []string{"GET " + grP}},
		"get":         {[]string{"guardrail", "get", "g1"}, []string{"GET " + grP + "/g1"}},
		"deployments": {[]string{"guardrail", "deployments", "g1"}, []string{"GET " + grP + "/g1/deployments"}},
		"deployment":  {[]string{"guardrail", "deployments", "g1", "--deployment", "d1"}, []string{"GET " + grP + "/g1/deployments/d1"}},
	}

	for name, c := range reads {
		srv := deployedStore().server()
		if r := aioptest.Run(t, srv, append(c.args, "-o", "json")...); r.Err != nil || !reflect.DeepEqual(withoutQuery(srv.Calls()), c.want) {
			t.Errorf("%s: %v %v", name, r.Err, srv.Calls())
		}
	}

	g, apis, dep := "GET "+grP+"/g1", "GET "+grP+"/g1/apis", "GET "+grP+"/g1/deployments/d1"

	// deploy (W) of an UNDEPLOYED guardrail; the re-run compares with the
	// deployed revision and sends nothing.
	st := plainStore("UNDEPLOYED")
	srv := st.server()

	if r := aioptest.Run(t, srv, "guardrail", "deploy", "g1", "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{g, apis, "POST " + grP + "/g1/_deploy", g}) {
		t.Fatalf("deploy: %v %v", r.Err, srv.Calls())
	}

	srv = st.server()
	if r := aioptest.Run(t, srv, "guardrail", "deploy", "g1", "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{g, dep}) || aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatalf("deploy re-run: %v %v", r.Err, srv.Calls())
	}

	// update (W): read, PUT, read back; the re-run reads only.
	upd := writeFile(t, "d.json", `{"description":"v2"}`)
	srv = st.server()

	if r := aioptest.Run(t, srv, "guardrail", "update", "g1", "-f", upd, "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{g, "PUT " + grP + "/g1", g}) {
		t.Fatalf("update: %v %v", r.Err, srv.Calls())
	}

	srv = st.server()
	if r := aioptest.Run(t, srv, "guardrail", "update", "g1", "-f", upd, "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{g}) {
		t.Fatalf("update re-run: %v %v", r.Err, srv.Calls())
	}

	dangerousRoutes(t, st)
}

// dangerousRoutes: undeploy and rollback, their confirmed runs and re-runs.
func dangerousRoutes(t *testing.T, st *grStore) {
	t.Helper()

	g, apis, dep := "GET "+grP+"/g1", "GET "+grP+"/g1/apis", "GET "+grP+"/g1/deployments/d1"

	// undeploy (D) of a guardrail no API references: plan reads twice
	// (refusal, confirmed run), POST, read back; the re-run reads only.
	apisBefore := st.apis
	st.apis = nil
	srv := st.server()
	plan := []string{g, apis}

	if r := confirmed(t, srv, "guardrail", "undeploy", "g1"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), append(append(append([]string{}, plan...), plan...), "POST "+grP+"/g1/_undeploy", g)) {
		t.Fatalf("undeploy: %v %v", r.Err, srv.Calls())
	}

	srv = st.server()
	if r := aioptest.Run(t, srv, "guardrail", "undeploy", "g1", "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{g}) || aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatalf("undeploy re-run: %v %v", r.Err, srv.Calls())
	}

	st.apis = apisBefore

	// rollback (D) to d1 of a changed draft without secrets: guardrail +
	// deployment read twice, POST, read back; the re-run finds the content
	// equal to d1 and sends nothing.
	st = changedDraft("PENDING")
	delete(st.g, "resources")
	delete(st.deployed, "resources")
	srv = st.server()
	plan = []string{g, dep}

	if r := confirmed(t, srv, "guardrail", "rollback", "g1", "d1"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), append(append(append([]string{}, plan...), plan...), "POST "+grP+"/g1/deployments/d1/_rollback", g)) {
		t.Fatalf("rollback: %v %v", r.Err, srv.Calls())
	} else if out := aioptest.DecodeJSON(t, r); out["status"] != "rolled-back" || out["restoredFrom"] != "d1" {
		t.Fatalf("rollback result: %s", r.Stdout)
	}

	srv = st.server()
	if r := aioptest.Run(t, srv, "guardrail", "rollback", "g1", "d1", "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 ||
		aioptest.DecodeJSON(t, r)["status"] != "unchanged" {
		t.Fatalf("rollback re-run: %v %v", r.Err, srv.Calls())
	}
}

// Tier class: deploy and update plan as write until a weakening escalates
// them; undeploy and rollback are dangerous and refused without a token, or
// with a malformed or another leaf's token, with reads only. A token of the
// write plan does not confirm the escalated plan (escalation fixture).
func TestGuardrailLifecycleDoDTiers(t *testing.T) {
	for name, c := range map[string]struct {
		st   *grStore
		args []string
		want string
	}{
		"deploy write":        {plainStore("UNDEPLOYED"), []string{"guardrail", "deploy", "g1"}, "write"},
		"deploy dangerous":    {changedDraft("PENDING"), []string{"guardrail", "deploy", "g1"}, "dangerous"},
		"update write":        {plainStore("UNDEPLOYED"), []string{"guardrail", "update", "g1", "-f", writeFile(t, "p.json", `{"phase":"RESPONSE"}`)}, "write"},
		"update dangerous":    {plainStore("PENDING"), []string{"guardrail", "update", "g1", "-f", writeFile(t, "p.json", `{"phase":"RESPONSE"}`)}, "dangerous"},
		"undeploy":            {unreferenced(deployedStore()), []string{"guardrail", "undeploy", "g1"}, "dangerous"},
		"rollback":            {changedDraft("PENDING"), []string{"guardrail", "rollback", "g1", "d1"}, "dangerous"},
		"rollback undeployed": {changedDraft("UNDEPLOYED"), []string{"guardrail", "rollback", "g1", "d1"}, "dangerous"},
	} {
		srv := c.st.server()
		if r := aioptest.Run(t, srv, append(c.args, "--dry-run", "-o", "json")...); r.Err != nil ||
			aioptest.DecodeJSON(t, r)["tier"] != c.want || len(srv.Mutating()) != 0 {
			t.Errorf("%s: %v tier %v", name, r.Err, r.Stdout)
		}
	}

	other := aioptest.Token(t, aioptest.Run(t, newStore("UNDEPLOYED").server(), "guardrail", "delete", "g1"))

	for _, args := range [][]string{{"guardrail", "undeploy", "g1"}, {"guardrail", "rollback", "g1", "d1"}, {"guardrail", "deploy", "g1"}} {
		for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
			a := append([]string{}, args...)
			if extra != "" {
				a = append(a, "--confirm", extra)
			}

			st := changedDraft("PENDING")
			if args[1] == "undeploy" {
				st = unreferenced(deployedStore())
			}

			srv := st.server()
			if r := aioptest.Run(t, srv, a...); r.Code != code || len(srv.Mutating()) != 0 {
				t.Errorf("%v token %q: exit %d (want %d), writes %v", args, extra, r.Code, code, srv.Mutating())
			}
		}
	}

	// Escalation: the token of the write plan (UNDEPLOYED) does not confirm
	// the same update once the guardrail is deployed (dangerous plan).
	file := writeFile(t, "e.json", `{"phase":"RESPONSE"}`)
	tok, _ := aioptest.DecodeJSON(t, aioptest.Run(t, plainStore("UNDEPLOYED").server(), "guardrail", "update", "g1", "-f", file, "--dry-run", "-o", "json"))["confirmToken"].(string)
	srv := plainStore("DEPLOYED").server()

	if r := aioptest.Run(t, srv, "guardrail", "update", "g1", "-f", file, "--confirm", tok); r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Fatalf("write token on the dangerous plan: exit %d, writes %v", r.Code, srv.Mutating())
	}

	// The rollback plan names what the current version loses and that the
	// restored version is a draft.
	r := aioptest.Run(t, changedDraft("PENDING").server(), "guardrail", "rollback", "g1", "d1", "-o", "json")
	if text := aioptest.PlanText(t, r); !strings.Contains(text, "guardrail-llm-rule/creds") || !strings.Contains(text, "draft") ||
		!strings.Contains(text, "first") {
		t.Fatalf("rollback plan: %s", text)
	}
}

// Output class for list, get and deployments: json and yaml equal, -o id,
// the table has its header; no secret in any format.
func TestGuardrailLifecycleDoDOutputs(t *testing.T) {
	for name, c := range map[string]struct {
		args   []string
		id     string
		header string
	}{
		"list":        {[]string{"guardrail", "list"}, "g1\n", "STATE"},
		"get":         {[]string{"guardrail", "get", "g1"}, "g1\n", "guard"},
		"deployments": {[]string{"guardrail", "deployments", "g1"}, "d1\n", "LABEL"},
	} {
		st := deployedStore()
		js := aioptest.Run(t, st.server(), append(c.args, "-o", "json")...)
		ym := aioptest.Run(t, st.server(), append(c.args, "-o", "yaml")...)

		var fromJSON, fromYAML any
		if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
			t.Fatalf("%s decode: %s / %s", name, js.Stdout, ym.Stdout)
		}

		a, _ := json.Marshal(fromJSON)
		b, _ := json.Marshal(fromYAML)

		if string(a) != string(b) {
			t.Errorf("%s: json and yaml differ", name)
		}

		if id := aioptest.Run(t, st.server(), append(c.args, "-o", "id")...); id.Stdout != c.id {
			t.Errorf("%s -o id: %q", name, id.Stdout)
		}

		tbl := aioptest.Run(t, st.server(), c.args...)
		if !strings.Contains(tbl.Stdout, c.header) {
			t.Errorf("%s table: %s", name, tbl.Stdout)
		}

		for _, out := range []string{js.Stdout, ym.Stdout, tbl.Stdout} {
			if strings.Contains(out, "CANARY-SECRET") {
				t.Errorf("%s: a canary reached the output", name)
			}
		}
	}

	if d := aioptest.DecodeJSON(t, aioptest.Run(t, deployedStore().server(), "guardrail", "deployments", "g1", "-o", "json")); d["data"] == nil {
		t.Fatalf("deployments envelope: %v", d)
	}
}

// Errors class: the first read answering 401/403/404/500 gives exit
// 3/4/5/9 and no write.
func TestGuardrailLifecycleDoDErrors(t *testing.T) {
	upd := writeFile(t, "d.json", `{"description":"x"}`)

	for name, l := range map[string]struct {
		args  []string
		route string
	}{
		"list":        {[]string{"guardrail", "list"}, grP + `\?.*`},
		"get":         {[]string{"guardrail", "get", "g1"}, grP + "/g1"},
		"deployments": {[]string{"guardrail", "deployments", "g1"}, grP + `/g1/deployments\?.*`},
		"deploy":      {[]string{"guardrail", "deploy", "g1"}, grP + "/g1"},
		"undeploy":    {[]string{"guardrail", "undeploy", "g1"}, grP + "/g1"},
		"update":      {[]string{"guardrail", "update", "g1", "-f", upd}, grP + "/g1"},
		"rollback":    {[]string{"guardrail", "rollback", "g1", "d1"}, grP + "/g1"},
	} {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			srv := aioptest.New().Status("GET", l.route, status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)

			if r := aioptest.Run(t, srv, l.args...); r.Code != code || len(srv.Mutating()) != 0 {
				t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
			}
		}
	}

	// rollback to a deployment of another guardrail (404 on the read):
	// exit 5 before any write.
	srv := changedDraft("PENDING").server()
	if r := aioptest.Run(t, srv, "guardrail", "rollback", "g1", "d9"); r.Code != 5 || len(srv.Mutating()) != 0 {
		t.Fatalf("rollback to an unknown deployment: exit %d, writes %v", r.Code, srv.Mutating())
	}
}

// Refusal class: malformed ids, missing arguments and bad flags exit 2
// with no call.
func TestGuardrailLifecycleDoDUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"get no id":            {"guardrail", "get"},
		"get bad id":           {"guardrail", "get", "g/1"},
		"list arg":             {"guardrail", "list", "g1"},
		"list bad page":        {"guardrail", "list", "--page", "0"},
		"deployments bad dep":  {"guardrail", "deployments", "g1", "--deployment", "d/1"},
		"deployments per-page": {"guardrail", "deployments", "g1", "--per-page", "0"},
		"deploy bad id":        {"guardrail", "deploy", "g?1"},
		"deploy long label":    {"guardrail", "deploy", "g1", "--label", strings.Repeat("é", 257)},
		"undeploy two ids":     {"guardrail", "undeploy", "g1", "g2"},
		"update no file":       {"guardrail", "update", "g1"},
		"update unknown":       {"guardrail", "update", "g1", "-f", writeFile(t, "u.json", `{"id":"x"}`)},
		"rollback no dep":      {"guardrail", "rollback", "g1"},
		"rollback bad dep":     {"guardrail", "rollback", "g1", "d/1"},
	} {
		srv := deployedStore().server()
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}

	// 256 characters is the limit, not over it.
	srv := plainStore("UNDEPLOYED").server()
	if r := aioptest.Run(t, srv, "guardrail", "deploy", "g1", "--label", strings.Repeat("é", 256), "--dry-run", "-o", "json"); r.Err != nil {
		t.Fatalf("a 256-character label: %v", r.Err)
	}
}

// Read-back class: a write the server accepted but did not apply is exit 6
// for deploy (state, then revision), undeploy, update and rollback.
func TestGuardrailLifecycleDoDReadBackMismatch(t *testing.T) {
	stuck := func(st *grStore) *grStore {
		st.stuck = true

		return st
	}

	deployedChanged := changedDraft("DEPLOYED")
	pols, _ := deployedChanged.g["policies"].([]any)
	deployedChanged.g["policies"] = append(pols, map[string]any{"name": "more", "policy": "pii-filter", "enabled": true})

	for name, c := range map[string]struct {
		st   *grStore
		args []string
		d    bool
	}{
		"deploy state":    {stuck(plainStore("UNDEPLOYED")), []string{"guardrail", "deploy", "g1"}, false},
		"deploy revision": {stuck(deployedChanged), []string{"guardrail", "deploy", "g1"}, true},
		"undeploy":        {stuck(unreferenced(deployedStore())), []string{"guardrail", "undeploy", "g1"}, true},
		"update":          {stuck(plainStore("UNDEPLOYED")), []string{"guardrail", "update", "g1", "-f", writeFile(t, "d.json", `{"description":"v2"}`)}, false},
		"rollback":        {stuck(changedDraft("PENDING")), []string{"guardrail", "rollback", "g1", "d1"}, true},
	} {
		srv := c.st.server()

		var r aioptest.Result
		if c.d {
			r = confirmed(t, srv, c.args...)
		} else {
			r = aioptest.Run(t, srv, c.args...)
		}

		if r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
			t.Errorf("%s: exit %d, writes %v, stderr %s", name, r.Code, srv.Mutating(), r.Stderr)
		}
	}

	// A rollback whose version moves but whose content is not the
	// deployment's is a mismatch too.
	st := changedDraft("PENDING")
	st.noRestore = true

	if r := confirmed(t, st.server(), "guardrail", "rollback", "g1", "d1"); r.Code != 6 || !strings.Contains(r.Stderr, "content of deployment") {
		t.Fatalf("rollback without the content: exit %d %s", r.Code, r.Stderr)
	}
}

// Resource secrets are redacted on both sides of the rollback compare. A
// deployment that differs from the current version only in a secret is not
// "unchanged": the rollback is planned with a note that secrets cannot be
// compared, and its read-back skips the masked leaves.
func TestRollbackOfAMaskedSecretIsPlanned(t *testing.T) {
	st := deployedStore()
	st.g["lifecycleState"] = "PENDING"
	st.g["resources"] = []any{map[string]any{"name": "model", "type": "ai-model", "configuration": map[string]any{"apiKey": "CANARY-SECRET-44"}}}

	srv := st.server()

	r := aioptest.Run(t, srv, "guardrail", "rollback", "g1", "d1", "-o", "json")
	if r.Code != 2 || len(srv.Mutating()) != 0 || aioptest.PlanTier(t, r) != "dangerous" ||
		!strings.Contains(aioptest.PlanText(t, r), "cannot be compared") {
		t.Fatalf("rollback of a secret-only change: exit %d, writes %v, stderr %s", r.Code, srv.Mutating(), r.Stderr)
	}

	r = confirmed(t, srv, "guardrail", "rollback", "g1", "d1")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "rolled-back" || strings.Contains(r.Stdout+r.Stderr, "CANARY-SECRET") {
		t.Fatalf("confirmed: %v %s %s", r.Err, r.Stdout, r.Stderr)
	}

	if b, _ := json.Marshal(st.g["resources"]); !strings.Contains(string(b), "CANARY-SECRET-41") {
		t.Fatal("the fake did not restore the deployment's secret")
	}

	// A difference outside the masked leaves is still a mismatch: a
	// rollback that restored only the version number is exit 6.
	st = changedDraft("PENDING")
	st.noRestore = true

	if r := confirmed(t, st.server(), "guardrail", "rollback", "g1", "d1"); r.Code != 6 {
		t.Fatalf("masked leaves hid a policy mismatch: exit %d %s", r.Code, r.Stderr)
	}
}
