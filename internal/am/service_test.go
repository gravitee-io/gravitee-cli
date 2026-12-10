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

package am

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
)

func newTestService(fake *client.FakeClient) *service {
	return &service{
		client:   fake,
		resolved: &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"},
	}
}

func TestUpdateAlertTriggersSendsPatch(t *testing.T) {
	var gotPath string
	fake := &client.FakeClient{
		PatchFunc: func(path string, _ any) ([]byte, error) {
			gotPath = path
			return []byte(`[]`), nil
		},
	}

	_, err := newTestService(fake).UpdateAlertTriggers("dom-1", json.RawMessage(`[{"type":"TOO_MANY_LOGIN_FAILURES","enabled":true}]`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/domains/dom-1/alerts/triggers") {
		t.Errorf("unexpected path: %s", gotPath)
	}
}

func TestListProtectedResourcesReadsEveryPage(t *testing.T) {
	var paths []string
	fake := &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			paths = append(paths, path)
			items := make([]string, 0, 100)
			count := 100
			if strings.Contains(path, "page=1&") {
				count = 1
			}
			for i := range count {
				items = append(items, fmt.Sprintf(`{"id":"pr-%d"}`, i))
			}
			return []byte(`{"data":[` + strings.Join(items, ",") + `],"totalCount":101}`), nil
		},
	}

	items, err := newTestService(fake).ListProtectedResources("dom-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 101 || len(paths) != 2 {
		t.Errorf("expected 101 items in 2 calls, got %d items in %v", len(items), paths)
	}
}

func TestFactorCreateType(t *testing.T) {
	for in, want := range map[string]string{"otp": "TOTP", "recovery_code": "RECOVERY CODE", "sms": "SMS", "TOTP": "TOTP"} {
		if got := FactorCreateType(in); got != want {
			t.Errorf("FactorCreateType(%q) = %q, want %q", in, got, want)
		}
	}
}
