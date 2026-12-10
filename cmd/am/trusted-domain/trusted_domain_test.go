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

package trusteddomain

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/testutil"
)

func TestTrustedDomain(t *testing.T) {
	t.Run("lists trusted domains", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{
			ListTrustedDomainsFunc: func(domainID string) ([]json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				return []json.RawMessage{json.RawMessage(`{"id":"td-1","name":"partner","domainIdentifier":"https://partner.example.com"}`)}, nil
			},
		})

		err := testutil.Execute(NewTrustedDomainCmd(tc.Factory), "--domain", "dom-1", "list")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "https://partner.example.com")
	})

	t.Run("creates a trusted domain from stdin", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.IOStreams.In = strings.NewReader(`{"name":"partner","domainIdentifier":"https://partner.example.com"}`)
		tc.Factory.SetAMService(&am.MockService{
			CreateTrustedDomainFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)
				if m["domainIdentifier"] != "https://partner.example.com" {
					t.Errorf("expected domainIdentifier in body, got %v", m)
				}

				return json.Marshal(map[string]any{"id": "td-1", "name": "partner"})
			},
		})

		err := testutil.Execute(NewTrustedDomainCmd(tc.Factory), "--domain", "dom-1", "create")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "td-1")
	})

	t.Run("prints JSON with -o json", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{
			GetTrustedDomainFunc: func(_, _ string) (json.RawMessage, error) {
				return json.RawMessage(`{"id":"td-1","name":"partner"}`), nil
			},
		})

		err := testutil.Execute(NewTrustedDomainCmd(tc.Factory), "--domain", "dom-1", "-o", "json", "get", "td-1")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, `"name": "partner"`)
	})

	t.Run("deletes a trusted domain", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{
			DeleteTrustedDomainFunc: func(_, id string) error {
				if id != "td-1" {
					t.Errorf("expected id 'td-1', got %q", id)
				}

				return nil
			},
		})

		err := testutil.Execute(NewTrustedDomainCmd(tc.Factory), "--domain", "dom-1", "delete", "td-1")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "deleted")
	})
}
