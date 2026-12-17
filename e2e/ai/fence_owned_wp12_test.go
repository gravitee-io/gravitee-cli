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

//go:build e2e_gamma

package aie2e

import (
	"net/http"
	"testing"
)

// The metric-definition owned-write rules (wp12, amendment 2026-12-15) let
// this run declare, update and delete its own custom.dr-e2e-<runid8>-… and
// additional-metrics.<type>_dr-e2e-<runid8>-… metrics, and nothing else. They
// run against a local upstream, never the live stack.
func TestFenceOwnsOnlyThisRunsMetricDefinitions(t *testing.T) {
	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)

	metrics := tGamma + "/observability/metric-definitions"
	record := metrics + "/record"

	allowed := []struct{ method, path, body string }{
		{http.MethodPost, metrics, `{"name":"custom.dr-e2e-abcd1234-m1","label":"x"}`},
		{http.MethodPost, metrics, `{"name":"additional-metrics.long_dr-e2e-abcd1234-m2","unit":"COUNT"}`},
		{http.MethodPut, record + "?name=custom.dr-e2e-abcd1234-m1", `{"label":"y"}`},
		{http.MethodDelete, record + "?name=additional-metrics.keyword_dr-e2e-abcd1234-m3", ""},
	}

	for _, a := range allowed {
		if code := send(t, p, a.method, a.path, a.body); code != http.StatusOK {
			t.Errorf("%s %s %s got %d, want 200", a.method, a.path, a.body, code)
		}
	}

	refused := []struct{ method, path, body string }{
		// Another run, a demo metric, no namespace, a nested type word.
		{http.MethodPost, metrics, `{"name":"custom.dr-e2e-ffffffff-m1"}`},
		{http.MethodPost, metrics, `{"name":"custom.actor","description":"dr-e2e-abcd1234-x"}`},
		{http.MethodPost, metrics, `{"name":"dr-e2e-abcd1234-m1"}`},
		{http.MethodPost, metrics, `{"name":"additional-metrics.long_x_dr-e2e-abcd1234-m1"}`},
		{http.MethodPost, metrics, `{"name":"additional-metrics.Long_dr-e2e-abcd1234-m1"}`},
		{http.MethodPost, metrics, `{"name":"custom.dr-e2e-abcd1234-m1","id":"demo"}`},
		{http.MethodPost, metrics + "?name=custom.dr-e2e-abcd1234-m1", `{"name":"custom.dr-e2e-abcd1234-m1"}`},
		{http.MethodPost, metrics, `not json`},
		// Record writes: the one name parameter must be this run's.
		{http.MethodPut, record + "?name=custom.actor", `{"label":"y"}`},
		{http.MethodDelete, record + "?name=custom.sub_user", ""},
		{http.MethodDelete, record, ""},
		{http.MethodDelete, record + "?name=custom.dr-e2e-abcd1234-m1&name=custom.actor", ""},
		{http.MethodDelete, record + "?name=custom.dr-e2e-abcd1234-m1&x=1", ""},
		{http.MethodDelete, record + "?name=%zz", ""},
		{http.MethodPost, record + "?name=custom.dr-e2e-abcd1234-m1", `{}`},
		// Not this org/env, or not a clean path.
		{http.MethodDelete, "/gamma/organizations/OTHER/environments/DEFAULT/observability/metric-definitions/record?name=custom.dr-e2e-abcd1234-m1", ""},
		{http.MethodDelete, metrics + "/../metric-definitions/record?name=custom.dr-e2e-abcd1234-m1", ""},
	}

	for _, r := range refused {
		if code := send(t, p, r.method, r.path, r.body); code != http.StatusForbidden {
			t.Errorf("%s %s %s got %d, want 403", r.method, r.path, r.body, code)
		}
	}

	if hits.Load() != int32(len(allowed)) {
		t.Fatalf("upstream hits = %d, want %d", hits.Load(), len(allowed))
	}

	// A method override is still refused on an owned metric.
	if code := send(t, p, http.MethodPost, metrics, `{"name":"custom.dr-e2e-abcd1234-m9"}`, "X-HTTP-Method-Override", "DELETE"); code != http.StatusForbidden {
		t.Fatalf("method override: %d", code)
	}
}

// The ESM explorer owned-write rules (amendment 2026-12-15): a read through
// a connection of this run (registered on its create) is allowed, any other
// connection, an extra id, a query or a test of a non-fixture target is
// refused.
func TestFenceOwnsOnlyThisRunsESMExplorerReads(t *testing.T) {
	t.Setenv("E2E_KAFKA_BOOTSTRAP", "kafka-fixture.example.com:19092")

	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)
	p.Register("11111111-2222-4333-8444-555555555555")

	esm := tGamma + "/modules/esm/kafka-explorer"
	mine := `{"connectionId":"11111111-2222-4333-8444-555555555555"}`

	allowed := []struct{ method, path, body string }{
		{http.MethodPost, esm + "/describe-cluster", mine},
		{http.MethodPost, esm + "/list-topics", mine},
		{http.MethodPost, esm + "/list-topics?page=2&perPage=5", mine},
		{http.MethodPost, esm + "/list-consumer-groups?page=1&perPage=100", mine},
		{http.MethodPost, esm + "/describe-topic", `{"connectionId":"11111111-2222-4333-8444-555555555555","topicName":"t"}`},
		{http.MethodPost, esm + "/browse-messages?limit=5", mine},
		{http.MethodPost, esm + "/connections/_test", `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"kafka-fixture.example.com:19092"}}`},
		{http.MethodPost, "/management/organizations/DEFAULT/environments/DEFAULT/configuration/groups", `{"name":"dr-e2e-abcd1234-g"}`},
	}

	for _, a := range allowed {
		if code := send(t, p, a.method, a.path, a.body); code != http.StatusOK {
			t.Errorf("%s %s %s got %d, want 200", a.method, a.path, a.body, code)
		}
	}

	refused := []struct{ method, path, body string }{
		{http.MethodPost, esm + "/../kafka-explorer/describe-cluster", mine},
		{http.MethodPost, esm + "/describe-cluster", `{"connectionId":"demo-connection"}`},
		{http.MethodPost, esm + "/describe-cluster", `{}`},
		{http.MethodPost, esm + "/describe-cluster", `{"connectionId":"11111111-2222-4333-8444-555555555555","id":"demo"}`},
		{http.MethodPost, esm + "/describe-cluster?x=1", mine},
		{http.MethodPost, esm + "/describe-cluster?page=1", mine},
		{http.MethodPost, esm + "/list-topics?page=1&perPage=5&sortBy=name", mine},
		{http.MethodPost, esm + "/list-consumer-groups?page=1&page=2", mine},
		{http.MethodPost, esm + "/list-consumer-groups?perPage=x", mine},
		{http.MethodPost, esm + "/list-consumer-groups?page=1", `{"connectionId":"demo-connection"}`},
		{http.MethodPost, esm + "/browse-messages", mine},
		{http.MethodPost, esm + "/browse-messages?limit=5&limit=6", mine},
		{http.MethodPost, esm + "/browse-messages?limit=5", `{"connectionId":"demo-connection"}`},
		{http.MethodPost, esm + "/connections/_test", `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"elsewhere.example.com:9092"}}`},
		{http.MethodPost, esm + "/connections/_test", `{}`},
		{http.MethodPost, esm + "/unknown-op", mine},
		{http.MethodPost, "/management/organizations/DEFAULT/environments/DEFAULT/configuration/groups", `{"name":"demo-group"}`},
	}

	for _, r := range refused {
		if code := send(t, p, r.method, r.path, r.body); code != http.StatusForbidden {
			t.Errorf("%s %s %s got %d, want 403", r.method, r.path, r.body, code)
		}
	}

	if hits.Load() != int32(len(allowed)) {
		t.Fatalf("upstream hits = %d, want %d", hits.Load(), len(allowed))
	}

	// Without a fixture the connection test is never allowed.
	t.Setenv("E2E_KAFKA_BOOTSTRAP", "")

	if code := send(t, p, http.MethodPost, esm+"/connections/_test", `{"target":{"bootstrapServers":""}}`); code != http.StatusForbidden {
		t.Fatalf("test without a fixture: %d", code)
	}
}

// The sweeper's metric matcher accepts only this run's namespaced names.
func TestSweepMatchesOnlyThisRunsMetricNames(t *testing.T) {
	st := sweepTarget{name: "metric-definitions"}

	for v, want := range map[string]bool{
		"custom.dr-e2e-abcd1234-m1":                      true,
		"additional-metrics.double_dr-e2e-abcd1234-m2":   true,
		"custom.dr-e2e-ffffffff-m1":                      false,
		"dr-e2e-abcd1234-m1":                             false,
		"custom.actor":                                   false,
		"additional-metrics.keyword_sub_dr-e2e-abcd1234": false,
	} {
		if got := st.matches(v, "abcd1234"); got != want {
			t.Errorf("%s: %v, want %v", v, got, want)
		}
	}

	if st.matches("custom.dr-e2e-abcd1234-m1", "not-a-run") {
		t.Fatal("an invalid run id matched")
	}
}

// The ESM member leaves of O12.10 (amendment 2026-12-15, wp12 r1s3): the
// run creates a disposable user named with its prefix; its id, registered
// on create, owns the member routes that carry it. A real user, another
// run's user, or a member route of a connection that is not this run's is
// refused. The SASL listener of the fixture is a second allowed test target.
func TestFenceOwnsOnlyThisRunsESMMembers(t *testing.T) {
	t.Setenv("E2E_KAFKA_BOOTSTRAP", "kafka-fixture.example.com:19092")
	t.Setenv("E2E_KAFKA_SASL_BOOTSTRAP", "kafka-fixture.example.com:19093")

	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)

	const (
		conn = "11111111-2222-4333-8444-555555555555"
		user = "66666666-7777-4888-9999-000000000000"
	)

	p.Register(conn)
	p.Register(user)

	users := "/management/organizations/DEFAULT/users"
	members := tGamma + "/modules/esm/kafka-explorer/connections/" + conn + "/members"

	allowed := []struct{ method, path, body string }{
		{http.MethodPost, users, `{"firstname":"dr-e2e-abcd1234-u","lastname":"e2e","email":"dr-e2e-abcd1234-u@example.com"}`},
		{http.MethodPost, members, `{"userId":"` + user + `","roleName":"USER"}`},
		{http.MethodPut, members + "/" + user, `{"roleName":"OWNER"}`},
		{http.MethodDelete, members + "/" + user, ""},
		{http.MethodPost, members + "/_transfer-ownership", `{"userId":"` + user + `","currentPrimaryOwnerNewRole":"OWNER"}`},
		{http.MethodDelete, users + "/" + user, ""},
		{http.MethodPost, tGamma + "/modules/esm/kafka-explorer/connections/_test", `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"kafka-fixture.example.com:19093"}}`},
	}

	for _, a := range allowed {
		if code := send(t, p, a.method, a.path, a.body); code != http.StatusOK {
			t.Errorf("%s %s %s got %d, want 200", a.method, a.path, a.body, code)
		}
	}

	other := tGamma + "/modules/esm/kafka-explorer/connections/demo-connection/members"

	refused := []struct{ method, path, body string }{
		{http.MethodPost, users, `{"firstname":"someone","email":"someone@example.com"}`},
		{http.MethodPost, users, `{"firstname":"dr-e2e-abcd1234-u","email":"someone@example.com"}`},
		{http.MethodPost, users, `{"firstname":"dr-e2e-ffffffff-u","email":"dr-e2e-ffffffff-u@example.com"}`},
		{http.MethodDelete, users + "/demo-user", ""},
		{http.MethodPut, members + "/demo-user", `{"roleName":"OWNER"}`},
		{http.MethodDelete, members + "/demo-user", ""},
		{http.MethodPost, other, `{"userId":"` + user + `","roleName":"USER"}`},
		{http.MethodPost, other + "/_transfer-ownership", `{"userId":"` + user + `"}`},
		{http.MethodPut, other + "/" + user, `{"roleName":"OWNER"}`},
	}

	for _, r := range refused {
		if code := send(t, p, r.method, r.path, r.body); code != http.StatusForbidden {
			t.Errorf("%s %s %s got %d, want 403", r.method, r.path, r.body, code)
		}
	}

	if hits.Load() != int32(len(allowed)) {
		t.Fatalf("upstream hits = %d, want %d", hits.Load(), len(allowed))
	}
}

// The users sweep target accepts only this run's users.
func TestSweepMatchesOnlyThisRunsUsers(t *testing.T) {
	st := sweepTarget{name: "users"}

	for v, want := range map[string]bool{
		"dr-e2e-abcd1234-u":             true,
		"dr-e2e-abcd1234-u@example.com": true,
		"dr-e2e-ffffffff-u":             false,
		"admin":                         false,
		"someone@example.com":           false,
	} {
		if got := st.matches(v, "abcd1234"); got != want {
			t.Errorf("%s: %v, want %v", v, got, want)
		}
	}
}
