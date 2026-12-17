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

package aicmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// FB-42: one page of a longer list says so on stderr; a complete list, a
// truncated --all and -q say nothing more.
func TestPrintListNamesAPartialPage(t *testing.T) {
	items := []json.RawMessage{json.RawMessage(`{"id":"a"}`), json.RawMessage(`{"id":"b"}`)}

	f, s := testFactory(nil, "c", false)
	if err := PrintList(f, NewListEnvelope(items, 1, 2, 122, false), nil); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(s.err.String(), "showing 2 of 122 (page 1 of 61); add --all") {
		t.Fatalf("stderr = %q", s.err.String())
	}

	var env ListEnvelope
	if err := json.Unmarshal(s.out.Bytes(), &env); err != nil || env.Truncated || env.Pagination.TotalCount != 122 {
		t.Fatalf("stdout = %s", s.out.String())
	}

	for name, env := range map[string]ListEnvelope{
		"complete":  NewListEnvelope(items, 1, 10, 2, false),
		"truncated": NewListEnvelope(items, 1, 2, 122, true),
	} {
		ff, ss := testFactory(nil, "c", false)
		_ = PrintList(ff, env, nil)

		if strings.Contains(ss.err.String(), "showing") {
			t.Errorf("%s: stderr = %q", name, ss.err.String())
		}
	}

	f, s = testFactory(nil, "c", false)
	f.Quiet = true

	_ = PrintList(f, NewListEnvelope(items, 1, 2, 122, false), nil)
	if s.err.Len() != 0 {
		t.Fatalf("-q: stderr = %q", s.err.String())
	}
}
