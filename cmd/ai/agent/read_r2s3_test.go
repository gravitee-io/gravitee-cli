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

package agent_test

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// equalDocs decodes a json and a yaml output and the server document and
// requires the same data in all three.
func equalDocs(t *testing.T, name, jsonOut, yamlOut, server string) {
	t.Helper()

	var fromJSON, fromYAML, want any
	if err := json.Unmarshal([]byte(jsonOut), &fromJSON); err != nil {
		t.Fatalf("%s json: %v", name, err)
	}

	if err := yaml.Unmarshal([]byte(yamlOut), &fromYAML); err != nil {
		t.Fatalf("%s yaml: %v", name, err)
	}

	_ = json.Unmarshal([]byte(server), &want)
	jb, _ := json.Marshal(fromJSON)
	yb, _ := json.Marshal(fromYAML)
	wb, _ := json.Marshal(want)

	if string(jb) != string(yb) || string(jb) != string(wb) {
		t.Fatalf("%s: json, yaml and the server document differ\n%s\n%s\n%s", name, jb, yb, wb)
	}
}

// tableRows splits a table into the fields of each line.
func tableRows(out string) [][]string {
	var rows [][]string

	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		rows = append(rows, strings.Fields(line))
	}

	return rows
}

// errorExits runs args against route answering each error status and
// requires the 05 §7.3 exit code and an error envelope (JSON, or the
// "Error:" text in table mode).
func errorExits(t *testing.T, name, route string, args ...string) {
	t.Helper()

	for status, code := range map[int]int{400: 7, 401: 3, 403: 4, 404: 5, 409: 6, 500: 9, 503: 9} {
		fk := kt.New().On("GET", route, kt.Status(status, `{"code":"x.y","message":"m"}`))

		marker := `"error"`
		if strings.Contains(strings.Join(args, " "), "-o table") {
			marker = "Error: "
		}

		if res := kt.Run(t, fk, kt.Opts{}, args...); res.Code != code || !strings.Contains(res.Stderr, marker) {
			t.Fatalf("%s on HTTP %d: exit %d, want %d; stderr %s", name, status, res.Code, code, res.Stderr)
		}
	}
}

// filter-values: json and yaml print the server document; the table prints
// one row per value (known filters first, with the agent list flag that
// takes them, then any other array by key; non-string/non-object values
// skipped); -o id warns; one GET; errors map to exit codes.
func TestFilterValuesOutputsAndErrors(t *testing.T) {
	const body = `{"sources":[{"id":"s-1","name":"billing"},{"id":"s-2","name":"crm"}],"sponsors":[{"id":"u-1","name":"ann"}],` +
		`"catalogStates":["REGISTERED","PUBLISHED"],"riskClassifications":["HIGH"],"owners":["o-1",3],"labels":["l-1"],"note":"x"}`

	route := agents + "/_filterValues$"
	setup := func() *kt.Fake { return kt.New().On("GET", route, kt.OK(body)) }

	j := kt.Run(t, setup(), kt.Opts{}, "agent", "filter-values", "-o", "json")
	y := kt.Run(t, setup(), kt.Opts{}, "agent", "filter-values", "-o", "yaml")
	equalDocs(t, "filter-values", j.Out, y.Out, body)

	table := kt.Run(t, setup(), kt.Opts{}, "agent", "filter-values", "-o", "table")
	want := [][]string{
		{"FILTER", "FLAG", "VALUE", "ID"},
		{"sources", "--source", "billing", "s-1"},
		{"sources", "--source", "crm", "s-2"},
		{"catalogStates", "--catalog-state", "REGISTERED"},
		{"catalogStates", "--catalog-state", "PUBLISHED"},
		{"riskClassifications", "--risk", "HIGH"},
		{"sponsors", "ann", "u-1"},
		{"labels", "l-1"},
		{"owners", "o-1"},
	}

	if got := tableRows(table.Out); table.Err != nil || !equalRows(got, want) {
		t.Fatalf("table: err %v\n%q", table.Err, table.Out)
	}

	if bare := kt.Run(t, setup(), kt.Opts{}, "agent", "filter-values", "-o", "table", "--no-headers"); tableRows(bare.Out)[0][0] != "sources" {
		t.Fatalf("--no-headers: %q", bare.Out)
	}

	empty := kt.New().On("GET", route, kt.OK(`{"sources":[],"sponsors":[],"catalogStates":[],"riskClassifications":[]}`))
	if res := kt.Run(t, empty, kt.Opts{}, "agent", "filter-values", "-o", "table"); res.Err != nil || !strings.Contains(res.Out, "No results found.") {
		t.Fatalf("empty table: err %v out %q", res.Err, res.Out)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, "agent", "filter-values", "-o", "id"); res.Err != nil || res.Out != "" || !strings.Contains(res.Stderr, "no printable id") {
		t.Fatalf("-o id: err %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}

	for _, format := range []string{"json", "table"} {
		fk := setup()
		kt.Run(t, fk, kt.Opts{}, "agent", "filter-values", "-o", format)

		if calls := fk.Calls(); len(calls) != 1 || !strings.HasPrefix(calls[0], "GET ") || !strings.Contains(calls[0], "/agents/_filterValues") {
			t.Fatalf("-o %s: calls %v, want one GET _filterValues", format, calls)
		}
	}

	errorExits(t, "filter-values", route, "agent", "filter-values")
	errorExits(t, "filter-values table", route, "agent", "filter-values", "-o", "table")
}

func equalRows(got, want [][]string) bool {
	if len(got) != len(want) {
		return false
	}

	for i := range got {
		if strings.Join(got[i], "|") != strings.Join(want[i], "|") {
			return false
		}
	}

	return true
}

// identity get on a bound agent: the Route, Output and Errors classes (the
// 204 is TestIdentityGetNoContent); an id with '/' is refused before any call.
func TestIdentityGetBoundOutputsAndErrors(t *testing.T) {
	const body = `{"source":"ACCESS_MANAGEMENT","clientId":"c-1","accessManagementClient":"LINKED",` +
		`"application":{"id":"app-1","name":"x"},"accessManagementIdentityId":"am-1"}`

	checkDocumentLeaf(t, "identity get", agents+"/a:b.c/identity$", body, "/agents/a:b.c/identity", []string{"agent", "identity", "get", "a:b.c"})

	fk := kt.New()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "get", "a/b"); res.Code != 2 || len(fk.Calls()) != 0 {
		t.Fatalf("identity get a/b: exit %d, calls %v", res.Code, fk.Calls())
	}
}

// identity am-clients: live items are {identityId, name, description} (no
// id, no clientId): -o id prints the identityIds (an empty or unsafe one is
// not printed), the table shows NAME, IDENTITY-ID, DESCRIPTION, json and yaml
// carry the list envelope, one GET, errors map to exit codes.
func TestIdentityAMClientsOutputs(t *testing.T) {
	const body = `[{"identityId":"am-1","name":"billing","description":"first"},{"identityId":"am-2","name":"crm","description":"second"},` +
		`{"name":"no-id","description":"third"},{"identityId":"-rf","name":"dash","description":"fourth"}]`

	route := agents + "/a1/identity/access-management/clients$"
	setup := func() *kt.Fake { return kt.New().On("GET", route, kt.OK(body)) }

	ids := kt.Run(t, setup(), kt.Opts{}, "agent", "identity", "am-clients", "a1", "-o", "id")
	if ids.Err != nil || ids.Out != "am-1\nam-2\n" || !strings.Contains(ids.Stderr, "1 item(s) with an unsafe id") {
		t.Fatalf("-o id: err %v out %q stderr %q", ids.Err, ids.Out, ids.Stderr)
	}

	table := kt.Run(t, setup(), kt.Opts{}, "agent", "identity", "am-clients", "a1", "-o", "table")
	if rows := tableRows(table.Out); table.Err != nil || strings.Join(rows[0], " ") != "NAME IDENTITY-ID DESCRIPTION" ||
		strings.Join(rows[1], " ") != "billing am-1 first" {
		t.Fatalf("table: err %v\n%s", table.Err, table.Out)
	}

	j := kt.Run(t, setup(), kt.Opts{}, "agent", "identity", "am-clients", "a1", "-o", "json")
	y := kt.Run(t, setup(), kt.Opts{}, "agent", "identity", "am-clients", "a1", "-o", "yaml")

	var env struct {
		Data []map[string]any `json:"data"`
	}

	if err := json.Unmarshal([]byte(j.Out), &env); err != nil || len(env.Data) != 4 || env.Data[0]["identityId"] != "am-1" || env.Data[0]["id"] != nil {
		t.Fatalf("json envelope: %v %s", err, j.Out)
	}

	var fromJSON, fromYAML any

	_ = json.Unmarshal([]byte(j.Out), &fromJSON)
	_ = yaml.Unmarshal([]byte(y.Out), &fromYAML)
	jb, _ := json.Marshal(fromJSON)
	yb, _ := json.Marshal(fromYAML)

	if string(jb) != string(yb) {
		t.Fatalf("json and yaml differ\n%s\n%s", jb, yb)
	}

	fk := setup()
	kt.Run(t, fk, kt.Opts{}, "agent", "identity", "am-clients", "a1", "-o", "id")

	if calls := fk.Calls(); len(calls) != 1 {
		t.Fatalf("calls %v, want one GET", calls)
	}

	errorExits(t, "am-clients", route, "agent", "identity", "am-clients", "a1")
}

// Over HTTP against gammafake: filter-values follows the agents (live rule,
// spike WP5-R10): a source appears with its first agent and goes with its
// last; a catalog state is listed only while an agent is in it.
func TestFilterValuesFollowTheAgentsOverHTTP(t *testing.T) { //nolint:cyclop // one scenario, step by step
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	values := func() (map[string]string, []string) {
		t.Helper()

		res := kt.RunClient(t, c, kt.Opts{}, "agent", "filter-values")
		if res.Err != nil {
			t.Fatalf("filter-values: %v", res.Err)
		}

		var doc struct {
			Sources []struct{ ID, Name string } `json:"sources"`
			States  []string                    `json:"catalogStates"`
		}

		if err := json.Unmarshal([]byte(res.Out), &doc); err != nil {
			t.Fatal(err)
		}

		names := map[string]string{}
		for _, s := range doc.Sources {
			names[s.ID] = s.Name
		}

		return names, doc.States
	}

	def := writeFile(t, "def.yaml", "type: mcp-gateway\nname: fv-src\n")

	src := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def).Out)
	sourceID, _ := src["id"].(string)

	if names, _ := values(); sourceID == "" || names[sourceID] != "" {
		t.Fatalf("a source without agents is listed (id %q)", sourceID)
	}

	agent := kt.Doc(t, kt.RunClient(t, c, kt.Opts{}, "agent", "create", "--source", sourceID, "--name", "fv").Out)
	agentID, _ := agent["id"].(string)

	if names, states := values(); names[sourceID] != "fv-src" || strings.Join(states, ",") != "REGISTERED" {
		t.Fatalf("after create: source %q, states %v", names[sourceID], states)
	}

	table := kt.RunClient(t, c, kt.Opts{}, "agent", "filter-values", "-o", "table")
	if !strings.Contains(table.Out, "fv-src") || !strings.Contains(table.Out, sourceID) {
		t.Fatalf("table lacks the source row:\n%s", table.Out)
	}

	kt.RunClient(t, c, kt.Opts{}, "agent", "publish", agentID)

	if _, states := values(); strings.Join(states, ",") != "REGISTERED,PUBLISHED" {
		t.Fatalf("after publish: %v", states)
	}

	retire := []string{"agent", "retire", agentID}
	kt.RunClient(t, c, kt.Opts{}, append(retire, "--confirm", kt.TokenClient(t, c, kt.Opts{}, retire...))...)

	if _, states := values(); strings.Join(states, ",") != "REGISTERED,RETIRED" {
		t.Fatalf("after retire: %v", states)
	}

	del := []string{"agent", "delete", agentID}
	if res := kt.RunClient(t, c, kt.Opts{}, append(del, "--confirm", kt.TokenClient(t, c, kt.Opts{}, del...))...); res.Err != nil {
		t.Fatalf("delete: %v", res.Err)
	}

	if names, states := values(); names[sourceID] != "" || strings.Join(states, ",") != "REGISTERED" {
		t.Fatalf("after delete: source %q, states %v", names[sourceID], states)
	}
}
