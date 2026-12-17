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

package api

// declarativeHelp is the cross-link from the imperative create, import and
// update commands to the declarative path (gctl ai apply|diff|export), with
// a minimal PROXY manifest. The e2e test D15.H1 runs this manifest through
// the server dry run, so keep it valid.
const declarativeHelp = `Declarative alternative (CI, promotion between environments): 'gctl ai apply'
creates or updates an ApiV4Definition manifest of any V4 type, PROXY included,
matched by its hrid. It prints a plan, runs the server dry run first, and a
re-run with no change makes no write. 'gctl ai diff' shows what apply would
change; 'gctl ai export ApiV4Definition <hrid>' writes the manifest of an API
that apply manages. Objects made by apply are managed by Automation (read-only
in the console), and apply never adopts an API made with 'gctl apim api create'
or 'import'. Secrets come from valueFrom.env or valueFrom.file, never inline.

Minimal PROXY manifest (weather.yaml):

  apiVersion: gravitee.io/v1alpha1
  kind: ApiV4Definition
  metadata: {name: weather}
  spec:
    hrid: weather
    name: weather
    version: "1.0"
    type: PROXY
    lifecycleState: UNPUBLISHED
    listeners: [{type: HTTP, paths: [{path: /weather/}], entrypoints: [{type: http-proxy}]}]
    endpointGroups:
      - name: default-group
        type: http-proxy
        endpoints: [{name: default, type: http-proxy, configuration: {target: https://api.example.com}}]
    plans: [{hrid: weather-plan, name: weather-plan, mode: STANDARD, status: PUBLISHED, security: {type: API_KEY}}]

  gctl ai diff -f weather.yaml
  gctl ai apply -f weather.yaml --dry-run -o json
  gctl ai apply -f weather.yaml    # a dangerous plan asks for --confirm <token>`

// flowConditionHelp is the Expression Language condition guide of the
// commands that write flows: a condition that does not
// evaluate to true skips its step silently.
const flowConditionHelp = `

Flow and step conditions (Expression Language). A condition is one EL template:
the whole value starts with {# and ends with }, and the step runs only when it
evaluates to true. Worked examples (a JWT plan with extractClaims: true puts the
claims in context.attributes['jwt.claims']):

  Issuer pin:
    {#context.attributes['jwt.claims'] == null || #context.attributes['jwt.claims']['iss'] != 'https://am.example.com/my-domain/oidc'}
  Audience:
    {#context.attributes['jwt.claims'] == null || !(#context.attributes['jwt.claims']['aud'].toString().contains('my-client-id'))}
  A scope for every method but GET:
    {#request.method.toString() != 'GET' && (#context.attributes['jwt.claims']['scope'] matches '(^|.* )orders:write( .*|$)') == false}
  A header value (headers are lists):
    {#request.headers['X-Tenant'] != null && #request.headers['X-Tenant'][0] == 'acme'}

Put each one on a step that rejects the call (401 or 403) and test every deny
path. Warning: a condition that does not evaluate to true, including one the
gateway cannot parse or evaluate, skips its step without any error, so a broken
deny rule lets the traffic through; only the gateway log shows the EL error.
Seen on APIM 4.14: text before {# is not EL ({!(...)} or a leading space is a
plain string), and #request.method.name() fails (use toString()).`
