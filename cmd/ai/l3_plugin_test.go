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

package ai

// L3 canary cases of the plugin group (wp1-discovery).
func init() {
	const plugins = `^/gamma/organizations/[^/]+/plugins/policies`

	l3Cases["ai plugin list"] = l3Case{routes: map[string]string{
		plugins + `$`: `[{"id":"p1","name":"{{bearer}}","category":"security","deployed":true,"token":"{{secret}}"}]`,
	}}
	l3Cases["ai plugin get"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		plugins + `/p1$`: `{"id":"p1","name":"{{jwt}}","password":"{{secret}}"}`,
	}}
	l3Cases["ai plugin schema"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		plugins + `/p1/schema$`: `{"type":"object","properties":{"apiKey":{"default":"{{secret}}"}},"description":"{{sk}}"}`,
	}}
	l3Cases["ai plugin docs"] = l3Case{args: []string{"p1"}, routes: map[string]string{
		plugins + `/p1/documentation$`: "# Rate limit\nCall it with {{bearer}} or {{jwt}} and {{aws}}.\n",
	}}
}
