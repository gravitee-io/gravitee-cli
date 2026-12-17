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
	"testing"

	"gravitee.io/gctl/internal/gamma"
)

// WP3 sweep targets (07 §7.2). Catalog sources and servers keep their name
// below the top level (definition.name, definition.serverInfo.name), so a
// flattening adapter lifts it into "sweepName" for the sweeper. An apim.api
// source, which `mcp-server tool import-from-apis` makes the server create,
// has no definition.name: it names the run only in definition.apiName
// (review V-01). Targets run after the base list, so studios (base
// mcp-proxies) go before the servers they serve, and servers before their
// sources.
func init() {
	registerSweepTarget(sweepTarget{name: "wp3-catalog-mcp-servers", list: "{GAMMA}/modules/aim/catalog/mcp-servers",
		adapter:   flatten{gamma.AIMPage{}, [][]string{{"definition", "serverInfo", "name"}}},
		deleteFmt: "{GAMMA}/modules/aim/catalog/mcp-servers/%s", fields: []string{"sweepName"}})
	registerSweepTarget(sweepTarget{name: "wp3-catalog-sources", list: "{GAMMA}/modules/aim/catalog/sources",
		adapter:   flatten{gamma.AIMPage{}, [][]string{{"definition", "name"}, {"definition", "apiName"}}},
		deleteFmt: "{GAMMA}/modules/aim/catalog/sources/%s", fields: []string{"sweepName"}})
	registerSweepTarget(sweepTarget{name: "wp3-workflow-tools", list: "{GAMMA}/modules/aim/workflow-tools",
		adapter: gamma.AIMPage{}, deleteFmt: "{GAMMA}/modules/aim/workflow-tools/%s", fields: []string{"name"}})
}

// flatten decodes a page and copies the first nested string found along
// paths into "sweepName".
type flatten struct {
	inner gamma.Adapter
	paths [][]string
}

func (a flatten) Query(p, n int) url.Values { return a.inner.Query(p, n) }

func (a flatten) Paged() bool { return a.inner.Paged() }

func (a flatten) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	items, total, per, err := a.inner.Decode(body)
	if err != nil {
		return nil, 0, 0, err
	}

	out := make([]json.RawMessage, 0, len(items))

	for _, raw := range items {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			out = append(out, raw)

			continue
		}

		for _, path := range a.paths {
			var cur any = m
			for _, k := range path {
				obj, _ := cur.(map[string]any)
				cur = obj[k]
			}

			if s, ok := cur.(string); ok && s != "" {
				m["sweepName"] = s

				break
			}
		}

		b, _ := json.Marshal(m)
		out = append(out, b)
	}

	return out, total, per, nil
}

// Review V-01: the catalog-sources target sees an apim.api source by its
// definition.apiName (it has no definition.name).
func TestWP3SweepSeesAPISources(t *testing.T) {
	var target *sweepTarget

	for i := range extraSweepTargets {
		if extraSweepTargets[i].name == "wp3-catalog-sources" {
			target = &extraSweepTargets[i]
		}
	}

	if target == nil {
		t.Fatal("wp3-catalog-sources is not registered")
	}

	page := []byte(`{"data":[` +
		`{"id":"a","sourceKind":"apim.api","definition":{"type":"apim.api","apiId":"x","apiName":"dr-e2e-0123abcd-wfsrc"}},` +
		`{"id":"b","sourceKind":"manual","definition":{"type":"manual","name":"dr-e2e-0123abcd-manual"}}],` +
		`"pagination":{"page":1,"perPage":10,"totalCount":2}}`)

	items, _, _, err := target.adapter.Decode(page)
	if err != nil || len(items) != 2 {
		t.Fatalf("decode: %v, %d items", err, len(items))
	}

	for i, want := range []string{"dr-e2e-0123abcd-wfsrc", "dr-e2e-0123abcd-manual"} {
		var m map[string]any
		_ = json.Unmarshal(items[i], &m)

		if m["sweepName"] != want {
			t.Fatalf("item %d sweepName = %v, want %s", i, m["sweepName"], want)
		}
	}
}
