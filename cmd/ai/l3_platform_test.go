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

// L3 canary cases of the platform group (wp1-discovery).
func init() {
	const plat = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/platform/am`

	l3Cases["ai platform am get"] = l3Case{routes: map[string]string{
		plat + `/am-config$`: `{"baseUrl":"{{userinfo-url}}","hasAccessToken":true,"accessToken":"{{secret}}","defaultDomainHrid":"{{jwt}}"}`,
	}}
	l3Cases["ai platform am env list"] = l3Case{routes: map[string]string{
		plat + `/environments$`: `[{"id":"e1","name":"{{bearer}}","token":"{{secret}}"}]`,
	}}
	l3Cases["ai platform am domain list"] = l3Case{args: []string{"--am-env", "e1"}, routes: map[string]string{
		plat + `/environments/e1/domains$`: `[{"id":"d1","hrid":"{{sk}}","name":"n","clientSecret":"{{secret}}"}]`,
	}}
	l3Cases["ai platform am domain get"] = l3Case{args: []string{"--am-env", "e1", "d1"}, routes: map[string]string{
		plat + `/environments/e1/domains/d1$`: `{"id":"d1","hrid":"{{ghp}}","name":"n","secret":"{{secret}}"}`,
	}}
	l3Cases["ai platform am domain entrypoints"] = l3Case{args: []string{"--am-env", "e1", "d1"}, routes: map[string]string{
		plat + `/environments/e1/domains/d1/entrypoints$`: `[{"id":"x","name":"n","url":"{{query-key-url}}","defaultEntrypoint":true,"apiKey":"{{secret}}"}]`,
	}}
}
