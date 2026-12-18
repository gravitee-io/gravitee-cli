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

package apply

import (
	"sort"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
)

// ReconcileKind is a gctl client-reconcile kind (apiVersion
// gctl.gravitee.io/v1alpha1): the Automation API cannot declare it, so apply
// reads it by its natural key, compares, and calls the module's imperative
// POST/PUT. It is weaker than a server upsert: not atomic, and no server dry
// run (EdgeConfiguration excepted: _validate).
type ReconcileKind struct {
	Name        string
	KeyField    string // natural key field in the body ("" for a singleton)
	Leaf        string // the imperative leaf(s) an item maps to
	DeleteLeaf  string
	Description string
	// Shape is the evidence for the request bodies: "spec" (bundled 4.14.3
	// OpenAPI), "live" (recorded from a live server) or "unverified" (UNVERIFIED-SHAPE).
	Shape string
	Tier  string // tier of a create or update before escalation
	// WriteOnly are top-level fields the server never returns
	// (credentials): sent on create only, never compared.
	WriteOnly []string
	// SecretFields are top-level fields that hold credentials: their values
	// must come from valueFrom {file|env} (APPLY-005 is an error here). A
	// secret field taken whole from one valueFrom {file|env} holds its
	// object as JSON.
	SecretFields []string
	// CreateRequires are top-level fields a create needs that the server
	// never returns, so no export carries a value: a create without one is
	// refused before any write (APPLY-007).
	CreateRequires []string
	Rank           int
	Singleton      bool
}

var reconcileKinds = []*ReconcileKind{
	{Name: "AuthProfile", KeyField: "name", Rank: 3, Tier: automation.TierWrite, Shape: "live",
		Leaf: "auth-profile create|update", DeleteLeaf: "auth-profile delete",
		WriteOnly: []string{"credentials"}, SecretFields: []string{"credentials"}, CreateRequires: []string{"credentials"},
		Description: "A stored upstream credential (AIM auth profile); credentials come from valueFrom only"},
	{Name: "Provider", KeyField: "slug", Rank: 4, Tier: automation.TierWrite, Shape: "live",
		Leaf: "provider create|update, model price", DeleteLeaf: "provider delete",
		Description: "An LLM provider with nested models[] and their pricingOverride"},
	{Name: "Guardrail", KeyField: "name", Rank: 68, Tier: automation.TierWrite, Shape: "live",
		Leaf: "guardrail create|update", DeleteLeaf: "guardrail delete",
		Description: "A guardrail (policies and resources)"},
	{Name: "WorkflowTool", KeyField: "name", Rank: 75, Tier: automation.TierWrite, Shape: "live",
		Leaf: "workflow-tool create|update", DeleteLeaf: "workflow-tool delete",
		Description: "An Arazzo workflow tool"},
	{Name: "EdgeConfiguration", Singleton: true, Rank: 99, Tier: automation.TierDangerous, Shape: "spec",
		Leaf: "edge config apply", Description: "The environment's edge configuration (a singleton; always dangerous)"},
}

// ReconcileKinds returns the reconcile kinds sorted by name.
func ReconcileKinds() []*ReconcileKind {
	out := append([]*ReconcileKind(nil), reconcileKinds...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	return out
}

// ReconcileKindNamed returns the reconcile kind called name, or nil.
func ReconcileKindNamed(name string) *ReconcileKind {
	return reconcileKindByName(name)
}

func reconcileKindByName(name string) *ReconcileKind {
	for _, k := range reconcileKinds {
		if k.Name == name {
			return k
		}
	}

	return nil
}

// singletonKey is the natural key of a singleton kind.
const singletonKey = "singleton"

func buildReconcileDoc(doc *Doc, rk *ReconcileKind, apiVersion string) (*Doc, []Finding, error) {
	if apiVersion != GctlAPIVersion {
		return nil, nil, clierr.Unsupported("%s: kind %s is a gctl client-reconcile kind", doc.Source, rk.Name).
			WithHint("set apiVersion: " + GctlAPIVersion + ", or use gctl ai " + rk.Leaf)
	}

	doc.rec = rk

	if rk.Singleton {
		doc.Hrid = singletonKey

		return doc, nil, nil
	}

	key, _ := doc.Body[rk.KeyField].(string)
	if key == "" && doc.Name != "" {
		key = doc.Name
		doc.Body[rk.KeyField] = key
	}

	if key == "" {
		return nil, nil, clierr.Usage("%s: %s needs %s (its natural key)", doc.Source, rk.Name, rk.KeyField)
	}

	if doc.Name == "" {
		doc.Name = key
	}

	doc.Hrid = key

	return doc, nil, nil
}
