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

package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// WP15: the dangerous apim leaves (rollback --to, tag delete) refuse through
// the agent contract: exit 2, the plan and confirm token in the JSON error
// envelope on stderr, and no mutating request.
func TestAPIMDangerousLeavesRefuseThroughTheContract(t *testing.T) {
	var (
		mu       sync.Mutex
		mutating []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/_search") {
			mutating = append(mutating, r.Method+" "+r.URL.Path)
		}
		mu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "/apis/api-1/events/e-1"):
			_, _ = w.Write([]byte(`{"id":"e-1","type":"PUBLISH_API","properties":{"API_ID":"api-1","DEPLOYMENT_NUMBER":"1"}}`))
		case strings.HasSuffix(r.URL.Path, "/apis/api-1"):
			_, _ = w.Write([]byte(`{"id":"api-1"}`))
		case strings.HasSuffix(r.URL.Path, "/configuration/tags"):
			_, _ = w.Write([]byte(`[{"id":"t-1","key":"internal","name":"Internal"}]`))
		case strings.HasSuffix(r.URL.Path, "/apis/_search"):
			_, _ = w.Write([]byte(`{"data":[],"pagination":{"page":1,"perPage":100,"pageCount":0,"totalCount":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, args := range [][]string{
		{"apim", "api", "rollback", "api-1", "--to", "e-1", "-o", "json"},
		{"apim", "tag", "delete", "internal", "-o", "json"},
	} {
		isolate(t)
		t.Setenv("GCTL_APIM_URL", srv.URL)
		t.Setenv("GCTL_APIM_TOKEN", "synthetic-contract-token")

		r := runArgs(t, false, args...)
		if r.code != 2 {
			t.Fatalf("%v: exit %d, stderr %s", args, r.code, r.stderr)
		}

		var env struct {
			Error struct {
				Code    string         `json:"code"`
				Details map[string]any `json:"details"`
			} `json:"error"`
		}

		if err := json.Unmarshal([]byte(r.stderr), &env); err != nil || env.Error.Details["confirmToken"] == nil || env.Error.Details["plan"] == nil {
			t.Fatalf("%v: stderr is not the refusal envelope: %s", args, r.stderr)
		}

		if strings.Contains(r.stdout+r.stderr, "synthetic-contract-token") {
			t.Fatal("the token was printed")
		}
	}

	mu.Lock()
	defer mu.Unlock()

	if len(mutating) != 0 {
		t.Fatalf("mutating requests before confirmation: %v", mutating)
	}
}
