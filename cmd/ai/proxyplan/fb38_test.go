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

package proxyplan_test

import (
	"encoding/json"
	"errors"
	"testing"

	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/clierr"
)

// FB-38: a plan that is created but stored with another config exits 6
// with its own status: technicalCode gctl.created.storedDifferently, the
// message starts with "created", and details carry the id, created: true
// and the dropped paths, so a script does not retry the create.
func TestCreatedButStoredDifferentlyHasItsOwnStatus(t *testing.T) {
	srv := aioptest.New().JSON("GET", apiP, `{"type":"MCP_PROXY"}`)
	created := false

	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		if !created {
			return 200, `[]`
		}

		return 200, `[{"id":"p9","name":"silver","status":"STAGING","security":{"type":"API_KEY","configuration":{"source":"HEADER"}}}]`
	})
	srv.Handle("POST", plansP, func(string, []byte) (int, string) {
		created = true

		return 201, `{"id":"p9"}`
	})

	r := aioptest.Run(t, srv, "plan", "create", "--api", api, "--name", "silver", "--security", "api-key", "--header", "X-Key", "-o", "json")
	if r.Code != 6 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}

	var env struct {
		Error struct {
			TechnicalCode string         `json:"technicalCode"`
			Message       string         `json:"message"`
			Hint          string         `json:"hint"`
			Details       map[string]any `json:"details"`
		} `json:"error"`
	}

	if err := json.Unmarshal([]byte(r.Stderr), &env); err != nil {
		t.Fatalf("stderr is not an envelope: %s", r.Stderr)
	}

	e := env.Error
	if e.TechnicalCode != aiop.TechStoredDifferently || e.Details["id"] != "p9" || e.Details["created"] != true ||
		e.Details["status"] != aiop.StatusStoredDifferently || e.Details["kind"] != "plan" || e.Details["dropped"] == nil {
		t.Fatalf("envelope = %+v", e)
	}

	if want := "created, but the server stored a different config"; len(e.Message) < len(want) || e.Message[:len(want)] != want {
		t.Fatalf("message = %s", e.Message)
	}
}

func TestCreatedDiffersLeavesOtherErrorsAlone(t *testing.T) {
	plain := errors.New("boom")
	if !errors.Is(aiop.CreatedDiffers(plain, "plan", "p"), plain) {
		t.Fatal("a plain error changed")
	}

	nf := clierr.NotFound("gone")
	if !errors.Is(aiop.CreatedDiffers(nf, "plan", "p"), nf) {
		t.Fatal("a not-found error changed")
	}

	ce, _ := clierr.As(aiop.CreatedDiffers(aiop.Mismatch("name", "a", "b"), "plan", "p1"))
	if ce.TechnicalCode != aiop.TechStoredDifferently || ce.Code != clierr.CodeConflict {
		t.Fatalf("mismatch: %+v", ce)
	}
}
