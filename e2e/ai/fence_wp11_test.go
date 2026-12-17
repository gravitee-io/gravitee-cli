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

// Write-fence hooks of wp11-platform (07 §12.2): a guardrail is created by
// POST {GAMMA}/guardrails and named by /name. A subscription is created by
// POST {PX}/subscriptions under a run-owned proxy (the path is owned, the
// body names no object); listing the collection registers the new
// subscription id so the run can act on it.
//
// The member, group and ownership leaves need a second user and an
// environment group (O-10, N-3; default taken 2026-12-15): the run creates
// a disposable user (POST {V1ORG}/users, named by /firstname and /email)
// and group (POST {V1}/configuration/groups, named by /name), both with the
// run prefix, and removes them when the test ends.
func init() {
	registerCreateCollection("guardrails", "/name")
	registerCreateCollection("subscriptions")
	registerCreateCollection("users", "/firstname", "/email")
	registerCreateCollection("groups", "/name")
}
