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

package apply

import (
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

// KeepGoing (diff) records an item that cannot be planned and plans the
// rest; without it the first such item stops the plan.
func TestKeepGoingRecordsItemErrors(t *testing.T) {
	files := map[string]string{
		"a.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: c\nstrategy: BEARER\n" +
			"credentials: {type: bearer, token: {valueFrom: {env: DR_TEST_UNSET_VARIABLE}}}\n",
		"b.yaml": "kind: Application\nhrid: app-1\nname: app-1\n",
	}

	e, _ := engineOn(newMemStack())
	if err := e.Plan(loadYAML(t, files), NewResult("ai diff", res0())); err == nil {
		t.Fatal("an unresolvable item did not stop the plan")
	}

	e, _ = engineOn(newMemStack())
	e.KeepGoing = true

	res := NewResult("ai diff", res0())
	if err := e.Plan(loadYAML(t, files), res); err != nil {
		t.Fatal(err)
	}

	if res.Summary.Failed != 1 || res.Summary.Create != 1 || res.Items[0].Error == "" || res.FirstError() == nil {
		t.Fatalf("summary %+v, items %+v", res.Summary, res.Items)
	}

	// A connection or credential error fails every item: it still stops.
	for _, code := range []clierr.Code{clierr.CodeAuth, clierr.CodeForbidden, clierr.CodeTransient} {
		if itemError(clierr.New(code, "x")) {
			t.Fatalf("code %d counted as an item error", code)
		}
	}

	if !itemError(client.MapHTTPError(404, nil)) {
		t.Fatal("a 404 is an item error")
	}
}
