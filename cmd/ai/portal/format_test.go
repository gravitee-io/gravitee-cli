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

package portal

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// A form in table and id formats, and the subscription-form list table:
// one sanitised line per field, the id only when it is printable.
func TestFormTableAndIDFormats(t *testing.T) {
	f := newFake()
	f.form["description"] = "two\nlines"
	f.form["note"] = nil
	f.form["meta"] = map[string]any{"a": 1}

	tbl := runPortal(t, f, "table", "subscription-form", "get", formID)
	out := tbl.tc.Out.String()

	for _, want := range []string{"apiIds: (1 items)", "description: two lines", "meta: (1 fields)", "note: \n", "name: f"} {
		if !strings.Contains(out, want) {
			t.Fatalf("table lacks %q:\n%s", want, out)
		}
	}

	if id := runPortal(t, newFake(), "id", "subscription-form", "get", formID); id.tc.Out.String() != formID+"\n" {
		t.Fatalf("-o id = %q", id.tc.Out.String())
	}

	bad := newFake()
	bad.form["id"] = "a b"

	if id := runPortal(t, bad, "id", "subscription-form", "get", formID); id.err != nil || id.tc.Out.String() != "" {
		t.Fatalf("an unprintable id was printed: %q %v", id.tc.Out.String(), id.err)
	}

	list := runPortal(t, newFake(), "table", "subscription-form", "list")
	if !strings.Contains(list.tc.Out.String(), "APIS") || !strings.Contains(list.tc.Out.String(), "1") {
		t.Fatalf("list table = %s", list.tc.Out.String())
	}
}

// nav add-api validates every flag before any request.
func TestNavBodyRefusals(t *testing.T) {
	ok := &navAddOpts{api: apiID, area: "HOMEPAGE", visibility: "PRIVATE", parent: navID, categories: []string{formID}}

	body, err := navBody(ok)
	cats, _ := body["categoryIds"].([]any)

	if err != nil || body["parentId"] != navID || len(cats) != 1 {
		t.Fatalf("body = %v, err %v", body, err)
	}

	for name, opts := range map[string]*navAddOpts{
		"area":       {api: apiID, area: "SIDEBAR", visibility: "PUBLIC"},
		"visibility": {api: apiID, area: "TOP_NAVBAR", visibility: "SECRET"},
		"api":        {api: "../x", area: "TOP_NAVBAR", visibility: "PUBLIC"},
		"parent":     {api: apiID, area: "TOP_NAVBAR", visibility: "PUBLIC", parent: "not-a-uuid"},
		"no parent":  {api: apiID, area: "TOP_NAVBAR", visibility: "PUBLIC"},
		"category":   {api: apiID, area: "TOP_NAVBAR", visibility: "PUBLIC", categories: []string{"nope"}},
	} {
		if _, err := navBody(opts); clierr.Classify(err).Code != clierr.CodeUsage {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
