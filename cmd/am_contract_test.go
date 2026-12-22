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
	"testing"
)

// AM down: an am command run with -o json or -o yaml, or under GCTL_AGENT,
// reports the outage through the contract (TRANSIENT envelope, exit 9,
// retryable), as apim and ai do; a person's table run keeps "Error: ..."
// and exit 1.
func TestAMConnectionFailureFollowsTheContract(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	down := srv.URL
	srv.Close()

	isolate(t)
	t.Setenv("GCTL_AM_URL", down)
	t.Setenv("GCTL_AM_TOKEN", "synthetic-contract-token")

	var env struct {
		Error struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}

	r := runArgs(t, false, "am", "scope", "list", "--domain", "d1", "-o", "json")
	if r.code != 9 || json.Unmarshal([]byte(r.stderr), &env) != nil || env.Error.Code != "TRANSIENT" || !env.Error.Retryable {
		t.Fatalf("json: exit %d stderr %s", r.code, r.stderr)
	}

	if r = runArgs(t, false, "am", "scope", "list", "--domain", "d1", "-o", "yaml"); r.code != 9 || !strings.Contains(r.stderr, "TRANSIENT") {
		t.Fatalf("yaml: exit %d stderr %s", r.code, r.stderr)
	}

	if r = runArgs(t, false, "am", "scope", "list", "--domain", "d1"); r.code != 1 || !strings.HasPrefix(r.stderr, "Error:") {
		t.Fatalf("table: exit %d stderr %s", r.code, r.stderr)
	}

	t.Setenv("GCTL_AGENT", "contract-test")

	if r = runArgs(t, false, "am", "scope", "list", "--domain", "d1"); r.code != 9 {
		t.Fatalf("GCTL_AGENT table: exit %d stderr %s", r.code, r.stderr)
	}

	t.Setenv("GCTL_APIM_URL", down)
	t.Setenv("GCTL_APIM_TOKEN", "synthetic-contract-token")

	if r = runArgs(t, false, "apim", "api", "list"); r.code != 9 {
		t.Fatalf("GCTL_AGENT apim table: exit %d stderr %s", r.code, r.stderr)
	}
}
