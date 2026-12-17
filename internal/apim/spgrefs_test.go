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

package apim

import (
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

func spgStep(ref string) map[string]any {
	return map[string]any{"policy": SharedPolicyGroupPolicy, "configuration": map[string]any{"sharedPolicyGroupId": ref}}
}

func TestSharedPolicyGroupRefsWalksEveryFlow(t *testing.T) {
	doc := map[string]any{
		"api": map[string]any{"flows": []any{map[string]any{"request": []any{spgStep("b"), spgStep("a")}}}},
		"plans": []any{map[string]any{"flows": []any{map[string]any{"response": []any{spgStep("a"),
			map[string]any{"policy": SharedPolicyGroupPolicy}, map[string]any{"policy": "mock"}}}}}},
	}

	if got := strings.Join(SharedPolicyGroupRefs(doc), ","); got != "a,b" {
		t.Errorf("refs %q", got)
	}
}

func TestCheckSharedPolicyGroupRefs(t *testing.T) {
	calls := 0
	page := `{"data":[{"id":"g-id","crossId":"g-cross"},{"id":"old","crossId":""},"junk"],` +
		`"pagination":{"page":1,"perPage":100,"pageCount":1,"totalCount":3,"pageItemsCount":3}}`
	svc := &MockService{ListSPGFunc: func(q string, pg, per int) (*PaginatedResponse, error) {
		calls++
		if q != "" || pg != 1 || per != 100 {
			t.Errorf("list(%q, %d, %d)", q, pg, per)
		}

		return parsePaginatedResponse([]byte(page))
	}}

	if err := CheckSharedPolicyGroupRefs(svc, map[string]any{"flows": []any{}}); err != nil || calls != 0 {
		t.Fatalf("no step: %v, calls %d", err, calls)
	}

	if err := CheckSharedPolicyGroupRefs(svc, spgStep("g-cross")); err != nil {
		t.Fatalf("crossId: %v", err)
	}

	ce := clierr.Classify(CheckSharedPolicyGroupRefs(svc, spgStep("g-id")))
	if ce.Code != clierr.CodeUsage || !strings.Contains(ce.Hint, "crossId") || details(ce)["crossId"] != "g-cross" {
		t.Errorf("id: %+v", ce)
	}

	for _, ref := range []string{"unknown", "old"} {
		if ce := clierr.Classify(CheckSharedPolicyGroupRefs(svc, spgStep(ref))); ce.Code != clierr.CodeNotFound {
			t.Errorf("%s: %+v", ref, ce)
		}
	}

	// A list that cannot be read checks nothing.
	svc.ListSPGFunc = func(string, int, int) (*PaginatedResponse, error) { return nil, errors.New("403") }
	if err := CheckSharedPolicyGroupRefs(svc, spgStep("g-id")); err != nil {
		t.Errorf("list error: %v", err)
	}
}

func details(ce *clierr.Error) map[string]any {
	d, _ := ce.Details.(map[string]any)

	return d
}
