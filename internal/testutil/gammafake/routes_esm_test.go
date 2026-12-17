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

package gammafake

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"
)

// Like 4.14.3 (spike WP12-C2-1), a second ESM connection with a name is
// 409 CONFLICT and a second DELETE is 404.
func TestESMConnectionNamesAreUnique(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer/connections"
	body := []byte(`{"name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"}}`)

	do := func(method, url string, body []byte) int {
		req, err := http.NewRequest(method, url, bytes.NewReader(body)) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		return resp.StatusCode
	}

	if got := do(http.MethodPost, base, body); got != http.StatusCreated {
		t.Fatalf("first create: %d", got)
	}

	if got := do(http.MethodPost, base, body); got != http.StatusConflict {
		t.Fatalf("second create: %d, want 409", got)
	}

	if got := do(http.MethodDelete, base+"/conn-1", nil); got != http.StatusNoContent {
		t.Fatalf("delete: %d", got)
	}

	if got := do(http.MethodDelete, base+"/conn-1", nil); got != http.StatusNotFound {
		t.Fatalf("second delete: %d, want 404", got)
	}
}

// Like 4.14.3 (spike WP12-C3-1, a SASL Kafka fixture with a control): a
// PUT whose security block lacks the password keeps the stored one, so the
// explorer still authenticates; a PUT without a security block drops it.
// Control: a SASL connection whose secret is gone answers 502.
func TestESMConnectionPUTKeepsTheSecret(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer"
	mech := `"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"SCRAM-SHA-256","username":"svc"%s}}}`
	target := `"target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"}`

	do := func(method, url, body string) int {
		req, err := http.NewRequest(method, url, bytes.NewReader([]byte(body))) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		return resp.StatusCode
	}

	describe := func() int {
		return do(http.MethodPost, base+"/describe-cluster", `{"connectionId":"conn-1"}`)
	}

	if got := do(http.MethodPost, base+"/connections", `{"name":"dr-sasl",`+target+`,`+fmt.Sprintf(mech, `,"password":"placeholder"`)+`}`); got != http.StatusCreated {
		t.Fatalf("create: %d", got)
	}

	if got := do(http.MethodPut, base+"/connections/conn-1", `{"name":"dr-sasl","description":"x",`+target+`,`+fmt.Sprintf(mech, "")+`}`); got != http.StatusOK || describe() != http.StatusOK {
		t.Fatalf("PUT without the password: %d, describe %d", got, describe())
	}

	if got := do(http.MethodPut, base+"/connections/conn-1", `{"name":"dr-sasl",`+target+`}`); got != http.StatusOK || describe() != http.StatusOK {
		t.Fatalf("PUT without security: %d, describe %d (no SASL any more)", got, describe())
	}

	// Control: SASL again without a password has no secret to keep.
	if got := do(http.MethodPut, base+"/connections/conn-1", `{"name":"dr-sasl",`+target+`,`+fmt.Sprintf(mech, "")+`}`); got != http.StatusOK || describe() != http.StatusBadGateway {
		t.Fatalf("control: PUT %d, describe %d, want 502", got, describe())
	}

	if got := do(http.MethodPost, base+"/connections/_test", `{`+target+`,`+fmt.Sprintf(mech, "")+`}`); got != http.StatusBadRequest {
		t.Fatalf("test of a draft without the password: %d, want 400", got)
	}
}

// The member rules of 4.14.3 (spike WP12-C3-1).
func TestESMMemberRules(t *testing.T) {
	s := New(t)
	members := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer/connections/c1/members"

	do := func(method, url, body string) int {
		req, err := http.NewRequest(method, url, bytes.NewReader([]byte(body))) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		return resp.StatusCode
	}

	steps := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "", `{"userId":"u2","roleName":"PRIMARY_OWNER"}`, 400},
		{http.MethodPost, "", `{"userId":"u2","roleName":"NOPE"}`, 404},
		{http.MethodPost, "", `{"userId":"unknown-1","roleName":"USER"}`, 404},
		{http.MethodPost, "", `{"userId":"u2","roleName":"USER"}`, 201},
		{http.MethodPost, "", `{"userId":"u2","roleName":"USER"}`, 400},
		{http.MethodPut, "/u2", `{"roleName":"OWNER"}`, 200},
		{http.MethodPut, "/u2", `{"roleName":"OWNER"}`, 200},
		{http.MethodPut, "/u2", `{"roleName":"PRIMARY_OWNER"}`, 400},
		{http.MethodPut, "/user-1", `{"roleName":"USER"}`, 409},
		{http.MethodDelete, "/user-1", ``, 409},
		{http.MethodPost, "/_transfer-ownership", `{"userId":"u2","currentPrimaryOwnerNewRole":"PRIMARY_OWNER"}`, 400},
		{http.MethodPost, "/_transfer-ownership", `{"userId":"u2","currentPrimaryOwnerNewRole":"OWNER"}`, 204},
		{http.MethodPost, "/_transfer-ownership", `{"userId":"u2"}`, 204},
		{http.MethodDelete, "/u2", ``, 409},
		{http.MethodDelete, "/user-1", ``, 204},
		{http.MethodDelete, "/user-1", ``, 204},
		{http.MethodPost, "/groups", `{"groupId":"g1","roleName":"USER"}`, 201},
		{http.MethodPut, "/groups/g1", `{"roleName":"USER"}`, 400},
		{http.MethodPut, "/groups/g1", `{"roleName":"OWNER"}`, 204},
		{http.MethodDelete, "/groups/g1", ``, 204},
	}

	for i, st := range steps {
		if got := do(st.method, members+st.path, st.body); got != st.want {
			t.Fatalf("step %d %s %s: %d, want %d", i, st.method, st.path, got, st.want)
		}
	}
}

// Like 4.14.3 (spike WP12-R2S2): the explorer answers a connection id it
// does not have 404 NOT_FOUND and a broker id the cluster does not have
// 400 INVALID_PARAMETERS.
func TestESMExplorerUnknowns(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer"
	do := func(path, body string) int {
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader([]byte(body))) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		return resp.StatusCode
	}

	if got := do("/describe-cluster", `{"connectionId":"gone"}`); got != http.StatusNotFound {
		t.Fatalf("unknown connection: %d", got)
	}

	if got := do("/connections", `{"name":"dr-plain","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`); got != http.StatusCreated {
		t.Fatalf("create: %d", got)
	}

	for body, want := range map[string]int{
		`{"connectionId":"conn-1","brokerId":0}`: http.StatusOK,
		`{"connectionId":"conn-1","brokerId":9}`: http.StatusBadRequest,
	} {
		if got := do("/describe-broker", body); got != want {
			t.Fatalf("describe-broker %s: %d, want %d", body, got, want)
		}
	}
}
