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
	"net/http"
	"net/url"
	"strings"
)

// WP5InUseModel is a model id the fake treats as used by an LLM proxy: its
// DELETE (models/{id} and items/{id}) answers the live 409 model.in_use
// (spikes WP5-R12) and the model stays readable.
const WP5InUseModel = "9a1c7e52-0000-4000-8000-00000000f00d"

// wp5KnowledgeEnvelope is the synthetic knowledge entry the fake answers
// for a knowledge id it never created (live key set, WP5-R12).
const wp5KnowledgeEnvelope = `{"id":"9a1c7e52-0000-4000-8000-000000000003","kind":"knowledge","entityId":"knowledge.fake",
"slug":"fake","sourceId":"9a1c7e52-0000-4000-8000-0000000000aa","sourceKind":"mcp.server","environmentId":"DEFAULT",
"organizationId":"DEFAULT","creationDate":"2026-01-01T00:00:00Z","updateDate":"2026-01-01T00:00:00Z",
"definition":{"name":"fake","type":"text","content":"synthetic"}}`

// wp5InUse answers the live refusal of a model an LLM proxy uses.
func wp5InUse() Response {
	b, _ := json.Marshal(map[string]any{
		"code": "model.in_use", "message": "This model is used by the LLM proxies fake-proxy and cannot be deleted.",
		"details": map[string]any{"count": 1, "proxies": []any{"fake-proxy"}},
	})

	return Response{Status: http.StatusConflict, Body: b}
}

// wp5FetchRemote follows the live _fetchRemote rules (WP5-R12): localhost
// names and loopback, private, link-local or unspecified addresses are 400
// remote.uri.disallowed-host; on example.com only the root answers (any
// other path is 400 remote.content.not-found); any other public host
// answers a synthetic document. Nothing is stored.
func wp5FetchRemote(r *http.Request) Response {
	var req struct {
		URI string `json:"uri"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	u, err := url.Parse(req.URI)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || !wp5PublicCardHost(u.Hostname()) {
		return wp5Error(http.StatusBadRequest, "remote.uri.disallowed-host", "Remote fetch requires a public HTTP or HTTPS host")
	}

	if strings.EqualFold(u.Hostname(), "example.com") && strings.Trim(u.Path, "/") != "" {
		return wp5Error(http.StatusBadRequest, "remote.content.not-found", "Remote document was not found")
	}

	return wp5JSON(http.StatusOK, map[string]any{
		"name": "doc", "description": "synthetic", "uri": req.URI, "contentType": "text/plain", "content": "hello", "sizeBytes": 5,
	})
}
