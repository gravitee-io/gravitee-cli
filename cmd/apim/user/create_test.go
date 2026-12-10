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
	"fmt"
	"testing"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/testutil"
)

func TestCreateUser(t *testing.T) {
	t.Run("pre-registers then finalizes with a minted token", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		var finalizeToken, finalizePassword string
		mock := &apim.MockService{
			PreRegisterUserFunc: func(req apim.PreRegisterUser) (json.RawMessage, error) {
				if req.Email != "t@e.com" {
					t.Errorf("expected email t@e.com, got %q", req.Email)
				}
				return json.Marshal(map[string]any{"id": "user-1", "email": req.Email})
			},
			FinalizeRegFunc: func(req apim.FinalizeRegistration) (json.RawMessage, error) {
				finalizeToken = req.Token
				finalizePassword = req.Password
				return json.Marshal(map[string]any{"id": "user-1", "email": "t@e.com"})
			},
		}
		tc.Factory.SetAPIMService(mock)

		cmd := NewUserCmd(tc.Factory)
		err := testutil.Execute(cmd, "create", "--email", "t@e.com", "--firstname", "T",
			"--lastname", "E", "--password", "Password1234", "--jwt-secret", "s3cr3t")

		testutil.AssertNoError(t, err)
		if finalizePassword != "Password1234" {
			t.Errorf("expected finalize password to be forwarded, got %q", finalizePassword)
		}
		if finalizeToken == "" {
			t.Errorf("expected a minted registration token to be forwarded")
		}
		testutil.AssertOutputContains(t, tc.Out, "user-1")
	})

	t.Run("removes the pre-registered user when finalize fails", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		deleted := ""
		tc.Factory.SetAPIMService(&apim.MockService{
			PreRegisterUserFunc: func(apim.PreRegisterUser) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "user-2"})
			},
			FinalizeRegFunc: func(apim.FinalizeRegistration) (json.RawMessage, error) {
				return nil, fmt.Errorf("invalid token")
			},
			DeleteUserFunc: func(id string) error {
				deleted = id
				return nil
			},
		})

		cmd := NewUserCmd(tc.Factory)
		err := testutil.Execute(cmd, "create", "--email", "t@e.com", "--firstname", "T",
			"--lastname", "E", "--password", "Password1234", "--jwt-secret", "wrong")

		testutil.AssertErrorContains(t, err, "pre-registered user was removed")
		if deleted != "user-2" {
			t.Errorf("expected user-2 to be deleted, got %q", deleted)
		}
	})

	t.Run("requires jwt-secret", func(t *testing.T) {
		t.Setenv("GCTL_APIM_JWT_SECRET", "")
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewUserCmd(tc.Factory)
		err := testutil.Execute(cmd, "create", "--email", "t@e.com", "--firstname", "T",
			"--lastname", "E", "--password", "Password1234")

		testutil.AssertErrorContains(t, err, "required")
	})
}
