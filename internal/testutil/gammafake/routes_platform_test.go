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
	"net/http"
	"testing"
)

// The fake am-config PUT follows the platform 4.14.3 save (spikes.md
// WP1-R2S4): blank baseUrl or amOrganizationId -> 400; every field is
// replaced (a missing one is cleared); trailing slashes of baseUrl are
// stripped; a missing or null token keeps the stored one, a token without
// text clears it.
func TestAMConfigPutReplacesEveryField(t *testing.T) {
	s := New(t)
	cfg := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/platform/am/am-config"

	for _, bad := range []map[string]any{
		{"amOrganizationId": "o"}, {"baseUrl": " ", "amOrganizationId": "o"},
		{"baseUrl": "https://am.example.com"}, {"baseUrl": "https://am.example.com", "amOrganizationId": ""},
	} {
		if code, out := daemonCall(t, s, http.MethodPut, cfg, bad); code != http.StatusBadRequest || out["message"] == nil {
			t.Fatalf("%v: %d %v", bad, code, out)
		}
	}

	code, out := daemonCall(t, s, http.MethodPut, cfg, map[string]any{"baseUrl": "https://am2.example.com//", "amOrganizationId": "o"})
	if code != http.StatusOK || out["baseUrl"] != "https://am2.example.com" || out["gatewayUrl"] != nil || out["hasAccessToken"] != true {
		t.Fatalf("partial PUT: %d %v", code, out)
	}

	if _, got := daemonCall(t, s, http.MethodGet, cfg, nil); got["defaultDomainId"] != nil || got["amOrganizationId"] != "o" {
		t.Fatalf("GET after the PUT: %v", got)
	}

	body := map[string]any{"baseUrl": "https://am.example.com", "amOrganizationId": "o", "serviceAccountAccessToken": nil}
	if _, got := daemonCall(t, s, http.MethodPut, cfg, body); got["hasAccessToken"] != true {
		t.Fatalf("null token: %v", got)
	}

	body["serviceAccountAccessToken"] = "  "
	if _, got := daemonCall(t, s, http.MethodPut, cfg, body); got["hasAccessToken"] != false {
		t.Fatalf("blank token: %v", got)
	}

	body["serviceAccountAccessToken"] = "synthetic-am-token"
	if _, got := daemonCall(t, s, http.MethodPut, cfg, body); got["hasAccessToken"] != true {
		t.Fatalf("token: %v", got)
	}

	if code, _ := daemonCall(t, s, http.MethodPut, cfg, []int{1}); code != http.StatusBadRequest {
		t.Fatalf("not an object: %d", code)
	}
}
