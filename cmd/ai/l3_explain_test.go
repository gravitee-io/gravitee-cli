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

// L3 canary case of `ai explain`: the connection log puts the corpus
// shapes in every field the result prints and under the header, body,
// entrypoint and approval fields it must leave out; the decision search and
// its re-read are the observe canary documents.
const explainLog = `{"data": [{
	"requestId": "r1", "transactionId": "t1", "apiId": "a1", "status": 403,
	"apiName": "{{bearer}}", "apiType": "{{jwt}}", "method": "{{sk}}", "gateway": "{{ghp}}",
	"timestamp": "{{aws}}", "errorKey": "{{bearer}}", "errorComponentName": "{{jwt}}", "errorComponentType": "{{sk}}",
	"mcpMethod": "{{query-key-url}}", "endpoint": "{{userinfo-url}}",
	"plan": {"id": "{{jwt}}", "name": "{{bearer}}"}, "application": {"id": "{{aws}}", "name": "{{ghp}}"},
	"warnings": [{"key": "{{sk}}", "componentType": "{{jwt}}", "componentName": "{{bearer}}", "message": "{{secret}}"}],
	"message": "{{secret}}", "uri": "{{query-key-url}}",
	"request": {"headers": {"Authorization": ["{{secret}}"]}, "body": "{{pem}}"},
	"response": {"body": "{{secret}}"}, "entrypointRequest": {"headers": {"X-Api-Key": ["{{secret}}"]}},
	"additionalMetrics": {"keyword_human-approval_arguments": "{{secret}}"}
}], "pagination": {"page": 1, "perPage": 10, "totalCount": 1}}`

func init() {
	l3Cases["ai explain"] = l3Case{routes: map[string]string{
		`^/management/v2/organizations/[^/]+/environments/[^/]+/logs/search$`: explainLog,
		gammaRE("observability/logs/search"):                                  observeList(),
		gammaRE("observability/logs/decisions/[^/?]+"):                        observeObj,
	}, args: []string{"t1", "--wait", "0s"}}
}
