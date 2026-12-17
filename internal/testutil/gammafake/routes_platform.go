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
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
)

// platform routes (owner: wp1-discovery): synthetic AM connection reads.
func init() {
	register("platform", func(s *Server) {
		const plat = "/gamma/organizations/{org}/environments/{env}/modules/platform/am"

		const amConfig = `{"baseUrl":"https://am.example.com","hasAccessToken":true,"amOrganizationId":"DEFAULT","environmentId":"am-env-1","defaultDomainId":"dom-1","defaultDomainHrid":"agents","gatewayUrl":"https://am-gw.example.com"}`

		st := newAMConfigState(amConfig)

		s.Handle(http.MethodGet, plat+"/am-config", st.get)
		// PUT is never sent live (07 P1b-8, a singleton): stateful per fake,
		// following the platform 4.14.3 save (see amConfigState.put).
		s.Handle(http.MethodPut, plat+"/am-config", st.put)
		// AmConnectionTestResultResponse {ok, status, message} (spikes.md WP1-C1).
		s.Handle(http.MethodPost, plat+"/am-config/_test", JSON(`{"ok":true,"status":200}`))
		s.Handle(http.MethodGet, plat+"/environments", JSON(`[{"id":"am-env-1","name":"Default"}]`))
		s.Handle(http.MethodGet, plat+"/environments/{env}/domains", JSON(`[{"id":"dom-1","hrid":"agents","name":"Agents"}]`))
		s.Handle(http.MethodGet, plat+"/environments/{env}/domains/{id}", JSON(`{"id":"dom-1","hrid":"agents","name":"Agents"}`))
		s.Handle(http.MethodGet, plat+"/environments/{env}/domains/{id}/entrypoints",
			JSON(`[{"id":"ep-1","name":"default","url":"https://am-gw.example.com/agents","defaultEntrypoint":true}]`))

		// The two APIM v1 reads of doctor AI-DEPLOY-003, in the 4.14.3 answer
		// shapes (v1 page {content, pageNumber, pageElements, totalElements}).
		const v1env = "/management/organizations/{org}/environments/{env}"

		s.Handle(http.MethodGet, v1env+"/instances", JSON(`{"content":[{"event":"ev-gw-1","id":"gw-1",`+
			`"hostname":"gateway-1","ip":"192.0.2.10","port":"8082","version":"4.14.3","state":"STARTED",`+
			`"started_at":1765000000000,"last_heartbeat_at":4102444800000,"operating_system_name":"Linux"}],`+
			`"pageNumber":0,"pageElements":1,"totalElements":1}`))
		// The organization's sharding tags (--tag on the AI creates).
		s.Handle(http.MethodGet, "/management/organizations/{org}/configuration/tags",
			JSON(`[{"id":"internal","key":"internal","name":"Internal"}]`))
		s.Handle(http.MethodGet, v1env+"/platform/events", JSON(`{"content":[{"id":"ev-pub-1","type":"PUBLISH_API",`+
			`"properties":{"api_id":"api-1","deployment_number":"1","api_name":"Synthetic API","api_version":"1.0.0"},`+
			`"environments":["DEFAULT"],"created_at":1765000000000,"updated_at":1765000000000}],`+
			`"pageNumber":0,"pageElements":1,"totalElements":1}`))
	})
}

// amConfigFields are the AmConnectionRequest fields other than the token.
var amConfigFields = []string{"baseUrl", "amOrganizationId", "environmentId", "defaultDomainId", "defaultDomainHrid", "gatewayUrl"}

// amConfigState is the stored AM connection of one fake. put follows the
// platform 4.14.3 save, read from the class files (spikes.md WP1-R2S4):
// baseUrl blank -> 400 (@NotBlank); amOrganizationId blank -> 400 "AM
// organization is required" (SaveAmConnectionUseCase); every other field is
// copied from the request, so a missing one is cleared (null); trailing
// slashes of baseUrl are stripped; serviceAccountAccessToken missing or
// null keeps the stored token, one without text clears it
// (AmConnectionServiceImpl.encryptOrPreserve). The answer is the GET shape.
type amConfigState struct {
	mu  sync.Mutex
	cfg map[string]any
}

func newAMConfigState(initial string) *amConfigState {
	st := &amConfigState{}
	_ = json.Unmarshal([]byte(initial), &st.cfg)

	return st
}

func (st *amConfigState) get(*http.Request) Response {
	st.mu.Lock()
	defer st.mu.Unlock()

	data, _ := json.Marshal(st.cfg)

	return Response{Status: http.StatusOK, Body: data}
}

func (st *amConfigState) put(r *http.Request) Response {
	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

	var in map[string]*string
	if json.Unmarshal(data, &in) != nil {
		return platformError(http.StatusBadRequest, "the body is not an AmConnectionRequest")
	}

	text := func(k string) string {
		if v := in[k]; v != nil {
			return strings.TrimSpace(*v)
		}

		return ""
	}

	switch {
	case text("baseUrl") == "":
		return platformError(http.StatusBadRequest, "baseUrl must not be blank")
	case text("amOrganizationId") == "":
		return platformError(http.StatusBadRequest, "AM organization is required")
	}

	st.mu.Lock()

	cfg := map[string]any{"hasAccessToken": st.cfg["hasAccessToken"]}
	for _, k := range amConfigFields {
		if v := in[k]; v != nil {
			cfg[k] = *v
		} else {
			cfg[k] = nil
		}
	}

	cfg["baseUrl"] = strings.TrimRight(*in["baseUrl"], "/")

	if tok, sent := in["serviceAccountAccessToken"]; sent && tok != nil {
		cfg["hasAccessToken"] = strings.TrimSpace(*tok) != ""
	}

	st.cfg = cfg
	st.mu.Unlock()

	return st.get(r)
}

// platformError is the platform module's error body {message, http_status}.
func platformError(status int, msg string) Response {
	data, _ := json.Marshal(map[string]any{"message": msg, "http_status": status})

	return Response{Status: status, Body: data}
}
