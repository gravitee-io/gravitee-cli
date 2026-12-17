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

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

const (
	tagsGet = "GET /management/organizations/DEFAULT/configuration/tags"
	apiPut  = "PUT " + v2 + "/apis/api-1"
	orgTags = `[{"id":"t-1","key":"internal","name":"Internal"},{"id":"t-2","key":"eu","name":"EU"}]`
	taggedA = `{"id":"api-1","name":"Weather","tags":["eu"],"listeners":[{"type":"HTTP"}]}`
)

func TestSetTagsReplacesTheListAndKeepsTheRest(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{tagsGet: ok(orgTags), apiGet: ok(taggedA), apiPut: ok(`{}`)}, "json")

	if err := testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--tag", "internal", "--tag", "t-2", "--tag", "internal"); err != nil {
		t.Fatal(err)
	}

	var sent map[string]any
	if err := json.Unmarshal(r.bodies[apiPut], &sent); err != nil {
		t.Fatal(err)
	}

	tags, _ := json.Marshal(sent["tags"])
	if string(tags) != `["internal","eu"]` || sent["name"] != "Weather" || sent["listeners"] == nil {
		t.Errorf("PUT body = %s", r.bodies[apiPut])
	}

	if !strings.Contains(tc.Out.String(), `"status": "updated"`) {
		t.Errorf("out = %s", tc.Out.String())
	}
}

func TestSetTagsUnchangedSendsNothing(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{tagsGet: ok(orgTags), apiGet: ok(taggedA)}, "table")

	if err := testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--tag", "eu"); err != nil {
		t.Fatal(err)
	}

	if len(r.mutating()) != 0 || !strings.Contains(tc.Out.String(), "already has tags [eu]") {
		t.Errorf("calls %v out %q", r.calls, tc.Out.String())
	}
}

func TestSetTagsClearAndTableHint(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{apiGet: ok(taggedA), apiPut: ok(`{}`)}, "table")

	if err := testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--clear"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(r.bodies[apiPut]), `"tags":[]`) || r.count(tagsGet) != 0 {
		t.Errorf("PUT body %s, calls %v", r.bodies[apiPut], r.calls)
	}

	if !strings.Contains(stderrOf(tc), "gctl apim api deploy api-1 --wait") || !strings.Contains(tc.Out.String(), "tags set to []") {
		t.Errorf("out %q err %q", tc.Out.String(), stderrOf(tc))
	}
}

func TestSetTagsErrors(t *testing.T) {
	for _, args := range [][]string{{"api-1"}, {"api-1", "--clear", "--tag", "eu"}} {
		tc, r := newTC(t, nil, "table")
		if err := testutil.Execute(newSetTagsCmd(tc.Factory), args...); exitCode(err) != 2 || len(r.calls) != 0 {
			t.Errorf("%v: %v", args, err)
		}
	}

	tc, r := newTC(t, map[string][]reply{tagsGet: ok(orgTags)}, "table")
	if err := testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--tag", "nope"); exitCode(err) != 5 || len(r.mutating()) != 0 {
		t.Errorf("unknown tag: %v", err)
	}

	cases := []map[string][]reply{
		{tagsGet: {{status: 500}}},
		{tagsGet: ok(`{`)},
		{tagsGet: ok(orgTags), apiGet: {{status: 404}}},
		{tagsGet: ok(orgTags), apiGet: ok(`[`)},
		{tagsGet: ok(orgTags), apiGet: ok(taggedA), apiPut: {{status: 400, body: "tag not allowed"}}},
	}

	for i, routes := range cases {
		c, _ := newTC(t, routes, "table")
		if err := testutil.Execute(newSetTagsCmd(c.Factory), "api-1", "--tag", "internal"); err == nil {
			t.Errorf("case %d: no error", i)
		}
	}

	tc, _ = newTC(t, map[string][]reply{tagsGet: ok(orgTags), apiGet: ok(taggedA)}, "xml")
	if err := testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--tag", "internal"); err == nil {
		t.Error("-o xml: no error")
	}
}

func TestSetTagsKeyFallsBackToID(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{
		tagsGet: ok(`[{"id":"legacy"}]`), apiGet: ok(`{"id":"api-1"}`), apiPut: ok(`{}`),
	}, "json")

	if err := testutil.Execute(newSetTagsCmd(tc.Factory), "api-1", "--tag", "legacy"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(r.bodies[apiPut]), `"tags":["legacy"]`) {
		t.Errorf("PUT body %s", r.bodies[apiPut])
	}
}
