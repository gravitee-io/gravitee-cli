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

import "net/http"

// wp4-llm fence registrations (07 §8.2), from init() so the WP0 files stay
// untouched.
//
//   - Non-persisting POSTs (G0-nonpersist): the name/path/slug pre-flight
//     checks, and the provider connection test (an outbound call that
//     stores nothing, SB-LLM-3).
//   - Create collections whose POST must register the new id so the run can
//     later address it: the LLM import (identity /api/name, SB-LLM-5) and
//     _duplicate (allowed only under an owned source id; the copy's id is
//     registered).
//
// The parked `ai workspace` group (amendments 2026-12-15) registers nothing:
// a write to ai-workspaces is refused by the fence.
func init() {
	aim := `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim`

	registerNonpersist(http.MethodPost, aim+`/llm-proxies/_verify/(paths|entity-id)$`)
	registerNonpersist(http.MethodPost, aim+`/providers/_verify/slug$`)
	registerNonpersist(http.MethodPost, aim+`/providers/_test$`)

	registerCreateCollection("definition", "/api/name")
	registerCreateCollection("_duplicate")
}
