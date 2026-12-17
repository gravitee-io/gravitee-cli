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

// L3 canary cases of the credential group (wp1-discovery). A reference
// under secretReferences is masked whole by the credential service.
func init() {
	const creds = `^/gamma/organizations/[^/]+/environments/[^/]+/credentials`

	l3Cases["ai credential list"] = l3Case{routes: map[string]string{
		creds + `(\?.*)?$`: `{"data":[{"id":"c1","name":"{{bearer}}","strategy":"API_KEY","configuration":{"headerName":"X-Api-Key"},"secretReferences":{"value":{"reference":"{{secret}}","managed":true}},"values":{"value":"{{secret}}"},"apiKey":"{{secret}}"}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`,
	}}
	l3Cases["ai credential get"] = l3Case{args: []string{"c1"}, routes: map[string]string{
		creds + `/c1$`: `{"id":"c1","name":"{{sk}}","strategy":"API_KEY","secretReferences":{"value":{"reference":"{{secret}}","managed":true}},"password":"{{secret}}"}`,
	}}
	l3Cases["ai credential consumers"] = l3Case{args: []string{"c1"}, routes: map[string]string{
		creds + `/c1/consumers$`: `{"data":[{"id":"a1","name":"{{ghp}}","token":"{{secret}}"}]}`,
	}}
}
