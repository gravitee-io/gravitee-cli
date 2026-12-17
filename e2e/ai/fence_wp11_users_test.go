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

import "testing"

// The disposable user and group of P11.5 pass the fence only when every
// identity field carries this run's prefix: a body that names a real user
// by email, or a group by name, is refused (O-10 default, amendments
// 2026-12-15).
func TestFenceUsersAndGroupsNeedTheRunPrefix(t *testing.T) {
	const prefix = "dr-e2e-0a1b2c3d-"

	for name, c := range map[string]struct {
		word string
		doc  any
		want bool
	}{
		"user, mine":            {"users", map[string]any{"firstname": prefix + "u", "lastname": "e2e", "email": prefix + "u@example.com"}, true},
		"user, foreign email":   {"users", map[string]any{"firstname": prefix + "u", "email": "someone@example.com"}, false},
		"user, foreign name":    {"users", map[string]any{"firstname": "someone", "email": prefix + "u@example.com"}, false},
		"user, no identity":     {"users", map[string]any{"lastname": "e2e"}, false},
		"group, mine":           {"groups", map[string]any{"name": prefix + "g"}, true},
		"group, foreign":        {"groups", map[string]any{"name": "developers"}, false},
		"subscription, no body": {"subscriptions", map[string]any{}, false},
	} {
		if got := identityIsThisRuns(c.doc, createCollections[c.word], prefix); got != c.want {
			t.Errorf("%s: %v, want %v (pointers %v)", name, got, c.want, createCollections[c.word])
		}
	}
}
