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
	"encoding/json"
	"net/url"
	"strconv"
	"testing"
)

// P11.4 (G0-pat, read-only): the platform read leaves on the existing
// stack, cross-checked against raw GETs with the sandwich rule.
func TestP114_ReadsAgainstTheStack(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var apps []map[string]any
		platformRawJSON(t, gammaBase+"/modules/aim/applications", &apps)

		return strconv.Itoa(len(apps))
	}, func() string {
		return strconv.Itoa(dataLen(t, ai(t, "P11.4", "application", "list")))
	})

	aiOK(t, "P11.4", "deployable", "roles")
	aiOK(t, "P11.4", "deployable", "groups")

	var proxies struct {
		Content []map[string]any `json:"content"`
	}

	platformRawJSON(t, gammaBase+"/modules/aim/mcp-proxies?page=0&perPage=10", &proxies)

	if len(proxies.Content) > 0 {
		apiID := platformStr(proxies.Content[0], "id")

		st := aiOK(t, "P11.4", "deployable", "alert", "info", apiID, "--status")
		if _, ok := st["alertEngineLicensed"].(bool); !ok {
			t.Fatal("alert status has no licence boolean")
		}

		aiOK(t, "P11.4", "deployable", "get", apiID)
		aiOK(t, "P11.4", "plan", "list", "--api", apiID)
		aiOK(t, "P11.4", "subscription", "list", "--api", apiID)
	}

	var grs struct {
		Data       []map[string]any `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	sandwich(t, func() string {
		platformRawJSON(t, gammaBase+"/guardrails?page=1&perPage=100", &grs)

		return strconv.Itoa(grs.Pagination.TotalCount)
	}, func() string {
		doc := aiOK(t, "P11.4", "guardrail", "list", "--all")
		pg, _ := doc["pagination"].(map[string]any)

		n, _ := pg["totalCount"].(float64)

		return strconv.Itoa(int(n))
	})

	if len(grs.Data) > 0 {
		id := url.PathEscape(platformStr(grs.Data[0], "id"))
		aiOK(t, "P11.4", "guardrail", "get", id)
		aiOK(t, "P11.4", "guardrail", "apis", id)
		aiOK(t, "P11.4", "guardrail", "deployments", id)
	}

	if n := len(mutating(t)); n != 0 {
		t.Fatalf("a read test sent %d mutating request(s)", n)
	}
}

func dataLen(t *testing.T, r Result) int {
	t.Helper()

	if r.Code != 0 {
		t.Fatalf("exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	var env struct {
		Data []json.RawMessage `json:"data"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &env); err != nil {
		t.Fatal("stdout is not a list envelope")
	}

	return len(env.Data)
}
