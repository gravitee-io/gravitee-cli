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
)

// Automation API routes (owner: wp6-declarative). Reads answer with the
// recorded 4.14.3 errors (hrid.notFound, kind.notFound, the collection
// GET); a PUT echoes its body as the state with empty findings (spike S3).
func init() {
	register("automation", func(s *Server) {
		const auto = "/automation/organizations/{org}/environments/{env}"

		s.Handle(http.MethodGet, auto+"/apis", Fixture("auto.collection-get-400"))
		s.Handle(http.MethodGet, auto+"/apis/{hrid}", Fixture("auto.apis.hrid-notfound"))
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
