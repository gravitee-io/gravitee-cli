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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/gamma"
)

// Sweep targets of wp5-agent. Catalog objects carry their name at
// definition.name, which the sweeper's top-level field match cannot see:
// definitionName copies it to a top-level "_definitionName" while decoding.
// The identities of the run's agents are unlinked before ANY other target
// (an early target): an agent with an identity is not deleted (409
// agent.identity.present), and a source delete (wp3 and wp5 both sweep
// sources) cascades to it and leaves the identity behind for good, which
// also blocks its Agent Identity Provider (PG-WP5-1). An unbound agent
// answers 404. Then A2A proxies (they front agents), the agents, and sources
// last (their delete cascades to whatever is left in them).
func init() {
	registerEarlySweepTarget(sweepTarget{
		"wp5-agent-identities", "{GAMMA}/modules/aim/catalog/agents", definitionName{gamma.AIMPage{}},
		"{GAMMA}/modules/aim/catalog/agents/%s/identity", []string{"_definitionName", "slug"},
	})

	for _, st := range []sweepTarget{
		{"wp5-a2a-proxies", "{GAMMA}/modules/aim/a2a-proxies", gamma.SpringPage{}, "{GAMMA}/modules/aim/a2a-proxies/%s", []string{"name", "contextPath"}},
		{"wp5-agents", "{GAMMA}/modules/aim/catalog/agents", definitionName{gamma.AIMPage{}}, "{GAMMA}/modules/aim/catalog/agents/%s", []string{"_definitionName", "slug"}},
		{"wp5-catalog-models", "{GAMMA}/modules/aim/catalog/models", definitionName{gamma.AIMPage{}}, "{GAMMA}/modules/aim/catalog/models/%s", []string{"_definitionName", "slug"}},
		{"wp5-skills", "{GAMMA}/modules/aim/catalog/skills", definitionName{gamma.AIMPage{}}, "{GAMMA}/modules/aim/catalog/skills/%s", []string{"_definitionName", "slug"}},
		{"wp5-knowledge", "{GAMMA}/modules/aim/catalog/knowledge", definitionName{gamma.AIMPage{}}, "{GAMMA}/modules/aim/catalog/knowledge/%s", []string{"_definitionName", "slug"}},
		{"wp5-sources", "{GAMMA}/modules/aim/catalog/sources", definitionName{gamma.AIMPage{}}, "{GAMMA}/modules/aim/catalog/sources/%s", []string{"_definitionName"}},
	} {
		registerSweepTarget(st)
	}
}

// definitionName wraps a page adapter and lifts definition.name to a
// top-level "_definitionName" of each item.
type definitionName struct{ inner gamma.Adapter }

// Query implements gamma.Adapter.
func (d definitionName) Query(p, n int) url.Values { return d.inner.Query(p, n) }

// Paged implements gamma.Adapter.
func (d definitionName) Paged() bool { return d.inner.Paged() }

// Decode implements gamma.Adapter.
func (d definitionName) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	items, total, perPage, err := d.inner.Decode(body)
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

		if def, ok := m["definition"].(map[string]any); ok {
			if n, ok := def["name"].(string); ok {
				m["_definitionName"] = n
			}
		}

		b, _ := json.Marshal(m)
		out = append(out, b)
	}

	return out, total, perPage, nil
}

// PG-WP5-1: the sweep unlinks the identities of the run's agents before any
// other delete (a source or application delete of another area included).
func TestSweepUnlinksAgentIdentitiesFirst(t *testing.T) {
	targets := sweepTargets()
	if len(targets) == 0 || targets[0].name != "wp5-agent-identities" || !strings.HasSuffix(targets[0].deleteFmt, "/catalog/agents/%s/identity") {
		t.Fatalf("first sweep target %q, want wp5-agent-identities", targets[0].name)
	}
}
