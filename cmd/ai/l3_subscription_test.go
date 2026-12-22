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

import (
	"os"
	"path/filepath"
	"strconv"
)

// L3 canary cases for `ai subscription`. The AIM detail carries the
// plaintext API key under apiKeys[].key, which the generic deny-list
// does not mask: the area code must.

const l3SubDetail = `{"id": "s1", "status": "{{jwt}}", "applicationName": "{{bearer}}", "applicationOwnerName": "{{sk}}",
	"subscribedByName": "{{ghp}}", "planId": "{{aws}}", "clientId": "{{jwt}}",
	"apiKeys": [{"id": "k1", "key": "{{secret}}", "createdAt": "{{pem}}"}, {"id": "k2", "key": "{{secret}}"}],
	"metadata": {"token": "{{secret}}", "url": "{{userinfo-url}}", "q": "{{query-key-url}}"}}`

func init() {
	v2 := `^/management/v2/organizations/[^/]+/environments/[^/]+/apis/a1$`
	subs := `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/mcp-proxies/a1/subscriptions`

	l3Cases["ai subscription list"] = l3Case{args: []string{"--api", "a1"}, routes: map[string]string{
		v2:             l3V2APIMCP,
		subs + `\?.*$`: `{"content": [` + l3SubDetail + `], "totalElements": 1, "pageElements": 1, "pageNumber": 0}`,
	}}
	l3Cases["ai subscription get"] = l3Case{args: []string{"--api", "a1", "s1"}, routes: map[string]string{
		v2:            l3V2APIMCP,
		subs + `/s1$`: l3SubDetail,
		`^/management/v2/environments/[^/]+/apis/[^/]+/subscriptions/s1$`: `{"id":"s1","metadata":{"api_key":"{{secret}}",` +
			`"authorization":"{{bearer}}","team":"payments"}}`,
	}}
	// export writes the CSV (third-party text) to a new file; the streams
	// carry only the path and the byte count.
	export := filepath.Join(os.TempDir(), "gctl-l3-subscription-export-"+strconv.Itoa(os.Getpid())+".csv")
	l3Cases["ai subscription export"] = l3Case{args: []string{"--api", "a1", "-f", export, "--force"}, routes: map[string]string{
		v2:                 l3V2APIMCP,
		subs + `/_export$`: "Plan;Application;Creation date;Process date;Start date;End date date;Status\n{{secret}};{{bearer}};{{jwt}};{{pem}};{{sk}};{{ghp}};ACCEPTED\n",
	}}
}
