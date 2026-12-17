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

package deployable_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/cmd/ai/deployable"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/factory"
)

const (
	api  = "a1"
	depP = aioptest.AIMBase + "/deployable/a1"
	apiP = aioptest.V2Base + "/apis/a1"
)

type depStore struct {
	sections map[string]map[string]any
	members  []map[string]any
	metadata []map[string]any
	alerts   []map[string]any
	events   []map[string]any // newest first
	licensed bool
	deleted  bool
	mu       sync.Mutex
}

func newStore() *depStore {
	return &depStore{
		sections: map[string]map[string]any{
			"general": {"id": "a1", "name": "proxy", "started": false, "deploymentState": "NEED_REDEPLOY", "groups": []any{}, "updatedAt": "2026-12-15T10:02:00Z",
				"primaryOwner": map[string]any{"id": "u0", "type": "USER"}},
			"properties": {"properties": []any{}},
			"cors":       {"enabled": false},
			"resources": {"resources": []any{map[string]any{"name": "am", "type": "oauth2-am-resource",
				"configuration": map[string]any{"clientId": "c", "clientSecret": "CANARY-SECRET-51"}}}},
			"notifications": {"generic": []any{}, "notifiers": []any{map[string]any{"id": "default-webhook"}}},
			"analytics":     {"enabled": true, "logging": map[string]any{"content": map[string]any{"headers": false, "payload": false}}},
			"dynamic-properties": {"enabled": false, "configuration": map[string]any{"url": "https://example.com/props",
				"ssl": map[string]any{"trustAll": false, "verifyHostname": true}}},
		},
		members:  []map[string]any{{"id": "u0", "roleName": "PRIMARY_OWNER", "primaryOwner": true, "displayName": "owner"}},
		metadata: []map[string]any{{"key": "email-support", "name": "email-support", "format": "MAIL", "value": "x", "defaultValue": "x"}},
		events: []map[string]any{
			{"id": "ev3", "type": "START_API", "createdAt": "2026-12-15T10:02:00Z"},
			{"id": "ev2", "type": "PUBLISH_API", "createdAt": "2026-12-15T10:01:00Z", "properties": map[string]any{"DEPLOYMENT_NUMBER": "2"}, "payload": `{"resources":[{"clientSecret":"CANARY-SECRET-53"}]}`},
			{"id": "ev1", "type": "PUBLISH_API", "createdAt": "2026-12-15T10:00:00Z", "properties": map[string]any{"DEPLOYMENT_NUMBER": "1"}, "payload": `{}`},
		},
		licensed: true,
	}
}

func (s *depStore) js(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

func (s *depStore) server() *aioptest.Server {
	srv := aioptest.New()
	srv.Handle("GET", apiP, func(string, []byte) (int, string) {
		if s.deleted {
			return 404, `{"message":"not found","http_status":404}`
		}

		return 200, `{"id":"a1","type":"MCP_PROXY"}`
	})
	srv.JSON("GET", aioptest.AIMBase+"/mcp-proxies/a1/plans", `[{"id":"p1","name":"gold","status":"PUBLISHED"}]`)

	for name, path := range map[string]string{"general": "/general", "properties": "/properties", "cors": "/cors",
		"resources": "/resources", "notifications": "/notifications", "analytics": "/analytics",
		"dynamic-properties": "/properties/dynamic-provider"} {
		srv.Handle("GET", depP+path, func(string, []byte) (int, string) {
			s.mu.Lock()
			defer s.mu.Unlock()

			return 200, s.js(s.sections[name])
		})
		srv.Handle("PUT", depP+path, func(_ string, body []byte) (int, string) {
			var b map[string]any
			_ = json.Unmarshal(body, &b)
			s.mu.Lock()
			defer s.mu.Unlock()

			s.sections[name] = b

			return 200, `{}`
		})
	}

	srv.Handle("PATCH", depP, func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		s.mu.Lock()
		defer s.mu.Unlock()

		s.sections["general"]["started"] = b["started"]

		return 200, `{}`
	})
	srv.Handle("DELETE", depP+`\?kind=MCP`, func(string, []byte) (int, string) {
		s.deleted = true

		return 204, ``
	})
	srv.Handle("POST", depP+"/deployment-request", func(string, []byte) (int, string) {
		s.sections["general"]["deploymentState"] = "DEPLOYED"

		return 202, `{}`
	})
	srv.Handle("POST", depP+"/_rollback", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		s.mu.Lock()
		defer s.mu.Unlock()

		s.events = append([]map[string]any{{"id": "ev-r" + strconv.Itoa(len(s.events)), "type": "PUBLISH_API", "restoredFrom": b["eventId"]}}, s.events...)
		s.sections["general"]["deploymentState"] = "NEED_REDEPLOY"
		s.sections["general"]["updatedAt"] = "2026-12-15T10:03:00Z"

		return 200, `{}`
	})
	srv.Handle("GET", apiP+"/events/ev[0-9a-z-]*", func(path string, _ []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		for _, e := range s.events {
			if id, _ := e["id"].(string); strings.HasSuffix(path, "/"+id) {
				return 200, s.js(e)
			}
		}

		return 404, `{"message":"Event not found","http_status":404}`
	})
	srv.Handle("GET", apiP+`/events\?page=1&perPage=1&types=PUBLISH_API`, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		data := []map[string]any{}
		for _, e := range s.events {
			if e["type"] == "PUBLISH_API" {
				data = append(data, e)
			}
		}

		return 200, s.js(map[string]any{"data": data[:min(1, len(data))], "pagination": map[string]any{"totalCount": len(data)}})
	})
	srv.Handle("POST", depP+"/_transfer-ownership", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		s.sections["general"]["primaryOwner"] = map[string]any{"id": b["userId"], "type": b["userType"]}

		return 200, `{}`
	})
	srv.JSON("POST", depP+"/scoring/_evaluate", `{"status":"PENDING"}`)
	srv.Handle("PUT", depP+"/groups", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		s.sections["general"]["groups"] = b["groupIds"]

		return 200, `{}`
	})
	srv.Handle("GET", depP+"/members", func(string, []byte) (int, string) { return 200, s.js(map[string]any{"members": s.members}) })
	srv.Handle("POST", depP+"/members", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		s.members = append(s.members, map[string]any{"id": b["userId"], "roleName": b["roleName"]})

		return 200, `{}`
	})
	srv.Handle("PUT", depP+"/members/u[0-9]", func(path string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)

		for _, m := range s.members {
			if id, _ := m["id"].(string); strings.HasSuffix(path, "/"+id) {
				m["roleName"] = b["roleName"]
			}
		}

		return 200, `{}`
	})
	srv.Handle("DELETE", depP+"/members/u[0-9]", func(path string, _ []byte) (int, string) {
		kept := s.members[:0]

		for _, m := range s.members {
			if id, _ := m["id"].(string); !strings.HasSuffix(path, "/"+id) {
				kept = append(kept, m)
			}
		}

		s.members = kept

		return 204, ``
	})
	srv.Handle("GET", depP+`/metadata\?.*`, func(string, []byte) (int, string) {
		return 200, s.js(map[string]any{"data": s.metadata, "page": 1, "perPage": 100, "totalCount": len(s.metadata), "pageCount": 1})
	})
	srv.Handle("POST", depP+"/metadata", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		b["key"] = b["name"]
		s.metadata = append(s.metadata, b)

		return 201, s.js(b)
	})
	srv.Handle("PUT", depP+"/metadata/[a-z-]+", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)

		for _, m := range s.metadata {
			if m["key"] == b["name"] {
				m["value"], m["format"] = b["value"], b["format"]
			}
		}

		return 200, `{}`
	})
	srv.Handle("DELETE", depP+"/metadata/[a-z-]+", func(path string, _ []byte) (int, string) {
		kept := s.metadata[:0]

		for _, m := range s.metadata {
			if key, _ := m["key"].(string); !strings.HasSuffix(path, "/"+key) {
				kept = append(kept, m)
			}
		}

		s.metadata = kept

		return 204, ``
	})
	srv.Handle("GET", depP+"/alerts/status", func(string, []byte) (int, string) {
		return 200, s.js(map[string]any{"alertEngineLicensed": s.licensed, "enabled": true})
	})
	srv.Handle("GET", depP+"/alerts", func(string, []byte) (int, string) { return 200, s.js(append([]map[string]any{}, s.alerts...)) })
	srv.Handle("POST", depP+"/alerts", func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		b["id"] = "al1"
		s.alerts = append(s.alerts, b)

		return 201, s.js(b)
	})
	srv.Handle("GET", depP+"/alerts/al1", func(string, []byte) (int, string) {
		if len(s.alerts) == 0 {
			return 404, `{"message":"no","http_status":404}`
		}

		return 200, s.js(s.alerts[0])
	})
	srv.Handle("DELETE", depP+"/alerts/al1", func(string, []byte) (int, string) {
		s.alerts = nil

		return 204, ``
	})
	srv.Handle("GET", depP+`/audit\?.*`, func(string, []byte) (int, string) {
		return 200, `{"data":[{"id":"e1","event":"API_UPDATED","patch":"{\"clientSecret\":\"CANARY-SECRET-52\"}"}],"page":1,"perPage":10,"totalCount":1,"pageCount":1}`
	})
	srv.JSON("GET", depP+`/lineage\?from=[0-9]+&to=[0-9]+`, `{"nodes":[],"edges":[]}`)
	srv.JSON("GET", aioptest.AIMBase+"/deployable/api-roles", `["OWNER","REVIEWER","USER"]`)

	return srv
}

func file(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func run(t *testing.T, st *depStore, args ...string) (aioptest.Result, *aioptest.Server) {
	t.Helper()

	srv := st.server()

	return aioptest.Run(t, srv, append([]string{"deployable"}, args...)...), srv
}

func TestGetSectionsAndRedaction(t *testing.T) {
	st := newStore()

	for _, format := range []string{"json", "yaml", "table"} {
		r, srv := run(t, st, "get", api, "--section", "resources", "-o", format)
		if r.Err != nil || strings.Contains(r.Stdout, "CANARY-SECRET") {
			t.Fatalf("%s: %v %s", format, r.Err, r.Stdout)
		}

		if c := srv.Calls(); len(c) != 1 || c[0] != "GET "+depP+"/resources" {
			t.Fatalf("calls %v", c)
		}
	}

	if r, srv := run(t, st, "get", api, "--section", "secrets"); r.Code != 2 || len(srv.Calls()) != 0 {
		t.Fatalf("bad section: %d", r.Code)
	}

	r, _ := run(t, st, "audit", api, "-o", "json")
	if r.Err != nil || strings.Contains(r.Stdout, "CANARY-SECRET") {
		t.Fatalf("audit: %v %s", r.Err, r.Stdout)
	}
}

func TestSetSection(t *testing.T) {
	st := newStore()
	props := file(t, `{"properties":[{"key":"k","value":"v","encrypted":false}]}`)

	r, srv := run(t, st, "set", api, "--section", "properties", "-f", props, "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 1 {
		t.Fatalf("set: %v %v", r.Err, srv.Mutating())
	}

	if r, srv = run(t, st, "set", api, "--section", "properties", "-f", props, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("an unchanged section must send nothing")
	}

	res := file(t, `{"resources":[]}`)
	if r, srv = run(t, st, "set", api, "--section", "resources", "-f", res, "-o", "json"); r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
		t.Fatalf("resources must be dangerous: %d", r.Code)
	}

	masked := file(t, `{"resources":[{"configuration":{"clientSecret":"********"}}]}`)
	if r, srv = run(t, st, "set", api, "--section", "resources", "-f", masked); r.Code != 2 || len(srv.Calls()) != 0 {
		t.Fatalf("a masked document must be refused before any call: %d %v", r.Code, srv.Calls())
	}

	if r, _ = run(t, st, "set", api, "--section", "scoring", "-f", props); r.Code != 2 {
		t.Fatalf("read-only section: %d", r.Code)
	}
}

func TestStartStopAreDangerousAndIdempotent(t *testing.T) {
	st := newStore()

	r, srv := run(t, st, "start", api, "-o", "json")
	if r.Code != 2 || len(srv.Mutating()) != 0 || aioptest.PlanTier(t, r) != "dangerous" {
		t.Fatalf("start without a token: %d", r.Code)
	}

	r, _ = run(t, st, "start", api, "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["started"] != true {
		t.Fatalf("start: %v %s", r.Err, r.Stdout)
	}

	if r, srv = run(t, st, "start", api, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("starting a started API must send nothing")
	}

	tok := aioptest.Token(t, aioptest.Run(t, st.server(), "deployable", "stop", api))
	if r, _ = run(t, st, "stop", api, "--confirm", tok, "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["started"] != false {
		t.Fatalf("stop: %v", r.Err)
	}
}

func TestDeleteNeedsKindAndReadsBack404(t *testing.T) {
	st := newStore()

	r, srv := run(t, st, "delete", api, "--dry-run", "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatalf("dry run: %v", r.Err)
	}

	plan := aioptest.DecodeJSON(t, r)
	if b, _ := json.Marshal(plan); !strings.Contains(string(b), "kind=MCP") || !strings.Contains(string(b), "plan p1") {
		t.Fatalf("plan %s", b)
	}

	tok, _ := plan["confirmToken"].(string)

	r, srv = run(t, st, "delete", api, "--confirm", tok, "-o", "json")
	if r.Err != nil || srv.Mutating()[0] != "DELETE "+depP+"?kind=MCP" {
		t.Fatalf("delete: %v %v", r.Err, srv.Mutating())
	}

	// The read-back: the v2 API read after the DELETE answers 404.
	calls := srv.Calls()
	if n := len(calls); n < 2 || calls[n-2] != "DELETE "+depP+"?kind=MCP" || calls[n-1] != "GET "+apiP {
		t.Fatalf("no read-back after the delete: %v", calls)
	}

	// A server that answers 204 and keeps the API: exit 6, not "deleted".
	st = newStore()
	refusal := aioptest.Run(t, st.server(), "deployable", "delete", api)
	kept := aioptest.New().Status("DELETE", depP+`\?kind=MCP`, 204, ``).
		JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`).
		JSON("GET", depP+"/general", st.js(st.sections["general"])).
		JSON("GET", aioptest.AIMBase+"/mcp-proxies/a1/plans", `[{"id":"p1","name":"gold","status":"PUBLISHED"}]`)

	if r := aioptest.Run(t, kept, "deployable", "delete", api, "--confirm", aioptest.Token(t, refusal)); r.Code != 6 || len(kept.Mutating()) != 1 {
		t.Fatalf("API still present after the delete: exit %d, writes %v", r.Code, kept.Mutating())
	}
}

func TestDeploymentRequestTransferRollbackScore(t *testing.T) {
	st := newStore()

	if r, _ := run(t, st, "request-deployment", api, "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, srv := run(t, st, "request-deployment", api, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("a deployed API needs no deployment")
	}

	if r, _ := run(t, st, "transfer-ownership", api, "--user", "u1", "--group", "g1"); r.Code != 2 {
		t.Fatal("--user and --group together must be refused")
	}

	tok := aioptest.Token(t, aioptest.Run(t, st.server(), "deployable", "transfer-ownership", api, "--user", "u1"))
	if r, _ := run(t, st, "transfer-ownership", api, "--user", "u1", "--confirm", tok, "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, _ := run(t, st, "rollback", api); r.Code != 2 {
		t.Fatal("rollback without --to")
	}

	tok = aioptest.Token(t, aioptest.Run(t, st.server(), "deployable", "rollback", api, "--to", "ev1"))
	if r, _ := run(t, st, "rollback", api, "--to", "ev1", "--confirm", tok, "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, _ := run(t, st, "score", api, "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["scoring"] != "PENDING" {
		t.Fatalf("score: %v", r.Err)
	}
}

func TestMembersAndGroups(t *testing.T) {
	st := newStore()

	if r, _ := run(t, st, "member", "add", api, "--user", "u1", "--role", "USER", "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, srv := run(t, st, "member", "add", api, "--user", "u1", "--role", "USER", "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("re-adding the same member must send nothing")
	}

	if r, _ := run(t, st, "member", "update", api, "u1", "--role", "REVIEWER", "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, srv := run(t, st, "member", "update", api, "u0", "--role", "USER"); r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Fatalf("the primary owner's role must not change: %d", r.Code)
	}

	r, _ := run(t, st, "member", "remove", api, "u1")
	if r, _ = run(t, st, "member", "remove", api, "u1", "--confirm", aioptest.Token(t, r), "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, _ = run(t, st, "member", "list", api, "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, _ = run(t, st, "group", "set", api, "--group", "g2", "--group", "g1", "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r2, srv := run(t, st, "group", "set", api, "--group", "g1", "--group", "g2"); r2.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("the same group set must send nothing")
	}

	if r, _ = run(t, st, "group", "set", api); r.Code != 2 {
		t.Fatal("group set needs --group or --none")
	}
}

func TestMetadata(t *testing.T) {
	st := newStore()

	if r, _ := run(t, st, "metadata", "set", api, "team", "--value", "platform", "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "created" {
		t.Fatal(r.Err)
	}

	if r, srv := run(t, st, "metadata", "set", api, "team", "--value", "platform"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("same metadata must send nothing")
	}

	if r, _ := run(t, st, "metadata", "set", api, "team", "--value", "ai", "-o", "json"); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "updated" {
		t.Fatal(r.Err)
	}

	if r, _ := run(t, st, "metadata", "set", api, "team", "--value", "x", "--format", "XML"); r.Code != 2 {
		t.Fatal("bad format")
	}

	r, _ := run(t, st, "metadata", "delete", api, "team")
	if r, _ = run(t, st, "metadata", "delete", api, "team", "--confirm", aioptest.Token(t, r), "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, _ = run(t, st, "metadata", "delete", api, "team"); r.Code != 5 {
		t.Fatalf("deleting an absent entry: %d", r.Code)
	}
}

func TestAlerts(t *testing.T) {
	st := newStore()
	al := file(t, `{"name":"slow","severity":"INFO","enabled":false,"source":"REQUEST","type":"MISSING_DATA","conditions":[{"type":"MISSING_DATA","duration":5,"timeUnit":"MINUTES"}]}`)

	if r, _ := run(t, st, "alert", "create", api, "-f", al, "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	if r, srv := run(t, st, "alert", "create", api, "-f", al, "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("an alert with the same name must send nothing")
	}

	r, _ := run(t, st, "alert", "delete", api, "al1")
	if r, _ = run(t, st, "alert", "delete", api, "al1", "--confirm", aioptest.Token(t, r), "-o", "json"); r.Err != nil {
		t.Fatal(r.Err)
	}

	st.licensed = false
	if r, srv := run(t, st, "alert", "create", api, "-f", al); r.Code != 8 || len(srv.Mutating()) != 0 {
		t.Fatalf("unlicensed alert engine: %d", r.Code)
	}

	for _, args := range [][]string{{"--status", "--catalog"}, {}, {"--schema", "x"}, {"--values", "users"}} {
		if r, srv := run(t, st, append([]string{"alert", "info", api}, args...)...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("info %v: %d", args, r.Code)
		}
	}
}

func TestReadLeaves(t *testing.T) {
	st := newStore()

	for _, args := range [][]string{{"roles"}, {"lineage", api, "--since", "7d"}, {"alert", "info", api, "--status"}, {"alert", "list", api}} {
		if r, _ := run(t, st, append(args, "-o", "json")...); r.Err != nil {
			t.Errorf("%v: %v", args, r.Err)
		}
	}

	if r, _ := run(t, st, "audit", api, "--from", "yesterday"); r.Code != 2 {
		t.Fatal("bad --from")
	}
}

// V11-01: the server refuses to delete a running API (400 api.running), so
// the delete plan of a started API stops it first: the plan shows both
// steps, nothing is sent without the token, and with it PATCH started=false
// precedes the DELETE. The help text no longer promises a direct delete.
func TestDeleteOfAStartedAPIStopsItFirst(t *testing.T) {
	st := newStore()
	st.sections["general"]["started"] = true

	r, srv := run(t, st, "delete", api, "-o", "json")
	if r.Code != 2 || len(srv.Mutating()) != 0 {
		t.Fatalf("delete without a token: code %d mutating %v", r.Code, srv.Mutating())
	}

	plan := aioptest.PlanText(t, r)
	if stop, del := strings.Index(plan, `"PATCH"`), strings.Index(plan, `"DELETE"`); stop < 0 || del < stop {
		t.Fatalf("the plan does not stop before deleting: %s", plan)
	}

	r, srv = run(t, st, "delete", api, "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	if m := srv.Mutating(); len(m) != 2 || m[0] != "PATCH "+depP || m[1] != "DELETE "+depP+"?kind=MCP" {
		t.Fatalf("mutating %v", m)
	}

	// A stopped API is deleted with one request.
	st = newStore()

	r, _ = run(t, st, "delete", api, "-o", "json")
	if strings.Contains(aioptest.PlanText(t, r), `"PATCH"`) {
		t.Fatal("a stopped API needs no stop step")
	}

	del, _, err := deployable.NewDeployableCmd(&factory.Factory{}).Find([]string{"delete"})
	if err != nil || strings.Contains(del.Long, "even when it is deployed") || !strings.Contains(del.Long, "stopped first") {
		t.Fatalf("the help text still promises to delete a started API directly: %v %s", err, del.Long)
	}
}

// WP11-SEC-06: the request-deployment plan shows the state it publishes and
// warns that pending changes of any author go live.
func TestRequestDeploymentPlanShowsThePendingState(t *testing.T) {
	r, _ := run(t, newStore(), "request-deployment", api, "--dry-run", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	text := r.Stdout
	for _, want := range []string{"NEED_REDEPLOY", "started=false", "any author"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the plan does not show %q: %s", want, text)
		}
	}
}

// WP11-SEC-07: a section change that widens access or what is logged is
// dangerous; a harmless change of the same section stays a write.
func TestSetEscalatesWideningChanges(t *testing.T) {
	for name, c := range map[string]struct{ section, body string }{
		"trustAll":       {"dynamic-properties", `{"enabled":true,"configuration":{"url":"https://example.com/props","ssl":{"trustAll":true,"verifyHostname":true}}}`},
		"verifyHostname": {"dynamic-properties", `{"enabled":true,"configuration":{"url":"https://example.com/props","ssl":{"trustAll":false,"verifyHostname":false}}}`},
		// WP9-R1-01: v4 endpoint SSL names the switch hostnameVerifier.
		"hostnameVerifier": {"dynamic-properties", `{"enabled":true,"configuration":{"url":"https://example.com/props","ssl":{"trustAll":false,"hostnameVerifier":false}}}`},
		"public":           {"general", `{"name":"proxy","visibility":"PUBLIC"}`},
		"payload":          {"analytics", `{"enabled":true,"logging":{"content":{"headers":false,"payload":true}}}`},
	} {
		st := newStore()
		st.sections["general"]["visibility"] = "PRIVATE"

		r, srv := run(t, st, "set", api, "--section", c.section, "-f", file(t, c.body), "-o", "json")
		if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
			t.Errorf("%s: code %d mutating %v", name, r.Code, srv.Mutating())
		}
	}

	for name, c := range map[string]struct{ section, body string }{
		"enable provider": {"dynamic-properties", `{"enabled":true,"configuration":{"url":"https://example.com/props","ssl":{"trustAll":false,"verifyHostname":true}}}`},
		"rename":          {"general", `{"name":"proxy2","visibility":"PRIVATE"}`},
		"no payload":      {"analytics", `{"enabled":false,"logging":{"content":{"headers":false,"payload":false}}}`},
	} {
		st := newStore()
		st.sections["general"]["visibility"] = "PRIVATE"

		r, _ := run(t, st, "set", api, "--section", c.section, "-f", file(t, c.body), "--dry-run", "-o", "json")
		if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
			t.Errorf("%s: %v %s", name, r.Err, r.Stdout)
		}
	}
}

// WP11-SEC-09: ids sent in request bodies are validated like path ids, as
// a usage error before any call.
func TestBodyIDsAreValidated(t *testing.T) {
	for _, args := range [][]string{
		{"transfer-ownership", api, "--user", "../u1"},
		{"transfer-ownership", api, "--group", "g/1"},
		{"rollback", api, "--to", "ev?1"},
		{"member", "add", api, "--user", "u#1", "--role", "USER"},
		{"group", "set", api, "--group", "g1", "--group", "g%2"},
	} {
		r, srv := run(t, newStore(), args...)
		if r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: code %d calls %v", args, r.Code, srv.Calls())
		}
	}
}
