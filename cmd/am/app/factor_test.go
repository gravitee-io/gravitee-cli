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

package app

import (
	"encoding/json"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/testutil"
)

func factorMock(t *testing.T, current string, captured *map[string]any) *am.MockService {
	t.Helper()

	return &am.MockService{
		GetApplicationFunc: func(_, _ string) (json.RawMessage, error) {
			return json.RawMessage(current), nil
		},
		PatchApplicationFunc: func(_, _ string, body json.RawMessage) (json.RawMessage, error) {
			_ = json.Unmarshal(body, captured)
			return body, nil
		},
	}
}

func sentFactor(captured map[string]any) map[string]any {
	settings, _ := captured["settings"].(map[string]any)
	mfa, _ := settings["mfa"].(map[string]any)
	factor, _ := mfa["factor"].(map[string]any)
	return factor
}

func TestAppFactor(t *testing.T) {
	t.Run("first factor becomes the default", func(t *testing.T) {
		var captured map[string]any
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, `{"id":"app-1"}`, &captured))

		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "add", "app-1", "otp")

		testutil.AssertNoError(t, err)
		factor := sentFactor(captured)
		if factor["defaultFactorId"] != "otp" {
			t.Errorf("expected default 'otp', got %v", factor["defaultFactorId"])
		}
		if list, _ := factor["applicationFactors"].([]any); len(list) != 1 {
			t.Errorf("expected 1 factor, got %v", factor["applicationFactors"])
		}
		testutil.AssertOutputContains(t, tc.Out, "otp")
	})

	t.Run("keeps the existing default unless --default is set", func(t *testing.T) {
		current := `{"settings":{"mfa":{"factor":{"defaultFactorId":"otp","applicationFactors":[{"id":"otp"}]}}}}`

		var captured map[string]any
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, current, &captured))
		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "add", "app-1", "sms")
		testutil.AssertNoError(t, err)
		if sentFactor(captured)["defaultFactorId"] != "otp" {
			t.Errorf("expected default to stay 'otp', got %v", sentFactor(captured)["defaultFactorId"])
		}

		tc = testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, current, &captured))
		err = testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "add", "app-1", "sms", "--default")
		testutil.AssertNoError(t, err)
		if sentFactor(captured)["defaultFactorId"] != "sms" {
			t.Errorf("expected default 'sms', got %v", sentFactor(captured)["defaultFactorId"])
		}
	})

	t.Run("keeps the selection rule when re-adding without --selection-rule", func(t *testing.T) {
		current := `{"settings":{"mfa":{"factor":{"defaultFactorId":"otp","applicationFactors":[{"id":"otp"},{"id":"sms","selectionRule":"{#rule}"}]}}}}`

		var captured map[string]any
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, current, &captured))

		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "add", "app-1", "sms", "--default")

		testutil.AssertNoError(t, err)
		list, _ := sentFactor(captured)["applicationFactors"].([]any)
		sms, _ := list[1].(map[string]any)
		if sms["selectionRule"] != "{#rule}" {
			t.Errorf("expected selection rule to be kept, got %v", sms["selectionRule"])
		}
	})

	t.Run("removing the default picks the next factor", func(t *testing.T) {
		current := `{"settings":{"mfa":{"factor":{"defaultFactorId":"otp","applicationFactors":[{"id":"otp"},{"id":"sms"}]}}}}`

		var captured map[string]any
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, current, &captured))

		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "remove", "app-1", "otp")

		testutil.AssertNoError(t, err)
		if sentFactor(captured)["defaultFactorId"] != "sms" {
			t.Errorf("expected default 'sms', got %v", sentFactor(captured)["defaultFactorId"])
		}
	})

	t.Run("removing the last factor clears the default", func(t *testing.T) {
		current := `{"settings":{"mfa":{"factor":{"defaultFactorId":"otp","applicationFactors":[{"id":"otp"}]}}}}`

		var captured map[string]any
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, current, &captured))

		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "remove", "app-1", "otp")

		testutil.AssertNoError(t, err)
		factor := sentFactor(captured)
		if v, ok := factor["defaultFactorId"]; !ok || v != nil {
			t.Errorf("expected defaultFactorId null, got %v", v)
		}
	})

	t.Run("rejects a factor that is not enabled", func(t *testing.T) {
		var captured map[string]any
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(factorMock(t, `{"id":"app-1"}`, &captured))

		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "factor", "remove", "app-1", "otp")

		testutil.AssertErrorContains(t, err, "not enabled")
	})
}
