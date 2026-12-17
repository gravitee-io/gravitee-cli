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

// Fence registrations of wp15 (round 2).
func init() {
	// POST {V2}/apis/_verify/paths checks whether context paths are free;
	// it stores nothing (api create flags, import --dry-run).
	registerNonpersist(http.MethodPost, `^/management/v2/(organizations/[^/]+/)?environments/[^/]+/apis/_verify/paths$`)
	// POST {V2}/apis/_search is the API search (body {query}); it stores
	// nothing (api get --name, promote's target lookup).
	registerNonpersist(http.MethodPost, `^/management/v2/(organizations/[^/]+/)?environments/[^/]+/apis/_search$`)
	// POST {V1ORG}/users/{id}/tokens creates a token named by /name; the
	// created id is registered so its DELETE is allowed.
	registerCreateCollection("tokens", "/name")
}

// The org-less management v2 form that gctl apim uses
// (/management/v2/environments/{env}/...) gets the same positional fence as
// the org form, in the configured environment only (wp15).
func TestSafetyProxyOrglessV2Fence(t *testing.T) {
	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)

	const base = "/management/v2/environments/DEFAULT"

	p.Register("11111111-2222-4333-8444-555555555555")

	allowed := []struct{ method, path, body string }{
		{http.MethodPost, base + "/apis/11111111-2222-4333-8444-555555555555/deployments", `{"deploymentLabel":"x"}`},
		{http.MethodPost, base + "/apis/11111111-2222-4333-8444-555555555555/_rollback", `{"eventId":"e"}`},
		{http.MethodPut, base + "/apis/11111111-2222-4333-8444-555555555555", `{"name":"dr-e2e-abcd1234-api"}`},
	}

	for _, a := range allowed {
		if code := send(t, p, a.method, a.path, a.body); code != 200 {
			t.Errorf("%s %s got %d, want 200", a.method, a.path, code)
		}
	}

	refused := []struct{ method, path, body string }{
		{http.MethodPost, base + "/apis/victim/deployments", ""},
		{http.MethodPost, base + "/apis/victim/_rollback", `{"eventId":"e"}`},
		{http.MethodPut, base + "/apis/victim", `{"name":"dr-e2e-abcd1234-x"}`},
		{http.MethodDelete, base + "/apis/11111111-2222-4333-8444-555555555555/../victim", ""},
		{http.MethodPost, "/management/v2/environments/OTHER/apis/11111111-2222-4333-8444-555555555555/deployments", ""},
		{http.MethodPost, "/management/v2/environments/DEFAULT", ""},
		{http.MethodPost, "/management/organizations/DEFAULT/configuration/tags", `{"key":"dr-e2e-abcd1234-t","name":"dr-e2e-abcd1234-t"}`},
	}

	for _, r := range refused {
		if code := send(t, p, r.method, r.path, r.body); code != 403 {
			t.Errorf("%s %s got %d, want 403", r.method, r.path, code)
		}
	}

	if hits.Load() != int32(len(allowed)) {
		t.Fatalf("hits = %d, want %d", hits.Load(), len(allowed))
	}
}
