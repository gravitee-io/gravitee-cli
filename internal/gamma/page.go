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
	"errors"
	"net/url"
	"strconv"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

// Pagination differs on every surface (01 §2.3, VERIFIED live). The CLI is
// always 1-based; each adapter converts.

// Page is a normalised (1-based) page of redacted items.
type Page struct {
	Items      []json.RawMessage
	Page       int
	PerPage    int
	TotalCount int
	Truncated  bool
}

// Adapter converts a CLI page request and decodes one surface's envelope.
type Adapter interface {
	// Query returns the query parameters for a 1-based CLI page.
	Query(cliPage, perPage int) url.Values
	// Decode returns the items, the total and the page size the server
	// reports (0 when it reports none).
	Decode(body []byte) (items []json.RawMessage, total, reportedPerPage int, err error)
	// Paged is false for bare-array surfaces, which return everything at once.
	Paged() bool
}

// Fetcher performs one GET with the given paging query.
type Fetcher func(q url.Values) ([]byte, error)

func pageQuery(page, perPage int) url.Values {
	return url.Values{"page": {strconv.Itoa(page)}, "perPage": {strconv.Itoa(perPage)}}
}

// AIMPage: AIM catalog, providers, agents. 1-based request, {data,pagination}.
type AIMPage struct{}

// Query implements Adapter.
func (AIMPage) Query(p, n int) url.Values { return pageQuery(p, n) }

// Paged implements Adapter.
func (AIMPage) Paged() bool { return true }

// Decode implements Adapter.
func (AIMPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Data       []json.RawMessage `json:"data"`
		Pagination struct {
			PerPage    int `json:"perPage"`
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	err := decode(body, &env)

	return env.Data, env.Pagination.TotalCount, env.Pagination.PerPage, err
}

// AuthzPage: authz policies and entities. 1-based; page=0 is a 400, so the
// adapter never sends it. {data,total,page,perPage}.
type AuthzPage struct{}

// Query implements Adapter.
func (AuthzPage) Query(p, n int) url.Values { return pageQuery(max(p, 1), n) }

// Paged implements Adapter.
func (AuthzPage) Paged() bool { return true }

// Decode implements Adapter.
func (AuthzPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Data    []json.RawMessage `json:"data"`
		Total   int               `json:"total"`
		PerPage int               `json:"perPage"`
	}

	err := decode(body, &env)

	return env.Data, env.Total, env.PerPage, err
}

// SpringPage: AIM mcp-proxies, a2a-proxies and llm-proxies. 0-based request;
// {content,pageElements,pageNumber,totalElements}. The reported pageNumber is
// ignored: it is 0-based on mcp and 1-based on llm.
type SpringPage struct{}

// Query implements Adapter.
func (SpringPage) Query(p, n int) url.Values { return pageQuery(p-1, n) }

// Paged implements Adapter.
func (SpringPage) Paged() bool { return true }

// Decode implements Adapter.
func (SpringPage) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Content       []json.RawMessage `json:"content"`
		TotalElements int               `json:"totalElements"`
		PageElements  int               `json:"pageElements"`
	}

	err := decode(body, &env)

	return env.Content, env.TotalElements, env.PageElements, err
}

// BareArray: authz pdps, AIM applications, edge agents. No paging.
type BareArray struct{}

// Query implements Adapter.
func (BareArray) Query(int, int) url.Values { return url.Values{} }

// Paged implements Adapter.
func (BareArray) Paged() bool { return false }

// Decode implements Adapter.
func (BareArray) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var items []json.RawMessage

	err := decode(body, &items)

	return items, len(items), len(items), err
}

// V2Page: management v2. 1-based; {data,pagination{…pageCount…},links}.
type V2Page struct{}

// Query implements Adapter.
func (V2Page) Query(p, n int) url.Values { return pageQuery(p, n) }

// Paged implements Adapter.
func (V2Page) Paged() bool { return true }

// Decode implements Adapter.
func (V2Page) Decode(body []byte) ([]json.RawMessage, int, int, error) {
	var env struct {
		Data       []json.RawMessage `json:"data"`
		Pagination struct {
			PerPage    int `json:"perPage"`
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	err := decode(body, &env)

	return env.Data, env.Pagination.TotalCount, env.Pagination.PerPage, err
}

// FetchAllPerPage is the page size FetchAll requests.
const FetchAllPerPage = 100

// FetchAllCap stops FetchAll and sets Truncated.
const FetchAllCap = 10000

// isPaginationInvalid reports the llm-proxies past-the-end 400.
func isPaginationInvalid(err error) bool {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 400 {
		return false
	}

	return clierr.Classify(err).TechnicalCode == clierr.TechPaginationInvalid
}

// ListPage fetches one explicit CLI page. A 400 pagination.invalid past the
// end returns an empty page (exit 0, 05 Q5), like every other surface.
//
// That 400 carries no total, while mcp past the end still reports it. So
// that agents never read "0 items in total" from an empty past-the-end page
// (review F4), ListPage then asks for page 1 with one item per page and
// reports that total. When the probe fails too, TotalCount is 0, as before.
func ListPage(fetch Fetcher, a Adapter, cliPage, perPage int) (Page, error) {
	body, err := fetch(a.Query(cliPage, perPage))
	if err != nil {
		if isPaginationInvalid(err) {
			return Page{Items: []json.RawMessage{}, Page: cliPage, PerPage: perPage, TotalCount: probeTotal(fetch, a)}, nil
		}

		return Page{}, err
	}

	items, total, _, err := a.Decode(body)
	if err != nil {
		return Page{}, err
	}

	if !a.Paged() {
		return Page{Items: items, Page: 1, PerPage: len(items), TotalCount: total}, nil
	}

	return Page{Items: nonNil(items), Page: cliPage, PerPage: perPage, TotalCount: total}, nil
}

// probeTotal fetches the smallest first page and returns the total the
// server reports, or 0.
func probeTotal(fetch Fetcher, a Adapter) int {
	body, err := fetch(a.Query(1, 1))
	if err != nil {
		return 0
	}

	_, total, _, err := a.Decode(body)
	if err != nil {
		return 0
	}

	return total
}

// FetchAll collects every page. It stops when it has the reported total, on an
// empty page, on 400 pagination.invalid, or when the page count derived from
// the total and the SERVER-REPORTED page size is reached (a server may cap the
// page size silently, 05 F10). At limit it truncates; Truncated is set only
// when items were left behind: more than limit fetched, a total above limit,
// or no total to tell (review F3: exactly limit items of a total of limit is
// complete).
func FetchAll(fetch Fetcher, a Adapter, perPage, limit int) (Page, error) {
	var all []json.RawMessage

	total := 0
	truncated := false

	for page := 1; ; page++ {
		body, err := fetch(a.Query(page, perPage))
		if err != nil {
			if isPaginationInvalid(err) {
				break
			}

			return Page{}, err
		}

		items, t, reported, err := a.Decode(body)
		if err != nil {
			return Page{}, err
		}

		total = t
		all = append(all, items...)

		if len(all) >= limit {
			truncated = len(all) > limit || total > limit || (total <= 0 && a.Paged())
			all = all[:limit]

			break
		}

		if lastPage(a, page, len(all), len(items), total, reported) {
			break
		}
	}

	return Page{Items: nonNil(all), Page: 1, PerPage: len(all), TotalCount: max(total, len(all)), Truncated: truncated}, nil
}

// lastPage reports whether FetchAll has every item after page: a bare array,
// an empty page, the reported total reached, or the page count derived from
// the total and the server-reported page size (05 F10) reached.
func lastPage(a Adapter, page, have, got, total, reported int) bool {
	if !a.Paged() || got == 0 || (total > 0 && have >= total) {
		return true
	}

	size := reported
	if size <= 0 {
		size = got
	}

	return total > 0 && page >= (total+size-1)/size
}

func nonNil(items []json.RawMessage) []json.RawMessage {
	if items == nil {
		return []json.RawMessage{}
	}

	return items
}

// ListOpts selects one page or every page.
type ListOpts struct {
	Page    int
	PerPage int
	All     bool
}

// list runs ListPage or FetchAll against a path. extra holds non-paging query
// parameters (filters). The response is redacted before decoding.
func (s *service) list(base *client.PathBuilder, a Adapter, opts ListOpts, extra url.Values) (Page, error) {
	path, err := base.Build()
	if err != nil {
		return Page{}, err
	}

	fetch := func(q url.Values) ([]byte, error) {
		for k, v := range extra {
			q[k] = v
		}

		p := path
		if enc := q.Encode(); enc != "" {
			p += "?" + enc
		}

		return s.get(p, nil)
	}

	if opts.All {
		return FetchAll(fetch, a, FetchAllPerPage, FetchAllCap)
	}

	return ListPage(fetch, a, max(opts.Page, 1), max(opts.PerPage, 1))
}
