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

// L3 canary cases of the groups. The helpers are shared by
// l3_approval_test.go and l3_esm_test.go.

// observeObj puts value-pattern canaries in the fields the leaves print and
// plain canaries under secret keys, header maps and payload text.
const observeObj = `{
	"id": "{{jwt}}", "name": "{{bearer}}", "title": "{{userinfo-url}}", "apiName": "{{query-key-url}}",
	"status": "{{sk}}", "label": "{{ghp}}", "value": "{{jwt}}", "key": "{{bearer}}", "uri": "{{query-key-url}}",
	"requestId": "{{aws}}", "traceId": "{{sk}}", "toolName": "{{bearer}}", "displayName": "{{jwt}}",
	"token": "{{secret}}", "password": "{{secret}}", "clientSecret": "{{secret}}",
	"headers": {"Authorization": "{{secret}}", "X-Api-Key": "{{secret}}"},
	"request": {"headers": {"Authorization": ["{{bearer}}"], "Cookie": ["{{secret}}"]}, "body": "{{pem}}"},
	"response": {"body": "payload {{jwt}} and {{userinfo-url}}"},
	"authz": {"decision": "{{ghp}}", "subjectId": "{{aws}}", "eventId": "{{jwt}}", "resourceId": "{{bearer}}"},
	"additionalMetrics": {"json_authz_request": "{\"context\":{\"token\":\"{{jwt}}\"},\"auth\":\"{{bearer}}\"}"},
	"caller": {"applicationName": "{{bearer}}", "subject": "{{jwt}}"},
	"rule": {"name": "{{sk}}"},
	"security": {"protocol": "SASL_SSL", "sasl": {"mechanism": {"type": "PLAIN", "username": "{{bearer}}", "password": "{{secret}}"}}},
	"target": {"type": "{{sk}}", "bootstrapServers": "{{userinfo-url}}"}
}`

func observeList() string {
	return `{"data": [` + observeObj + `,` + observeObj + `], "pagination": {"page": 1, "perPage": 10, "totalCount": 2}}`
}

func observeArray() string {
	return `[` + observeObj + `,` + observeObj + `]`
}

func observeMetrics() string {
	return `{"metrics": [{"name": "{{bearer}}", "metric": "{{jwt}}", "unit": "{{sk}}", "token": "{{secret}}",
		"measures": [{"name": "{{ghp}}", "value": 1}], "buckets": [{"key": "{{jwt}}", "name": "{{aws}}", "measures": []}]}]}`
}

// gammaRE matches one {GAMMA}/<suffix> path with an optional query.
func gammaRE(suffix string) string {
	return `^/gamma/organizations/[^/]+/environments/[^/]+/` + suffix + `(\?.*)?$`
}

// observeBodyFile writes a small body file the -f read leaves can use.
func observeBodyFile(name, body string) string {
	path := filepath.Join(os.TempDir(), "gctl-l3-"+name+"-"+strconv.Itoa(os.Getpid())+".json")
	_ = os.WriteFile(path, []byte(body), 0o600)

	return path
}

func init() {
	obs := func(s string) string { return gammaRE("observability/" + s) }
	api := []string{"--api", "a1"}

	cases := map[string]l3Case{
		"ai observe capabilities":         {routes: map[string]string{obs("capabilities"): observeObj}},
		"ai observe logs":                 {routes: map[string]string{obs("logs/search"): observeList()}, args: api},
		"ai observe decisions":            {routes: map[string]string{obs("logs/search"): observeList()}, args: api},
		"ai observe decision":             {routes: map[string]string{obs("logs/decisions/[^/?]+"): observeObj}, args: append([]string{"ev1"}, api...)},
		"ai observe log get":              {routes: map[string]string{obs("logs/[^/?]+"): observeObj}, args: append([]string{"r1"}, api...)},
		"ai observe log messages":         {routes: map[string]string{obs("logs/[^/?]+/messages"): observeList()}, args: append([]string{"r1"}, api...)},
		"ai observe trace search":         {routes: map[string]string{obs("traces/search"): observeList()}, args: api},
		"ai observe trace get":            {routes: map[string]string{obs("traces/[^/?]+"): observeObj}, args: append([]string{"t1"}, api...)},
		"ai observe trace filters":        {routes: map[string]string{obs("traces/filters/definition"): observeList()}},
		"ai observe analytics definition": {routes: map[string]string{obs("analytics/definition"): observeObj}, args: []string{"--api-type", "LLM"}},
		"ai observe analytics query":      {routes: map[string]string{obs("analytics/measures"): observeMetrics()}, args: []string{"--metric", "HTTP_REQUESTS"}},
		"ai observe tokens": {routes: map[string]string{
			`^/management/v2/organizations/[^/]+/environments/[^/]+/analytics/(measures|facets)$`: observeMetrics(),
			// each --api is read first (an LLM proxy whose definition carries secrets).
			`^/management/v2/organizations/[^/]+/environments/[^/]+/apis/a1$`: `{"id": "a1", "type": "LLM_PROXY",
				"name": "{{bearer}}", "endpointGroups": [{"sharedConfiguration": {"apiKey": "{{secret}}", "url": "{{userinfo-url}}"}}]}`,
		}, args: []string{"--api", "a1", "--by", "model"}},
		"ai observe filter list":    {routes: map[string]string{obs("filters/definition"): observeList()}},
		"ai observe filter values":  {routes: map[string]string{obs("filters/[^/?]+/values"): observeList()}, args: []string{"API"}},
		"ai observe filter resolve": {routes: map[string]string{obs("filters/resolve"): observeObj}, args: []string{"-f", observeBodyFile("resolve", `{"entries":[{"filterName":"API","ids":["a1"]}]}`)}},
		"ai observe dashboard list": {routes: map[string]string{obs("dashboards"): observeList()}},
		"ai observe dashboard get":  {routes: map[string]string{obs("dashboards/[^/?]+"): observeObj}, args: []string{"d1"}},
		"ai observe metric list":    {routes: map[string]string{obs("metric-definitions"): observeList()}},
		"ai observe metric get":     {routes: map[string]string{obs("metric-definitions/record"): observeObj}, args: []string{"custom.actor"}},
	}

	for path, c := range cases {
		l3Cases[path] = c
	}
}
