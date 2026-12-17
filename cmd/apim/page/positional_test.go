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

package page

import (
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

// R2-C15: page list takes the API as its argument too.
func TestPageListPositional(t *testing.T) {
	q := "GET /management/v2/environments/DEFAULT/apis/api-1/pages"
	tc, r := apimtest.Context(map[string][]apimtest.Reply{q: apimtest.OK(apimtest.Page())}, "json")

	if err := testutil.Execute(NewPageCmd(tc.Factory), "list", "api-1", "-o", "json"); err != nil {
		t.Fatalf("%v %v", err, r.Calls)
	}
}
