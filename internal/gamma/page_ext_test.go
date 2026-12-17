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

package gamma

import (
	"fmt"
	"net/url"
	"strconv"
	"testing"
)

func TestItemsPageDecodesBothShapes(t *testing.T) {
	items, total, per, err := ItemsPage{}.Decode([]byte(`{"items":[{"id":"a"},{"id":"b"}],"page":1,"perPage":2,"total":5}`))
	if err != nil || len(items) != 2 || total != 5 || per != 2 {
		t.Fatalf("identity shape: %d %d %d %v", len(items), total, per, err)
	}

	items, total, _, err = ItemsPage{}.Decode([]byte(`{"items":[{"id":"a"}],"matchingApis":7,"truncated":true}`))
	if err != nil || len(items) != 1 || total != 7 {
		t.Fatalf("edge shape: %d %d %v", len(items), total, err)
	}

	if _, _, _, err = (ItemsPage{}).Decode([]byte(`[`)); err == nil {
		t.Fatal("malformed body accepted")
	}

	if q := (ItemsPage{}).Query(1, 10); q.Get("page") != "1" || q.Get("perPage") != "10" {
		t.Fatalf("query %v", q)
	}
}

func TestAuditPageIsOneBasedAndFetchesAll(t *testing.T) {
	if q := (AuditPage{}).Query(1, 5); q.Get("page") != "1" {
		t.Fatalf("CLI page 1 sent page=%s, want 1", q.Get("page"))
	}

	if q := (AuditPage{}).Query(0, 5); q.Get("page") != "1" {
		t.Fatal("page 0 must never be sent")
	}

	// 5 items, server pages of 2 (it caps the requested size).
	var seen []string

	fetch := func(q url.Values) ([]byte, error) {
		seen = append(seen, q.Get("page"))

		p, _ := strconv.Atoi(q.Get("page"))

		var data string

		for i := (p-1)*2 + 1; i <= min(p*2, 5); i++ {
			if data != "" {
				data += ","
			}

			data += fmt.Sprintf(`{"id":"e%d"}`, i)
		}

		return []byte(fmt.Sprintf(`{"data":[%s],"page":%d,"perPage":2,"totalCount":5,"pageCount":3}`, data, p)), nil
	}

	page, err := FetchAll(fetch, AuditPage{}, 100, FetchAllCap)
	if err != nil || len(page.Items) != 5 || page.TotalCount != 5 || page.Truncated {
		t.Fatalf("fetch all: %d items, total %d, truncated %v, err %v", len(page.Items), page.TotalCount, page.Truncated, err)
	}

	if fmt.Sprint(seen) != "[1 2 3]" {
		t.Fatalf("pages requested %v", seen)
	}
}
