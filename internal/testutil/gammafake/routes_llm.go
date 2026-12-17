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

// llm routes (owner: wp4-llm): LLM proxies and AIM providers/models,
// serving the recorded 4.14.3 fixtures; writes answer the shapes spikes
// SB-LLM-1..5 recorded (design/spikes.md), with synthetic ids.
const (
	aimBase      = "/gamma/organizations/{org}/environments/{env}/modules/aim"
	fakeLLMID    = "b7639b7f-2ce1-5bed-a472-3d83ff59ccd6"
	fakeProvider = "a0ab5bf4-3feb-5efb-a13e-3ff5933839c4"
)

func init() {
	register("llm", func(s *Server) {
		lp := aimBase + "/llm-proxies"

		s.Handle(http.MethodGet, lp, ByQuery("page", map[string]string{"0": "aim.llm-proxies.page0", "1": "aim.llm-proxies.page1"},
			"aim.llm-proxies.past-end-400"))
		s.Handle(http.MethodGet, lp+"/{id}", Fixture("aim.llm-proxy"))

		for _, sec := range []string{"endpoint-groups", "entrypoints", "flows", "guardrails", "plans"} {
			s.Handle(http.MethodGet, lp+"/{id}/"+sec, Fixture("aim.llm-proxy."+sec))
		}

		s.Handle(http.MethodGet, lp+"/_schema", JSON(`{"provider":{"required":["provider","target","authentication","models"],`+
			`"properties":{"provider":{"enum":["OPEN_AI","OPEN_AI_COMPATIBLE","GEMINI","ANTHROPIC","BEDROCK","VERTEX_AI"]}}},"entrypoint":{},"sharedConfiguration":{}}`))
		s.Handle(http.MethodGet, lp+"/catalog-schema", JSON(`{"provider":{},"modelOverride":{}}`))
		s.Handle(http.MethodGet, lp+"/{id}/_export", JSON(`{"api":{"name":"str-82a353","listeners":[]},"plans":[],"gamma":{"entityId":"str-556eb4","providers":[]},"export":{"source":"gamma"}}`))
		s.Handle(http.MethodPost, lp+"/_verify/paths", JSON(`{"ok":true}`))
		s.Handle(http.MethodPost, lp+"/_verify/entity-id", JSON(`{"available":true,"entityId":"llm-proxy.str-82a353"}`))
		s.Handle(http.MethodPost, lp, created(`{"id":"`+fakeLLMID+`"}`))
		s.Handle(http.MethodPost, lp+"/_import/definition", created(`{"id":"`+fakeLLMID+`"}`))
		s.Handle(http.MethodPut, lp+"/{id}/_import/definition", JSON(`{"id":"`+fakeLLMID+`"}`))
		s.Handle(http.MethodPost, lp+"/{id}/_duplicate", created(`{"id":"`+fakeLLMID+`"}`))

		for _, sec := range []string{"providers", "entrypoints", "guardrails"} {
			s.Handle(http.MethodPut, lp+"/{id}/"+sec, JSON(`{}`))
		}

		s.Handle(http.MethodPut, lp+"/{id}/flows", noContent)
		s.Handle(http.MethodPut, lp+"/{id}/endpoint-groups/{name}", JSON(`{}`))
		s.Handle(http.MethodPatch, aimBase+"/deployable/{id}", JSON(`{}`))
		s.Handle(http.MethodDelete, aimBase+"/deployable/{id}", noContent)
		s.Handle(http.MethodGet, "/management/organizations/{org}/environments/{env}/settings",
			JSON(`{"portal":{"apikeyHeader":"X-Gravitee-Api-Key"}}`))

		pr := aimBase + "/providers"
		s.Handle(http.MethodGet, pr, Fixture("aim.providers"))
		s.Handle(http.MethodGet, pr+"/{id}", Fixture("aim.provider"))
		s.Handle(http.MethodGet, pr+"/_services", Fixture("aim.providers.services"))
		s.Handle(http.MethodGet, pr+"/models", Fixture("aim.providers.models"))
		s.Handle(http.MethodGet, pr+"/{id}/models/{mid}", Fixture("aim.provider.model"))
		s.Handle(http.MethodPost, pr+"/_verify/slug", JSON(`{"available":true}`))
		s.Handle(http.MethodPost, pr+"/_test", JSON(`{"credentialName":null,"elapsedMillis":1,"models":[{"name":"m1","taskType":"CHAT"}]}`))
		s.Handle(http.MethodPost, pr, created(`{"id":"`+fakeProvider+`"}`))
		s.Handle(http.MethodPut, pr+"/{id}", Fixture("aim.provider"))
		s.Handle(http.MethodPut, pr+"/{id}/models/{mid}", Fixture("aim.provider.model"))
		s.Handle(http.MethodDelete, pr+"/{id}", noContent)
	})
}

func created(body string) Handler {
	return func(*http.Request) Response {
		return Response{Status: http.StatusCreated, Body: []byte(body)}
	}
}

func noContent(*http.Request) Response {
	return Response{Status: http.StatusNoContent}
}
