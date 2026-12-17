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

// L3 canary cases of the identity group (wp1-discovery).
func init() {
	const idps = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/agent-identity-providers`

	const dom = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/identity/environments/e1/domains/d1`

	am := []string{"--am-env", "e1", "--domain", "d1"}

	l3Cases["ai identity provider list"] = l3Case{routes: map[string]string{
		idps + `(\?.*)?$`: `{"data":[{"id":"i1","name":"{{bearer}}","issuerUrl":"{{userinfo-url}}","clientSecret":"{{secret}}"}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`,
	}}
	l3Cases["ai identity provider get"] = l3Case{args: []string{"i1"}, routes: map[string]string{
		idps + `/i1$`: `{"id":"i1","name":"{{jwt}}","issuerUrl":"{{query-key-url}}","token":"{{secret}}"}`,
	}}
	l3Cases["ai identity provider am-status"] = l3Case{routes: map[string]string{
		idps + `/access-management$`: `{"connected":true,"issuerUrl":"{{userinfo-url}}","accessToken":"{{secret}}"}`,
	}}
	l3Cases["ai identity am-agent list"] = l3Case{args: am, routes: map[string]string{
		dom + `/agents(\?.*)?$`: `{"items":[{"id":"g1","name":"{{sk}}","clientSecret":"{{secret}}"}],"page":0,"perPage":10,"total":1}`,
	}}
	l3Cases["ai identity am-agent get"] = l3Case{args: append([]string{"g1"}, am...), routes: map[string]string{
		dom + `/agents/g1$`: `{"id":"g1","name":"{{ghp}}","clientId":"c","clientSecret":"{{secret}}","settings":{"oauth":{"clientSecret":"{{secret}}"}}}`,
	}}
	l3Cases["ai identity trust-domain list"] = l3Case{args: am, routes: map[string]string{
		dom + `/trust-domains$`: `[{"id":"t1","name":"{{aws}}","jwksUrl":"{{query-key-url}}","privateKey":"{{secret}}"}]`,
	}}
	l3Cases["ai identity idp list"] = l3Case{args: am, routes: map[string]string{
		dom + `/identity-providers$`: `[{"id":"p1","name":"{{bearer}}","type":"oidc","clientSecret":"{{secret}}"}]`,
	}}
	l3Cases["ai identity cimd status"] = l3Case{args: am, routes: map[string]string{
		dom + `/cimd-status$`: `{"enabled":true,"token":"{{secret}}","note":"{{jwt}}"}`,
	}}
}
