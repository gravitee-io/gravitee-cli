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

// L3 canary cases of the portal leaves (owner: wp6-declarative).
func init() {
	const v2 = `^/management/v2/organizations/[^/]+/environments/[^/]+`

	const portal = `{"id": "0f0f0f0f-0000-4000-8000-000000000001", "name": "{{bearer}}", "default": true,
		"url": "{{userinfo-url}}", "logoUrl": "{{query-key-url}}", "publishedApisCount": 1, "token": "{{secret}}"}`

	const form = `{"id": "550e8400-e29b-41d4-a716-446655440000", "name": "{{jwt}}", "enabled": false,
		"gmdContent": "<gmd-input name=\"k\" value=\"{{bearer}}\"/> {{sk}}", "apiIds": [], "clientSecret": "{{secret}}"}`

	const portalID = "0f0f0f0f-0000-4000-8000-000000000001"

	const formID = "550e8400-e29b-41d4-a716-446655440000"

	l3Cases["ai portal list"] = l3Case{routes: map[string]string{
		v2 + `/portals(\?.*)?$`: `{"data": [` + portal + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 1, "pageCount": 1}}`,
	}}
	l3Cases["ai portal get"] = l3Case{args: []string{portalID}, routes: map[string]string{v2 + `/portals/[^/]+$`: portal}}
	l3Cases["ai portal nav list"] = l3Case{args: []string{portalID}, routes: map[string]string{
		v2 + `/portals/[^/]+/navigation-items$`: `{"items": [
			{"id": "0f0f0f0f-0000-4000-8000-000000000002", "type": "LINK", "title": "{{bearer}}", "url": "{{userinfo-url}}",
			 "area": "TOP_NAVBAR", "published": true, "visibility": "PUBLIC", "apiKey": "{{secret}}"},
			{"id": "{{ghp}}", "type": "PAGE", "title": "{{aws}}", "parentId": "{{pem}}"}]}`,
	}}
	l3Cases["ai portal category list"] = l3Case{routes: map[string]string{
		v2 + `/portal-categories$`: `[{"id": "00f8c9e7-78fc-4907-b8c9-e778fc790750", "title": "{{jwt}}", "visible": true, "secret": "{{secret}}"}]`,
	}}
	l3Cases["ai portal subscription-form list"] = l3Case{routes: map[string]string{v2 + `/subscription-forms$`: `[` + form + `]`}}
	l3Cases["ai portal subscription-form get"] = l3Case{args: []string{formID}, routes: map[string]string{
		v2 + `/subscription-forms/[^/_]+$`: form,
	}}
	l3Cases["ai portal subscription-form template"] = l3Case{routes: map[string]string{
		v2 + `/subscription-forms/_template$`: `{"gmdContent": "{{bearer}} {{userinfo-url}}", "password": "{{secret}}"}`,
	}}
}
