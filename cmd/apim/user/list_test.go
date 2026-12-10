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
	"testing"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/testutil"
)

func TestListUsers(t *testing.T) {
	t.Run("prints users as a table", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAPIMService(&apim.MockService{
			ListUsersFunc: func(_ string) (json.RawMessage, error) {
				return json.RawMessage(`{"data":[{"id":"user-1","displayName":"Test User","email":"t@e.com","source":"gravitee"}]}`), nil
			},
		})

		cmd := NewUserCmd(tc.Factory)
		err := testutil.Execute(cmd, "list")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "EMAIL")
		testutil.AssertOutputContains(t, tc.Out, "Test User")
		testutil.AssertOutputContains(t, tc.Out, "t@e.com")
	})
}
