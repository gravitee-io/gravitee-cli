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
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// W1b.1 (platform, plugin and credential reads), against raw GETs.

func TestW1b1_PlatformReads(t *testing.T) {
	requireLive(t)

	out, r := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "platform", "am", "get")
	assertNoSecrets(t, r.Stdout, r.Stderr)

	if _, ok := out["hasAccessToken"].(bool); !ok {
		t.Fatal("hasAccessToken is not a boolean")
	}

	for k := range out {
		if strings.EqualFold(k, "accessToken") {
			t.Fatal("am get carries an accessToken key")
		}
	}

	var envs []map[string]any

	sandwich(t, func() string {
		w1RawJSON(t, gammaBase+"/modules/platform/am/environments", &envs)

		return fmt.Sprint(len(envs))
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "platform", "am", "env", "list")
		data, _ := o["data"].([]any)

		return fmt.Sprint(len(data))
	})

	if len(envs) == 0 {
		t.Skip("pending S#: no AM environment on this stack")
	}

	amEnv, _ := envs[0]["id"].(string)

	var domains []map[string]any

	sandwich(t, func() string {
		w1RawJSON(t, gammaBase+"/modules/platform/am/environments/"+url.PathEscape(amEnv)+"/domains", &domains)

		return fmt.Sprint(len(domains))
	}, func() string {
		o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "platform", "am", "domain", "list", "--am-env", amEnv)
		data, _ := o["data"].([]any)

		return fmt.Sprint(len(data))
	})

	if len(domains) > 0 {
		dom, _ := domains[0]["id"].(string)

		if o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "platform", "am", "domain", "get", dom, "--am-env", amEnv); o["id"] != dom {
			t.Fatal("domain get returns another domain")
		}

		w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "platform", "am", "domain", "entrypoints", dom, "--am-env", amEnv)
		w1AssertPlatformEqualsRaw(t, amEnv, dom)
	}
}

func TestW1b1_PluginReads(t *testing.T) {
	requireLive(t)

	paths := map[string]string{
		"policy": "/gamma/organizations/%s/plugins/policies", "resource": "/gamma/organizations/%s/plugins/resources",
		"agent-provider": "/gamma/organizations/%s/plugins/agent-providers", "proxy-resource": "",
	}

	org, _ := orgEnv()

	for kind, p := range paths {
		raw := gammaBase + "/modules/aim/resources/plugins"
		if p != "" {
			raw = fmt.Sprintf(p, url.PathEscape(org))
		}

		sandwich(t, func() string {
			var items []any

			w1RawJSON(t, raw, &items)

			return fmt.Sprint(len(items))
		}, func() string {
			o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "plugin", "list", "--kind", kind)
			data, _ := o["data"].([]any)

			return fmt.Sprint(len(data))
		})
	}

	var policies []map[string]any

	w1RawJSON(t, fmt.Sprintf(paths["policy"], url.PathEscape(org)), &policies)

	if len(policies) == 0 {
		t.Skip("pending S#: no policy plugin")
	}

	first, _ := policies[0]["id"].(string)

	if o, _ := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "plugin", "schema", first); len(o) == 0 {
		t.Fatal("plugin schema is empty")
	}
}

func TestW1b1_CredentialList(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var raw struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}

		w1RawJSON(t, gammaBase+"/credentials?page=1&perPage=1", &raw)

		return fmt.Sprint(raw.Pagination.TotalCount)
	}, func() string {
		o, r := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, "ai", "credential", "list", "--all")
		assertNoSecrets(t, r.Stdout, r.Stderr)

		if strings.Contains(r.Stdout, `"reference": "/`) {
			t.Fatal("a secret reference is not masked")
		}

		data, _ := o["data"].([]any)

		return fmt.Sprint(len(data))
	})

	for _, rec := range requestsOf(t) {
		if rec.Method != http.MethodGet {
			t.Fatalf("a read sent %s", rec.Method)
		}
	}
}
