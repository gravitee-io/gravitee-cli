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
	"io"
	"net/http"
	"testing"
)

// The plugin routes answer with the live 4.14.3 statuses (spikes.md
// WP1-C9): 200 for every catalogue read, 204 for key-less's schema and mtls's
// page, 404 for an unknown id, and no route for agent-provider pages or a
// single proxy-resource.
func TestPluginRoutesServe(t *testing.T) {
	s := New(t)
	org := "/gamma/organizations/DEFAULT/plugins"
	aim := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/resources/plugins"

	for path, want := range map[string]int{
		org + "/policies": 200, org + "/policies/rate-limit": 200, org + "/policies/rate-limit/schema": 200,
		org + "/policies/rate-limit/documentation": 200, org + "/resources/cache/documentation": 200,
		org + "/agent-providers/azure-foundry/schema": 200, aim: 200, aim + "/cache/schema": 200,
		org + "/policies/key-less/schema": 204, org + "/policies/mtls/documentation": 204,
		org + "/policies/dr-unknown-plugin": 404, org + "/resources/dr-unknown-plugin/schema": 404,
		org + "/resources/dr-unknown-plugin/documentation": 404, aim + "/dr-unknown-plugin/schema": 404,
		org + "/agent-providers/azure-foundry/documentation": 404, aim + "/cache": 404,
	} {
		resp, err := http.Get(s.URL + path) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != want || (want == 204) != (len(body) == 0) {
			t.Errorf("GET %s: %d with %d bytes, want %d", path, resp.StatusCode, len(body), want)
		}
	}
}
