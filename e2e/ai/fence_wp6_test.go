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

// Fence registrations of wp6-declarative (07 §3.2 hooks).
func init() {
	// POST {V2}/subscription-forms creates a form named by /name (D6b.6).
	registerCreateCollection("subscription-forms", "/name")
	// Automation upserts on these collections are named by /hrid; they are
	// sent only as PUT ?dryRun=true (D6b.1), which the nonpersist rule
	// already allows, and are listed so a real upsert of this run's hrid
	// is allowed too.
	registerCreateCollection("dictionaries", "/hrid", "/name")
	registerCreateCollection("shared-policy-groups", "/hrid", "/name")
	// X3 links an agent of this run to an OAuth client: POST
	// {AIM}/catalog/agents/{id}/identity (only under this run's agent id).
	registerPathWord("identity")
	// A provider create answers its models with their ids; apply prices
	// them in the same run (PUT {AIM}/providers/{id}/models/{modelId}).
	registerCreatedChildren("providers", "/models/*/id")
}
