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

// L3 canary cases of the edge group (wp1-discovery, 07 §3.2 item 8).
func init() {
	const edge = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/edge`

	l3Cases["ai edge config get"] = l3Case{routes: map[string]string{
		edge + `/configuration$`: `{"gatewayUrl":"{{userinfo-url}}","reactorUrl":"https://r.example.com","proxy":{"apps":[{"name":"a","routes":[{"path":"/p","apiId":"x","token":"{{secret}}"}]}]},"shadowAi":{"domains":[],"clientSecret":"{{secret}}"}}`,
	}}
	l3Cases["ai edge config validate"] = l3Case{routes: map[string]string{
		edge + `/configuration/validation$`: `{"apps":[{"name":"{{bearer}}","routes":[{"path":"/p","apiId":"x","status":"MET","outcomes":[{"id":"c1","label":"{{jwt}}","severity":"WARNING","status":"MET","apiKey":"{{secret}}"}]}]}]}`,
	}}
	l3Cases["ai edge daemon get"] = l3Case{routes: map[string]string{
		edge + `/daemon$`: `{"version":"{{sk}}","environmentId":"DEFAULT","password":"{{secret}}"}`,
	}}
	l3Cases["ai edge daemon-auth get"] = l3Case{routes: map[string]string{
		edge + `/daemon-authentication$`: `{"configured":true,"certificates":[{"id":"c1","pem":"{{pem}}","privateKey":"{{secret}}"}],"methods":{"mtls":true,"keyless":false}}`,
	}}
	l3Cases["ai edge daemon-auth cert inspect"] = l3Case{routes: map[string]string{}}
	l3Cases["ai edge agent-template list"] = l3Case{routes: map[string]string{
		edge + `/agents$`: `[{"id":"t1","name":"{{ghp}}","configurable":true,"defaults":{"routes":[{"path":"/v1","token":"{{secret}}"}]}}]`,
	}}
	l3Cases["ai edge api list"] = l3Case{routes: map[string]string{
		edge + `/apis(\?.*)?$`: `{"items":[{"id":"a1","name":"{{aws}}","plans":[{"id":"p1","apiKey":"{{secret}}"}]}],"matchingApis":1,"truncated":false}`,
	}}
	l3Cases["ai edge api get"] = l3Case{args: []string{"a1"}, routes: map[string]string{
		edge + `/apis/a1$`: `[{"id":"a1","name":"{{query-key-url}}","plans":[{"id":"p1","clientSecret":"{{secret}}"}]}]`,
	}}
	l3Cases["ai edge api subscriptions"] = l3Case{args: []string{"a1", "p1"}, routes: map[string]string{
		edge + `/apis/a1$`:                        `[{"id":"a1","name":"{{ghp}}","plans":[{"id":"p1","apiKey":"{{secret}}"}]}]`,
		edge + `/apis/a1/plans/p1/subscriptions$`: `[{"subscriptionId":"s1","applicationId":"app1","applicationName":"{{bearer}}","apiKey":"{{secret}}","key":"{{sk}}","application":{"name":"{{bearer}}"}}]`,
	}}
	l3Cases["ai edge platform-urls"] = l3Case{routes: map[string]string{
		edge + `/platform-urls$`: `{"console":"{{userinfo-url}}","token":"{{secret}}"}`,
	}}
}
