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

package doctor

import "sort"

// Check is one registered doctor check. Requires lists the module ids the
// check needs; a missing module makes it skip, never fail.
type Check struct {
	Run         func(e *Env) []Finding
	ID          string   `json:"id"`
	Severity    string   `json:"severity"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Requires    []string `json:"requires"`
	// APIScoped checks honour --api.
	APIScoped bool `json:"apiScoped"`
	// Standalone checks run even when the Gamma modules cannot be read
	// (the connectivity check: it says why nothing else could run).
	Standalone bool `json:"-"`
}

var registry = map[string]Check{}

// register adds a check; a duplicate id is a programming error.
func register(c Check) {
	if _, dup := registry[c.ID]; dup {
		panic("doctor: duplicate check " + c.ID)
	}

	if c.Requires == nil {
		c.Requires = []string{}
	}

	registry[c.ID] = c
}

// Checks returns every registered check, sorted by id.
func Checks() []Check {
	out := make([]Check, 0, len(registry))
	for _, c := range registry {
		out = append(out, c)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	return out
}

// Lookup returns the check with id.
func Lookup(id string) (Check, bool) {
	c, ok := registry[id]

	return c, ok
}
