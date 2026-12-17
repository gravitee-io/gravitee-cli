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

import "net/http"

// plugin routes (owner: wp1-discovery): a synthetic plugin per kind, with
// the 4.14.3 shapes (spikes.md WP1-C9): a documentation page is text/plain;
// key-less has no schema and mtls no page (204 No Content); an id the
// catalogue does not hold is 404 {http_status,message}; agent-provider
// documentation and a single proxy-resource have no route.
func init() {
	register("plugin", func(s *Server) {
		const (
			org     = "/gamma/organizations/{org}/plugins"
			aim     = "/gamma/organizations/{org}/environments/{env}/modules/aim/resources/plugins"
			unknown = "dr-unknown-plugin"
		)

		page := func(text string) Handler {
			return func(*http.Request) Response {
				return Response{Status: http.StatusOK, Body: []byte(text), Header: http.Header{"Content-Type": {"text/plain"}}}
			}
		}

		notFound := w1Status(http.StatusNotFound, `{"http_status":404,"message":"Plugin '`+unknown+`' not found"}`)

		for _, seg := range []string{"policies", "resources", "agent-providers"} {
			s.Handle(http.MethodGet, org+"/"+seg, JSON(`[{"id":"rate-limit","name":"Rate limit","category":"others","version":"1.0.0","deployed":true}]`))
			s.Handle(http.MethodGet, org+"/"+seg+"/{id}", JSON(`{"id":"rate-limit","name":"Rate limit","deployed":true}`))
			s.Handle(http.MethodGet, org+"/"+seg+"/{id}/schema", JSON(`{"type":"object","properties":{}}`))
			s.Handle(http.MethodGet, org+"/"+seg+"/"+unknown, notFound)
			s.Handle(http.MethodGet, org+"/"+seg+"/"+unknown+"/schema", notFound)
		}

		for _, seg := range []string{"policies", "resources"} {
			s.Handle(http.MethodGet, org+"/"+seg+"/{id}/documentation", page("# Rate limit\n"))
			s.Handle(http.MethodGet, org+"/"+seg+"/"+unknown+"/documentation", notFound)
		}

		s.Handle(http.MethodGet, org+"/policies/key-less/schema", w1Status(http.StatusNoContent, ""))
		s.Handle(http.MethodGet, org+"/policies/mtls/documentation", w1Status(http.StatusNoContent, ""))
		s.Handle(http.MethodGet, aim, JSON(`[{"id":"cache","name":"Cache","category":"cache","deployed":true}]`))
		s.Handle(http.MethodGet, aim+"/{id}/schema", JSON(`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","oneOf":[]}`))
		s.Handle(http.MethodGet, aim+"/"+unknown+"/schema", w1Status(http.StatusNotFound,
			`{"http_status":404,"message":"Resource [`+unknown+`] cannot be found.","technicalCode":"resource.notFound","parameters":{"resource":"`+unknown+`"}}`))
	})
}
