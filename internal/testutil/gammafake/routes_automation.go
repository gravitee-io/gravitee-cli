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

package gammafake

import (
	"io"
	"net/http"
	"path"
	"regexp"
)

// Automation API routes. Reads answer with the recorded 4.14.3 errors
// (hrid.notFound, kind.notFound, the collection GET); a PUT echoes its
// body as the state with empty findings.
func init() {
	register("automation", func(s *Server) {
		const auto = "/automation/organizations/{org}/environments/{env}"

		s.Handle(http.MethodGet, auto+"/apis", Fixture("auto.collection-get-400"))
		s.Handle(http.MethodGet, auto+"/apis/{hrid}", apiByUUID(Fixture("auto.apis.hrid-notfound")))
		s.Handle(http.MethodGet, auto+"/applications/{hrid}", Fixture("auto.apis.hrid-notfound"))
		s.Handle(http.MethodGet, auto+"/apis/{api}/subscriptions/{hrid}", Fixture("auto.apis.hrid-notfound"))
		s.Handle(http.MethodGet, auto+"/aim/mcp-proxies/{hrid}", Fixture("auto.mcp-proxy.hrid-notfound"))
		s.Handle(http.MethodGet, auto+"/authz/policies/{hrid}", Fixture("auto.authz-policy.hrid-notfound"))
		s.Handle(http.MethodGet, auto+"/aim/workflow-tools/{hrid}", Fixture("auto.workflow-tool.kind-notfound"))
		s.Handle(http.MethodGet, auto+"/aim/llm-proxies/{hrid}", Fixture("auto.llm-proxy.kind-notfound"))

		for _, coll := range []string{"/apis", "/applications", "/apis/{api}/subscriptions", "/aim/mcp-proxies", "/authz/policies"} {
			s.Handle(http.MethodPut, auto+coll, echoState)
		}
	})
}

// echoState answers an upsert with its own body plus empty findings.
func echoState(r *http.Request) Response {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if len(body) < 2 || body[0] != '{' {
		return Response{Status: http.StatusBadRequest, Body: []byte(`{"httpStatus":400,"message":"invalid body","details":[]}`)}
	}

	state := append(append([]byte(nil), body[:len(body)-1]...), []byte(`,"errors":{"severe":[],"warning":[]}}`)...)
	if string(body) == "{}" {
		state = []byte(`{"errors":{"severe":[],"warning":[]}}`)
	}

	return Response{Status: http.StatusOK, Body: state}
}

var uuidSeg = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// FakePlanID is the plan of every API apiByUUID answers.
const FakePlanID = "0d2f3c4b-5a69-4788-97a6-b5c4d3e2f100"

// apiByUUID answers a read of a console API by its UUID
// (hridContainsUUID=true) with a v4 API of that id and one API_KEY plan
// (not recorded: the shape of the 4.14 state); any other read is notFound.
func apiByUUID(notFound Handler) Handler {
	return func(r *http.Request) Response {
		id := path.Base(r.URL.Path)
		if r.URL.Query().Get("hridContainsUUID") != "true" || !uuidSeg.MatchString(id) {
			return notFound(r)
		}

		return Response{Status: http.StatusOK, Body: []byte(`{"id":"` + id + `","hrid":null,"name":"fake-api-` + id[:8] +
			`","type":"PROXY","definitionVersion":"V4","version":"1.0","state":"STOPPED","lifecycleState":"CREATED",` +
			`"listeners":[{"type":"HTTP","paths":[{"path":"/fake-` + id[:8] + `"}],"entrypoints":[{"type":"http-proxy"}]}],` +
			`"endpointGroups":[{"name":"default","type":"http-proxy","endpoints":[{"name":"default","type":"http-proxy",` +
			`"configuration":{"target":"https://upstream.example.com"}}]}],` +
			`"plans":[{"id":"` + FakePlanID + `","name":"Fake Keys","security":{"type":"API_KEY"},"mode":"STANDARD"}]}`)}
	}
}
