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

package user

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/testutil"
)

type revokeRec struct {
	calls []string
}

func (r *revokeRec) service(consents string, revokeErr error) *am.MockService {
	return &am.MockService{
		ListUserConsentsFunc: func(d, u string) ([]json.RawMessage, error) {
			r.calls = append(r.calls, "list "+d+"/"+u)

			var items []json.RawMessage
			_ = json.Unmarshal([]byte(consents), &items)

			return items, nil
		},
		UpdateUserStatusFunc: func(d, u string, body json.RawMessage) (json.RawMessage, error) {
			r.calls = append(r.calls, "status "+d+"/"+u+" "+string(body))

			return json.RawMessage(`{}`), nil
		},
		RevokeAllUserConsentsFunc: func(d, u string) error {
			r.calls = append(r.calls, "revoke "+d+"/"+u)

			return revokeErr
		},
	}
}

// FB-33: --revoke-tokens reads the consents, disables, revokes them all
// and prints what it revoked.
func TestDisableRevokeTokens(t *testing.T) {
	domainID := "dom-1"
	rec := &revokeRec{}
	tc := testutil.NewFactory(nil)
	newTestUser(tc, rec.service(`[{"id":"c1","clientId":"app-a"},{"id":"c2","clientId":"app-b"}]`, nil), domainID)
	tc.Factory.OutputFormat = printer.FormatJSON

	if err := testutil.Execute(newDisableCmd(tc.Factory, &domainID), "user-1", "--revoke-tokens"); err != nil {
		t.Fatal(err)
	}

	if strings.Join(rec.calls, ";") != `list dom-1/user-1;status dom-1/user-1 {"enabled":false};revoke dom-1/user-1` {
		t.Fatalf("calls = %v", rec.calls)
	}

	var out disableResult
	if err := json.Unmarshal(tc.Out.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, tc.Out.String())
	}

	if out.Status != "disabled" || len(out.RevokedConsents) != 2 || out.RevokedConsents[1].ClientID != "app-b" ||
		!strings.Contains(out.Tokens, "status route") {
		t.Fatalf("out = %+v", out)
	}
}

// No consent: no revoke call; the table names the count.
func TestDisableRevokeTokensNoConsent(t *testing.T) {
	domainID := "dom-1"
	rec := &revokeRec{}
	tc := testutil.NewFactory(nil)
	newTestUser(tc, rec.service(`[]`, nil), domainID)

	if err := testutil.Execute(newDisableCmd(tc.Factory, &domainID), "user-1", "--revoke-tokens"); err != nil {
		t.Fatal(err)
	}

	if len(rec.calls) != 2 || !strings.Contains(tc.Out.String(), "0 consent(s) revoked") {
		t.Fatalf("calls = %v out = %s", rec.calls, tc.Out.String())
	}
}

// A revoke failure after the disable says the user is disabled.
func TestDisableRevokeTokensFailureAfterDisable(t *testing.T) {
	domainID := "dom-1"
	rec := &revokeRec{}
	tc := testutil.NewFactory(nil)
	newTestUser(tc, rec.service(`[{"id":"c1"}]`, errors.New("boom")), domainID)

	err := testutil.Execute(newDisableCmd(tc.Factory, &domainID), "user-1", "--revoke-tokens")
	if err == nil || !strings.Contains(clierr.Classify(err).Hint, "the user is disabled") {
		t.Fatalf("err = %v", err)
	}

	if !strings.Contains(rec.calls[1], "status") {
		t.Fatalf("calls = %v", rec.calls)
	}
}

// gctl-ro am user has consent list and nothing that revokes.
func TestROUserHasConsentList(t *testing.T) {
	root := NewUserCmdRO(testutil.NewFactory(nil).Factory)

	if c, _, err := root.Find([]string{"consent", "list"}); err != nil || c.Name() != "list" {
		t.Fatalf("consent list: %v", err)
	}

	for _, verb := range []string{"revoke", "revoke-all"} {
		if c, _, _ := root.Find([]string{"consent", verb}); c != nil && c.Name() == verb {
			t.Fatalf("gctl-ro has consent %s", verb)
		}
	}
}
