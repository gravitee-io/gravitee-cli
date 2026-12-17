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

// L3 canary cases for `ai deployable` (wp11-platform).

const l3Dep = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/deployable/a1`

const l3General = `{"id": "a1", "name": "{{jwt}}", "description": "{{bearer}}", "labels": ["{{sk}}"], "deploymentState": "{{ghp}}",
	"primaryOwner": {"id": "u0", "displayName": "{{aws}}", "email": "{{pem}}"}, "groups": ["{{query-key-url}}"],
	"started": true, "apiKey": "{{secret}}"}`

func init() {
	l3Cases["ai deployable get"] = l3Case{args: []string{"a1"}, routes: map[string]string{l3Dep + `/general$`: l3General}}
	l3Cases["ai deployable audit"] = l3Case{args: []string{"a1"}, routes: map[string]string{
		l3Dep + `/audit\?.*$`: `{"data": [{"id": "e1", "event": "{{jwt}}", "actor": {"displayName": "{{bearer}}"},
			"target": {"name": "{{sk}}"}, "patch": "{\"upstreamAuth\":{\"token\":\"{{secret}}\"},\"url\":\"{{userinfo-url}}\"}",
			"properties": {"API_KEY": "{{ghp}}"}}], "page": 1, "perPage": 10, "totalCount": 1, "pageCount": 1}`,
	}}
	l3Cases["ai deployable lineage"] = l3Case{args: []string{"a1"}, routes: map[string]string{
		l3Dep + `/lineage\?.*$`: `{"nodes": [{"id": "n", "label": "{{jwt}}", "clientSecret": "{{secret}}"}], "edges": [{"from": "{{bearer}}"}]}`,
	}}
	l3Cases["ai deployable roles"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/deployable/api-roles$`: `["{{jwt}}", "{{bearer}}", "{{sk}}"]`,
	}}
	l3Cases["ai deployable groups"] = l3Case{routes: map[string]string{
		`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/deployable/groups$`: `[{"id": "g1", "name": "{{jwt}}", "token": "{{secret}}"}]`,
	}}
	l3Cases["ai deployable group members"] = l3Case{args: []string{"a1"}, routes: map[string]string{
		l3Dep + `/groups/members$`: `[{"id": "u1", "displayName": "{{jwt}}", "email": "{{bearer}}", "password": "{{secret}}"}]`,
	}}
	l3Cases["ai deployable member list"] = l3Case{args: []string{"a1"}, routes: map[string]string{
		l3Dep + `/members$`: `{"members": [{"id": "u1", "displayName": "{{jwt}}", "roleName": "{{bearer}}", "secret": "{{secret}}"}]}`,
	}}
	l3Cases["ai deployable metadata list"] = l3Case{args: []string{"a1"}, routes: map[string]string{
		l3Dep + `/metadata\?.*$`: `{"data": [{"key": "k", "name": "{{jwt}}", "value": "{{bearer}}", "format": "STRING",
			"apiKey": "{{secret}}"}], "page": 1, "perPage": 10, "totalCount": 1, "pageCount": 1}`,
	}}
	alert := `{"id": "al1", "name": "{{jwt}}", "severity": "{{bearer}}", "source": "{{sk}}", "type": "{{ghp}}",
		"notifications": [{"type": "webhook", "configuration": "{\"url\":\"{{userinfo-url}}\",\"token\":\"x\"}", "token": "{{secret}}"}]}`
	l3Cases["ai deployable alert list"] = l3Case{args: []string{"a1"}, routes: map[string]string{l3Dep + `/alerts$`: `[` + alert + `]`}}
	l3Cases["ai deployable alert get"] = l3Case{args: []string{"a1", "al1"}, routes: map[string]string{l3Dep + `/alerts/al1$`: alert}}
	l3Cases["ai deployable alert events"] = l3Case{args: []string{"a1", "al1"}, routes: map[string]string{
		l3Dep + `/alerts/al1/events\?.*$`: `{"data": [{"createdAt": "{{jwt}}", "message": "{{bearer}}", "secret": "{{secret}}"}],
			"page": 1, "perPage": 10, "totalCount": 1, "pageCount": 1}`,
	}}
	l3Cases["ai deployable alert info"] = l3Case{args: []string{"a1", "--status"}, routes: map[string]string{
		l3Dep + `/alerts/status$`: `{"alertEngineLicensed": true, "enabled": "{{jwt}}", "availablePlugins": ["{{bearer}}"], "apiKey": "{{secret}}"}`,
	}}
}
