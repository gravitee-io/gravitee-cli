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
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// fixtureFetcher serves recorded pages by the "page" query value.
func fixtureFetcher(t *testing.T, byPage map[string]string, seen *[]url.Values) Fetcher {
	t.Helper()

	return func(q url.Values) ([]byte, error) {
		*seen = append(*seen, q)

		name, ok := byPage[q.Get("page")]
		if !ok {
			t.Fatalf("unexpected page=%s", q.Get("page"))
		}

		return respond(t, name)
	}
}

func TestSpringPageSendsZeroBasedPage(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		_, body := loadFixture(t, "aim.mcp-proxies.page0")

		return body, nil
	}})

	s := testService(rec)

	page, err := s.list(s.aim().Lit("mcp-proxies"), SpringPage{}, ListOpts{Page: 1, PerPage: 10}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if q := rec.Calls()[0].Query; q != "page=0&perPage=10" {
		t.Fatalf("CLI page 1 sent %q, want page=0", q)
	}

	if page.TotalCount != 11 || page.Page != 1 {
		t.Fatalf("page = %+v", page)
	}
}

// TestFetchAllLLMPastEnd400EndsCleanly: llm-proxies answer 400
// pagination.invalid past the end; FetchAll treats it as end of data.
func TestFetchAllLLMPastEnd400EndsCleanly(t *testing.T) {
	var seen []url.Values

	fetch := fixtureFetcher(t, map[string]string{
		"0": "aim.llm-proxies.page0", "1": "aim.llm-proxies.page1", "2": "aim.llm-proxies.past-end-400",
	}, &seen)

	page, err := FetchAll(fetch, SpringPage{}, 4, FetchAllCap)
	if err != nil {
		t.Fatalf("FetchAll returned %v, want end of data", err)
	}

	if len(seen) != 3 || len(page.Items) != 6 || page.TotalCount != 9 || page.Truncated {
		t.Fatalf("calls=%d items=%d total=%d", len(seen), len(page.Items), page.TotalCount)
	}
}

func TestExplicitPagePastEndIsEmptyNotError(t *testing.T) {
	var seen []url.Values

	// Page 0 answers the total probe (review F4).
	fetch := fixtureFetcher(t, map[string]string{"8": "aim.llm-proxies.past-end-400", "0": "aim.llm-proxies.page0"}, &seen)

	page, err := ListPage(fetch, SpringPage{}, 9, 4)
	if err != nil || len(page.Items) != 0 || page.Items == nil || page.TotalCount != 9 {
		t.Fatalf("past-end page = %+v, %v; want empty data, the total and no error", page, err)
	}
}

func TestFetchAllEmptyPageStops(t *testing.T) {
	var seen []url.Values

	fetch := fixtureFetcher(t, map[string]string{"0": "aim.mcp-proxies.page0", "1": "aim.mcp-proxies.past-end"}, &seen)

	page, err := FetchAll(fetch, SpringPage{}, 10, FetchAllCap)
	if err != nil || len(seen) != 2 || len(page.Items) != 3 {
		t.Fatalf("calls=%d items=%d err=%v", len(seen), len(page.Items), err)
	}
}

func TestAuthzNeverSendsPageZero(t *testing.T) {
	var seen []url.Values

	fetch := fixtureFetcher(t, map[string]string{"1": "authz.policies.page1", "2": "authz.policies.past-end"}, &seen)

	if _, err := FetchAll(fetch, AuthzPage{}, 10, FetchAllCap); err != nil {
		t.Fatal(err)
	}

	if _, err := ListPage(fetch, AuthzPage{}, 0, 10); err != nil {
		t.Fatal(err)
	}

	for _, q := range seen {
		if q.Get("page") == "0" {
			t.Fatal("authz request sent page=0 (the server answers 400)")
		}
	}
}

// cappedServer has total items and silently caps the page size at limit,
// like catalog/items (05 F10).
func cappedServer(total, limit int, calls *int) Fetcher {
	return func(q url.Values) ([]byte, error) {
		*calls++

		page, _ := strconv.Atoi(q.Get("page"))
		perPage, _ := strconv.Atoi(q.Get("perPage"))
		perPage = min(perPage, limit)

		var items []string

		for i := (page - 1) * perPage; i < min(page*perPage, total); i++ {
			items = append(items, fmt.Sprintf(`{"id":"i%d"}`, i))
		}

		return []byte(fmt.Sprintf(`{"data":[%s],"pagination":{"page":%d,"perPage":%d,"totalCount":%d}}`,
			strings.Join(items, ","), page, perPage, total)), nil
	}
}

// TestFetchAllAdvancesByServerReportedPageSize kills the F10 mutant that
// derives the page count from the requested page size.
func TestFetchAllAdvancesByServerReportedPageSize(t *testing.T) {
	calls := 0

	page, err := FetchAll(cappedServer(500, 200, &calls), AIMPage{}, 1000, FetchAllCap)
	if err != nil {
		t.Fatal(err)
	}

	if len(page.Items) != 500 || calls != 3 {
		t.Fatalf("items=%d calls=%d, want 500 items in 3 calls of 200", len(page.Items), calls)
	}

	_, body := loadFixture(t, "aim.catalog.items.cap")
	if _, total, reported, err := (AIMPage{}).Decode(body); err != nil || total != 137 || reported != 200 {
		t.Fatalf("recorded cap fixture: total=%d perPage=%d err=%v", total, reported, err)
	}
}

func TestFetchAllTruncatesAtCap(t *testing.T) {
	calls := 0

	page, err := FetchAll(cappedServer(30, 10, &calls), AIMPage{}, 10, 25)
	if err != nil || !page.Truncated || len(page.Items) != 25 {
		t.Fatalf("truncated=%v items=%d err=%v", page.Truncated, len(page.Items), err)
	}
}

func TestFetchAllPropagatesRealErrors(t *testing.T) {
	fetch := func(url.Values) ([]byte, error) { return respond(t, "modules.bogus-bearer") }
	if _, err := FetchAll(fetch, AIMPage{}, 10, FetchAllCap); err == nil {
		t.Fatal("a 401 must not be swallowed as end of data")
	}
}

func TestAdaptersDecodeRecordedEnvelopes(t *testing.T) {
	tests := []struct {
		a       Adapter
		fixture string
		total   int
	}{
		{V2Page{}, "v2.apis.page1", 36},
		{AuthzPage{}, "authz.policies.page1", 16},
		{AIMPage{}, "aim.providers", 1},
		{SpringPage{}, "aim.a2a-proxies.page0", 3},
		{BareArray{}, "authz.pdps", 1},
	}

	for _, tt := range tests {
		_, body := loadFixture(t, tt.fixture)

		items, total, _, err := tt.a.Decode(body)
		if err != nil || total != tt.total || len(items) == 0 {
			t.Errorf("%s: total=%d items=%d err=%v, want total %d", tt.fixture, total, len(items), err, tt.total)
		}
	}

	var seen []url.Values

	page, err := FetchAll(fixtureFetcher(t, map[string]string{"": "authz.pdps"}, &seen), BareArray{}, 10, FetchAllCap)
	if err != nil || len(seen) != 1 || page.TotalCount != 1 {
		t.Fatalf("bare array: calls=%d page=%+v err=%v", len(seen), page, err)
	}
}

func TestListRedactsItems(t *testing.T) {
	s := testService(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		return []byte(`{"data":[{"id":"a","token":"plain-secret-value"}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`), nil
	}})

	page, err := s.list(s.aim().Lit("catalog", "items"), AIMPage{}, ListOpts{Page: 1, PerPage: 10}, url.Values{"kind": {"agent"}})
	if err != nil {
		t.Fatal(err)
	}

	var item map[string]string
	_ = json.Unmarshal(page.Items[0], &item)

	if item["token"] != "********" {
		t.Fatalf("list item not redacted: %v", item)
	}
}

// llmServer emulates the live 4.14.3 llm-proxies list (05 Q5): 0-based
// pages, pageElements = the items on this page, and 400 pagination.invalid
// past the end.
func llmServer(total int, calls *int) Fetcher {
	return func(q url.Values) ([]byte, error) {
		*calls++

		page, _ := strconv.Atoi(q.Get("page"))
		perPage, _ := strconv.Atoi(q.Get("perPage"))

		if page*perPage >= total && (page != 0 || total != 0) {
			return nil, client.MapHTTPError(400, []byte(`{"httpStatus":400,"message":"page out of range","technicalCode":"pagination.invalid"}`))
		}

		var items []string
		for i := page * perPage; i < min((page+1)*perPage, total); i++ {
			items = append(items, fmt.Sprintf(`{"id":"l%d"}`, i))
		}

		return []byte(fmt.Sprintf(`{"content":[%s],"pageElements":%d,"pageNumber":%d,"totalElements":%d}`,
			strings.Join(items, ","), len(items), page+1, total)), nil
	}
}

// Review F5: FetchAll stops once it holds the reported total. On an
// llm-shaped surface (last page partial, past the end a 400) that is exactly
// ceil(total/perPage) requests, never one more that ends in a 400.
func TestFetchAllStopsAtTheTotalOnLLMSemantics(t *testing.T) {
	for _, tc := range []struct{ total, perPage, wantCalls int }{{9, 4, 3}, {8, 4, 2}, {1, 4, 1}, {13, 5, 3}} {
		calls := 0

		page, err := FetchAll(llmServer(tc.total, &calls), SpringPage{}, tc.perPage, FetchAllCap)
		if err != nil || len(page.Items) != tc.total || page.TotalCount != tc.total || page.Truncated {
			t.Fatalf("total %d: items=%d total=%d truncated=%v err=%v", tc.total, len(page.Items), page.TotalCount, page.Truncated, err)
		}

		if calls != tc.wantCalls {
			t.Errorf("total %d per page %d: %d requests, want %d", tc.total, tc.perPage, calls, tc.wantCalls)
		}
	}
}

// Review F3: a collection of exactly the cap is complete, not truncated;
// one more item is truncated.
func TestFetchAllAtExactlyTheCapIsNotTruncated(t *testing.T) {
	calls := 0

	page, err := FetchAll(cappedServer(300, 100, &calls), AIMPage{}, 100, 300)
	if err != nil || page.Truncated || len(page.Items) != 300 || page.TotalCount != 300 {
		t.Fatalf("total=cap: truncated=%v items=%d total=%d err=%v", page.Truncated, len(page.Items), page.TotalCount, err)
	}

	page, err = FetchAll(cappedServer(301, 100, &calls), AIMPage{}, 100, 300)
	if err != nil || !page.Truncated || len(page.Items) != 300 {
		t.Fatalf("total=cap+1: truncated=%v items=%d err=%v", page.Truncated, len(page.Items), err)
	}
}

// Review F4: an explicit llm page past the end reports the real total (as mcp
// does), not 0.
func TestExplicitLLMPagePastEndKeepsTheTotal(t *testing.T) {
	calls := 0

	page, err := ListPage(llmServer(9, &calls), SpringPage{}, 4, 4)
	if err != nil || len(page.Items) != 0 || page.TotalCount != 9 {
		t.Fatalf("past-end llm page: items=%d total=%d err=%v; want 0 items of 9", len(page.Items), page.TotalCount, err)
	}

	failing := func(url.Values) ([]byte, error) {
		return nil, client.MapHTTPError(400, []byte(`{"httpStatus":400,"message":"x","technicalCode":"pagination.invalid"}`))
	}

	if page, err = ListPage(failing, SpringPage{}, 4, 4); err != nil || page.TotalCount != 0 || page.Items == nil {
		t.Fatalf("probe failure: %+v %v; want an empty page with total 0", page, err)
	}
}

// synthPages serves AIM-style pages of the given sizes with a fixed
// reported total and page size, and counts the calls.
func synthPages(sizes []int, total, reportedPerPage int, calls *int) Fetcher {
	return func(q url.Values) ([]byte, error) {
		*calls++

		p, _ := strconv.Atoi(q.Get("page"))

		n := 0
		if p >= 1 && p <= len(sizes) {
			n = sizes[p-1]
		}

		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"id":"p%d-%d"}`, p, i)
		}

		return []byte(fmt.Sprintf(`{"data":[%s],"pagination":{"perPage":%d,"totalCount":%d}}`,
			strings.Join(items, ","), reportedPerPage, total)), nil
	}
}

// Review V-06 (mutation survivor 1): a paged surface that reports no total
// and reaches the limit cannot tell whether items were left behind, so the
// result is Truncated, even with exactly limit items.
func TestFetchAllNoTotalAtLimitIsTruncated(t *testing.T) {
	calls := 0

	page, err := FetchAll(synthPages([]int{2, 2, 2}, 0, 2, &calls), AIMPage{}, 2, 4)
	if err != nil || len(page.Items) != 4 || !page.Truncated || calls != 2 {
		t.Fatalf("items=%d truncated=%v calls=%d err=%v; want 4, true, 2", len(page.Items), page.Truncated, calls, err)
	}

	// A bare array has everything at once: limit items are complete.
	bare := func(url.Values) ([]byte, error) { return []byte(`[{"id":"a"},{"id":"b"}]`), nil }

	page, err = FetchAll(bare, BareArray{}, 2, 2)
	if err != nil || len(page.Items) != 2 || page.Truncated {
		t.Fatalf("bare array: items=%d truncated=%v err=%v", len(page.Items), page.Truncated, err)
	}
}

// Review V-06 (mutation survivor 2): when the server caps the page size and
// its total over-counts, FetchAll stops after the page count derived from
// the total and the server-reported size, without asking for one more page.
func TestFetchAllPageCountStopSavesARequest(t *testing.T) {
	calls := 0

	// Asked for 100 per page, the server sends 2 and reports perPage 2 and a
	// total of 6, but the third page has only 1 item.
	page, err := FetchAll(synthPages([]int{2, 2, 1, 1}, 6, 2, &calls), AIMPage{}, 100, FetchAllCap)
	if err != nil || calls != 3 || len(page.Items) != 5 || page.Truncated {
		t.Fatalf("calls=%d items=%d truncated=%v err=%v; want 3 calls and 5 items", calls, len(page.Items), page.Truncated, err)
	}
}
