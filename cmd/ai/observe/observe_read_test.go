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

package observe_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/testutil"
)

const (
	g   = "/gamma/organizations/DEFAULT/environments/DEFAULT/observability"
	v2  = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
	gRE = `^/gamma/organizations/DEFAULT/environments/DEFAULT/observability`
)

const logPage = `{"data":[{"requestId":"r1","apiName":"a","method":"GET","status":200,"uri":"/x","timestampEpochMs":1},
{"requestId":"r2","apiName":"a","method":"GET","status":403,"uri":"/y","timestampEpochMs":2}],
"pagination":{"page":1,"perPage":10,"totalCount":2}}`

const listPage = `{"data":[{"id":"d1","name":"n1","title":"t1"},{"id":"d2","name":"n2","title":"t2"}],"pagination":{"page":1,"perPage":10,"totalCount":2}}`

// TestReadRoutes pins the exact request sequence of every read leaf.
func TestReadRoutes(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		route leaftest.Route
		want  []string
	}{
		{"capabilities", []string{"capabilities"}, leaftest.R("GET", "capabilities", `{}`), []string{"GET " + g + "/capabilities"}},
		{"logs", []string{"logs", "--api", "a1", "--page", "2", "--per-page", "5"}, leaftest.R("POST", "logs/search", logPage),
			[]string{"POST " + g + "/logs/search?page=2&perPage=5"}},
		{"decisions", []string{"decisions", "--api", "a1"}, leaftest.R("POST", "logs/search", logPage),
			[]string{"POST " + g + "/logs/search?page=1&perPage=10"}},
		{"decision", []string{"decision", "ev.1:x", "--api", "a1"}, leaftest.R("GET", "decisions", `{}`),
			[]string{"GET " + g + "/logs/decisions/ev.1:x?apiId=a1"}},
		{"log get", []string{"log", "get", "r 1", "--api", "a1"}, leaftest.R("GET", "logs/", `{}`),
			[]string{"GET " + g + "/logs/r%201?apiId=a1"}},
		{"log messages", []string{"log", "messages", "r1", "--api", "a1"}, leaftest.R("GET", "messages", listPage),
			[]string{"GET " + g + "/logs/r1/messages?apiId=a1&page=1&perPage=10"}},
		{"trace search", []string{"trace", "search", "--api", "a1"}, leaftest.R("POST", "traces/search", listPage),
			[]string{"POST " + g + "/traces/search?page=1&perPage=10"}},
		{"trace get", []string{"trace", "get", "t1", "--api", "a1"}, leaftest.R("GET", "traces/t1", `{}`),
			[]string{"GET " + g + "/traces/t1?apiId=a1"}},
		{"trace filters", []string{"trace", "filters"}, leaftest.R("GET", "definition", listPage),
			[]string{"GET " + g + "/traces/filters/definition"}},
		{"trace filter values", []string{"trace", "filters", "--values", "HTTP_METHOD"}, leaftest.R("GET", "values", listPage),
			[]string{"GET " + g + "/traces/filters/HTTP_METHOD/values?page=1&perPage=10"}},
		{"analytics definition", []string{"analytics", "definition", "--api-type", "MCP"}, leaftest.R("GET", "definition", `{}`),
			[]string{"GET " + g + "/analytics/definition?apiType=MCP"}},
		{"analytics query", []string{"analytics", "query", "--type", "facets", "--metric", "HTTP_REQUESTS", "--by", "API"},
			leaftest.R("POST", "facets", `{"metrics":[]}`), []string{"POST " + g + "/analytics/facets"}},
		{"filter list", []string{"filter", "list"}, leaftest.R("GET", "definition", listPage), []string{"GET " + g + "/filters/definition"}},
		{"filter values", []string{"filter", "values", "API"}, leaftest.R("GET", "values", listPage),
			[]string{"GET " + g + "/filters/API/values?page=1&perPage=10"}},
		{"filter values name", []string{"filter", "values", "--names", "custom.a"}, leaftest.R("GET", "values", listPage),
			[]string{"GET " + g + "/filters/values?name=custom.a&page=1&perPage=10"}},
		{"filter values names", []string{"filter", "values", "--names", "custom.a,custom.b,custom.a"}, leaftest.R("GET", "values", listPage),
			[]string{"GET " + g + "/filters/values?name=custom.a&page=1&perPage=100", "GET " + g + "/filters/values?name=custom.b&page=1&perPage=100"}},
		{"dashboard list", []string{"dashboard", "list", "--module", "aim"}, leaftest.R("GET", "dashboards", listPage),
			[]string{"GET " + g + "/dashboards?module=aim&page=1&perPage=10"}},
		{"dashboard get", []string{"dashboard", "get", "d1"}, leaftest.R("GET", "dashboards/d1", `{"id":"d1"}`),
			[]string{"GET " + g + "/dashboards/d1"}},
		{"metric list", []string{"metric", "list"}, leaftest.R("GET", "metric-definitions", listPage),
			[]string{"GET " + g + "/metric-definitions"}},
		{"metric get", []string{"metric", "get", "custom.a b"}, leaftest.R("GET", "record", `{"name":"custom.a b"}`),
			[]string{"GET " + g + "/metric-definitions/record?name=custom.a+b"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := leaftest.New(c.route)

			r := leaftest.Run(t, s, "", false, append(append([]string{"observe"}, c.args...), "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("exit %d: %v %s", r.Code(), r.Err, r.Stderr)
			}

			if got := s.Strings(); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("calls\n got %v\nwant %v", got, c.want)
			}
		})
	}
}

// TestSearchBodies pins the search and query bodies: window, API scope,
// status, filters and the AUTHZ_* conditions.
func TestSearchBodies(t *testing.T) {
	s := leaftest.New(leaftest.R("POST", "logs/search", logPage))

	r := leaftest.Run(t, s, "", false, "observe", "decisions", "--api", "a1,a2", "--outcome", "FORBID,NOT_APPLICABLE",
		"--subject", "u1", "--filter", "HTTP_STATUS>=400", "--from", "2026-12-01T00:00:00Z", "--to", "2026-12-02T00:00:00Z", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	got, _ := json.Marshal(s.LastBody(t))
	want := `{"filters":[{"name":"API","operator":"IN","value":["a1","a2"]},` +
		`{"name":"RECORD_TYPE","operator":"EQ","value":"AUTHZ_DECISION"},` +
		`{"name":"AUTHZ_SUBJECT_ID","operator":"IN","value":["u1"]},` +
		`{"name":"AUTHZ_DECISION","operator":"IN","value":["FORBID","NOT_APPLICABLE"]},` +
		`{"name":"HTTP_STATUS","operator":"GTE","value":400}],` +
		`"timeRange":{"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z"}}`

	if string(got) != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}

	s = leaftest.New(leaftest.R("POST", "logs/search", logPage))
	_ = leaftest.Run(t, s, "", false, "observe", "logs", "--api", "a1", "--status", "403", "--from", "1000", "--to", "2000", "-o", "json")

	got, _ = json.Marshal(s.LastBody(t))
	if want = `{"filters":[{"name":"API","operator":"EQ","value":"a1"},{"name":"HTTP_STATUS","operator":"EQ","value":"403"}],` +
		`"timeRange":{"from":"1970-01-01T00:00:01Z","to":"1970-01-01T00:00:02Z"}}`; string(got) != want {
		t.Fatalf("logs body\n got %s\nwant %s", got, want)
	}

	s = leaftest.New(leaftest.R("POST", "traces/search", listPage))
	_ = leaftest.Run(t, s, "", false, "observe", "trace", "search", "--api", "a1", "--filter", "HTTP_METHOD=POST", "-o", "json")

	b := s.LastBody(t)
	if filters, _ := b["filters"].([]any); b["apiId"] != "a1" || len(filters) != 1 {
		t.Fatalf("trace body = %v", b)
	}
}

// llmAPI is the v2 detail of an LLM proxy (observe tokens reads each --api first).
const llmAPI = `{"id":"a1","type":"LLM_PROXY"}`

func TestTokensBodyAndReport(t *testing.T) {
	s := leaftest.New(
		leaftest.R("GET", "apis/", llmAPI),
		leaftest.R("POST", "measures$", `{"metrics":[{"name":"LLM_PROMPT_TOTAL_TOKEN","unit":"TOKENS","measures":[{"name":"SUM","value":42}]}]}`),
		leaftest.R("POST", "facets$", `{"metrics":[{"name":"LLM_PROMPT_TOTAL_TOKEN","buckets":[{"key":"model-a","measures":[{"name":"SUM","value":42}]}]}]}`),
	)

	r := leaftest.Run(t, s, "", false, "observe", "tokens", "--api", "a1", "--api", "a1", "--by", "model", "--from", "1000", "--to", "2000", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	// One read of each distinct API, then the measures and the facets.
	if got, want := s.Strings(), []string{"GET " + v2 + "/apis/a1", "POST " + v2 + "/analytics/measures", "POST " + v2 + "/analytics/facets"}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls\n got %v\nwant %v", got, want)
	}

	b := s.LastBody(t)
	if by, _ := b["by"].([]any); len(by) != 1 || by[0] != "LLM_PROXY_MODEL" {
		t.Fatalf("facets body = %v", b)
	}

	testutil.Golden(t, "testdata/tokens.golden.json", []byte(r.Stdout))

	r = leaftest.Run(t, s, "", false, "observe", "tokens", "--api", "a1", "--from", "1000", "--to", "2000")
	if !strings.Contains(r.Stdout, "LLM_PROMPT_TOTAL_TOKEN") || !strings.Contains(r.Stdout, "SUM=42") {
		t.Fatalf("table = %q", r.Stdout)
	}

	// The consumer breakdowns use the v2 facet names.
	for by, facet := range map[string]string{"application": "APPLICATION", "plan": "PLAN", "api": "API"} {
		r = leaftest.Run(t, s, "", false, "observe", "tokens", "--api", "a1", "--by", by, "--from", "1000", "--to", "2000", "-o", "json")
		if r.Err != nil {
			t.Fatalf("--by %s: %v", by, r.Err)
		}

		if got, _ := s.LastBody(t)["by"].([]any); len(got) != 1 || got[0] != facet {
			t.Fatalf("--by %s: facets body by = %v", by, got)
		}
	}

	if r = leaftest.Run(t, s, "", false, "observe", "tokens", "--api", "a1", "--by", "agent"); r.Code() != 2 {
		t.Fatalf("--by agent: exit %d", r.Code())
	}
}

// TestOutputFormats: json and yaml carry the same data; -o id prints one
// id per line; the table has a header row (Output).
func TestOutputFormats(t *testing.T) {
	run := func(format string) leaftest.Result {
		return leaftest.Run(t, leaftest.New(leaftest.R("GET", "dashboards", listPage)), "", false, "observe", "dashboard", "list", "-o", format)
	}

	var fromJSON, fromYAML any

	if err := json.Unmarshal([]byte(run("json").Stdout), &fromJSON); err != nil {
		t.Fatal(err)
	}

	if err := yaml.Unmarshal([]byte(run("yaml").Stdout), &fromYAML); err != nil {
		t.Fatal(err)
	}

	a, _ := json.Marshal(fromJSON)
	b, _ := json.Marshal(fromYAML)

	if !reflect.DeepEqual(a, b) {
		t.Fatalf("json and yaml differ:\n%s\n%s", a, b)
	}

	if id := run("id").Stdout; id != "d1\nd2\n" {
		t.Fatalf("-o id = %q", id)
	}

	if tb := run("table").Stdout; !strings.HasPrefix(tb, "ID ") || !strings.Contains(tb, "t2") {
		t.Fatalf("table = %q", tb)
	}

	r := leaftest.Run(t, leaftest.New(leaftest.R("GET", "dashboards/d1", `{"id":"d1","title":"t","widgets":[1,2]}`)), "", false,
		"observe", "dashboard", "get", "d1", "-o", "id")
	if r.Stdout != "d1\n" {
		t.Fatalf("get -o id = %q", r.Stdout)
	}
}

// TestPageBaseAndFetchAll: --page 1 is the server's page 1 (AIM-style
// 1-based); --page 0 is a usage error with no call; --all follows the
// reported total (Page base, FetchAll).
func TestPageBaseAndFetchAll(t *testing.T) {
	s := leaftest.New(leaftest.R("POST", "logs/search", logPage))
	if r := leaftest.Run(t, s, "", false, "observe", "logs", "--page", "0"); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("--page 0: exit %d, calls %v", r.Code(), s.Strings())
	}

	page1 := `{"data":[` + strings.TrimSuffix(strings.Repeat(`{"requestId":"x"},`, 100), ",") + `],"pagination":{"page":1,"perPage":100,"totalCount":150}}`
	page2 := `{"data":[` + strings.TrimSuffix(strings.Repeat(`{"requestId":"y"},`, 50), ",") + `],"pagination":{"page":2,"perPage":100,"totalCount":150}}`
	s = leaftest.New(leaftest.Route{Method: "POST", Pattern: "logs/search", Bodies: []string{page1, page2}})

	r := leaftest.Run(t, s, "", false, "observe", "logs", "--all", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	env := leaftest.JSON(t, r)
	data, _ := env["data"].([]any)
	if len(data) != 150 || env["truncated"] != false {
		t.Fatalf("--all fetched %d, truncated %v", len(data), env["truncated"])
	}

	if got := s.Strings(); len(got) != 2 || !strings.HasSuffix(got[1], "page=2&perPage=100") {
		t.Fatalf("calls = %v", got)
	}
}

// TestErrorsAndRefusals: server errors map to the contract exit codes, and
// invalid input is refused before any call (Errors, Refusal).
func TestErrorsAndRefusals(t *testing.T) {
	errs := []struct {
		status int
		body   string
		code   int
	}{
		{400, `{"message":"Required scope dimension 'apiId' is missing","technicalCode":"tracing.scope.missing","http_status":400}`, 7},
		{401, ``, 3},
		{403, `{"message":"denied","http_status":403}`, 4},
		{404, `{"message":"not found","http_status":404}`, 5},
		{503, ``, 9},
	}

	for _, e := range errs {
		s := leaftest.New(leaftest.E("GET", "traces/", e.status, e.body))
		if r := leaftest.Run(t, s, "", false, "observe", "trace", "get", "t1", "--api", "a1", "-o", "json"); r.Code() != e.code {
			t.Errorf("status %d: exit %d, want %d", e.status, r.Code(), e.code)
		}
	}

	refusals := [][]string{
		{"logs", "--filter", "bad filter"},
		{"logs", "--filter", "HTTP_STATUS>=abc"},
		{"logs", "--since", "-1h"},
		{"decisions", "--outcome", "DENY"},
		{"trace", "search"},
		{"trace", "get", "t1"},
		{"log", "get", "../x", "--api", "a1"},
		{"tokens", "--api", "a1", "-o", "id"},
		{"tokens", "--api", "a1", "--by", "region"},
		{"analytics", "query", "--type", "bogus", "--metric", "X"},
		{"analytics", "query", "--type", "facets", "--metric", "X"},
		{"analytics", "query"},
		{"analytics", "definition", "--api-type", "MCP_PROXY"},
		{"filter", "values"},
		{"filter", "values", "API", "--names", "B"},
		{"filter", "values", "--names", "A,B", "--page", "2"},
		{"logs", "--status", "401", "--status", "403"},
		{"logs", "--status", "401,403"},
		{"filter", "resolve"},
	}

	for _, args := range refusals {
		s := leaftest.New()
		if r := leaftest.Run(t, s, "", false, append([]string{"observe"}, args...)...); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("%v: exit %d, calls %v (%v)", args, r.Code(), s.Strings(), r.Err)
		}
	}
}

func TestParseFilterForms(t *testing.T) {
	s := leaftest.New(leaftest.R("POST", "measures", `{"metrics":[]}`))

	r := leaftest.Run(t, s, "", false, "observe", "analytics", "query", "--metric", "HTTP_REQUESTS:COUNT,AVG",
		"--filter", "custom.actor=alice", "--filter", "HTTP_STATUS<=499", "--filter", "API=a,b", "--from", "1000", "--to", "2000", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	got, _ := json.Marshal(s.LastBody(t))
	want := `{"filters":[{"name":"custom.actor","operator":"EQ","value":"alice"},{"name":"HTTP_STATUS","operator":"LTE","value":499},` +
		`{"name":"API","operator":"IN","value":["a","b"]}],"metrics":[{"measures":["COUNT","AVG"],"name":"HTTP_REQUESTS"}],` +
		`"timeRange":{"from":"1970-01-01T00:00:01Z","to":"1970-01-01T00:00:02Z"}}`

	if string(got) != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}
}

// --kind guardrail reads RECORD_TYPE=GUARDRAIL_DECISION; the authz-only
// filters and an unknown kind are exit 2 before any call.
func TestDecisionsKindGuardrail(t *testing.T) {
	s := leaftest.New(leaftest.R("POST", "logs/search", logPage))

	r := leaftest.Run(t, s, "", false, "observe", "decisions", "--kind", "guardrail", "--api", "a1", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	got, _ := json.Marshal(s.LastBody(t))
	if !strings.Contains(string(got), `{"name":"RECORD_TYPE","operator":"EQ","value":"GUARDRAIL_DECISION"}`) {
		t.Fatalf("body %s", got)
	}

	for _, args := range [][]string{
		{"--kind", "guardrail", "--outcome", "FORBID"},
		{"--kind", "guardrail", "--subject", "u1"},
		{"--kind", "pii"},
	} {
		s := leaftest.New(leaftest.R("POST", "logs/search", logPage))
		if r := leaftest.Run(t, s, "", false, append([]string{"observe", "decisions", "--api", "a1"}, args...)...); r.Code() != 2 || len(s.Strings()) != 0 {
			t.Fatalf("%v: exit %d calls %v", args, r.Code(), s.Strings())
		}
	}
}
