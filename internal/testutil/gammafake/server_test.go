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

package gammafake

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/client"
)

func get(t *testing.T, s *Server, path, token string) (int, string, error) {
	t.Helper()

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, s.URL+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := s.Client().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)

	return resp.StatusCode, string(body), err
}

const modules = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules"

func TestServesRecordedFixturesByTemplate(t *testing.T) {
	s := New(t)

	status, body, err := get(t, s, modules, DefaultToken)
	if err != nil || status != 200 || !strings.Contains(body, `"aim"`) {
		t.Fatalf("modules: %d %v %.80s", status, err, body)
	}

	status, body, _ = get(t, s, "/management/v2/organizations/DEFAULT/environments/DEFAULT/apis?page=2&perPage=100", DefaultToken)
	if status != 200 || !strings.Contains(body, `"data": []`) && !strings.Contains(body, `"data":[]`) {
		t.Fatalf("v2 past-end page not served by query: %d %.120s", status, body)
	}

	status, _, _ = get(t, s, "/gamma/nowhere", DefaultToken)
	if status != 404 {
		t.Fatalf("unknown route = %d, want 404", status)
	}
}

func TestLiteralSegmentsWin(t *testing.T) {
	s := New(t)
	s.Handle(http.MethodGet, "/x/{id}", JSON(`{"which":"wild"}`))
	s.Handle(http.MethodGet, "/x/special", JSON(`{"which":"literal"}`))

	if _, body, _ := get(t, s, "/x/special", DefaultToken); !strings.Contains(body, "literal") {
		t.Fatalf("literal route lost: %s", body)
	}

	if _, body, _ := get(t, s, "/x/other", DefaultToken); !strings.Contains(body, "wild") {
		t.Fatalf("wildcard route lost: %s", body)
	}
}

func TestBadBearerIs401WithEmptyBody(t *testing.T) {
	s := New(t)

	status, body, _ := get(t, s, modules, "bogus")
	if status != 401 || body != "" {
		t.Fatalf("bad bearer: %d %q, want 401 empty", status, body)
	}
}

func TestRequestLogKeepsNoSecrets(t *testing.T) {
	s := New(t)

	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: s.URL, Token: DefaultToken, Hardened: true, Version: "t", InvocationID: "inv-1"})
	if _, err := c.Get(modules + "?a=1"); err != nil {
		t.Fatal(err)
	}

	reqs := s.Requests()
	if len(reqs) != 1 || reqs[0].String() != "GET "+modules+"?a=1" || !reqs[0].HasAuth || reqs[0].UserAgent != "gctl/t" || reqs[0].InvocationID != "inv-1" {
		t.Fatalf("log = %+v", reqs)
	}

	if len(s.MutatingRequests()) != 0 {
		t.Fatal("a GET was logged as mutating")
	}
}

func TestFaultStatusAndTimes(t *testing.T) {
	s := New(t)
	s.Fault(http.MethodGet, "/gamma/organizations/{org}/environments/{env}/modules", Fault{Status: 503, Body: []byte("down"), Times: 1})

	if status, body, _ := get(t, s, modules, DefaultToken); status != 503 || body != "down" {
		t.Fatalf("fault not applied: %d %s", status, body)
	}

	if status, _, _ := get(t, s, modules, DefaultToken); status != 200 {
		t.Fatalf("a Times=1 fault fired twice: %d", status)
	}
}

func TestFaultBodyFixture(t *testing.T) {
	s := New(t)
	s.Fault(http.MethodGet, "/gamma/organizations/{org}/environments/{env}/modules", Fault{Status: 404, BodyFixture: "auto.llm-proxy.kind-notfound"})

	if status, body, _ := get(t, s, modules, DefaultToken); status != 404 || !strings.Contains(body, "kind.notFound") {
		t.Fatalf("fixture fault: %d %s", status, body)
	}
}

func TestFaultResetTruncateDelay(t *testing.T) {
	s := New(t)

	s.Fault(http.MethodGet, "/reset", Fault{Reset: true})
	s.Fault(http.MethodGet, "/trunc", Fault{Truncate: true})
	s.Fault(http.MethodGet, "/slow", Fault{Delay: 300 * time.Millisecond, Status: 200})

	for _, p := range []string{"/reset", "/trunc"} {
		c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: s.URL, Token: DefaultToken, Hardened: true})

		var transport *client.TransportError
		if _, err := c.Get(p); !errors.As(err, &transport) {
			t.Errorf("%s: err = %v, want a transport error", p, err)
		}
	}

	start := time.Now()
	if status, _, _ := get(t, s, "/slow", DefaultToken); status != 200 || time.Since(start) < 300*time.Millisecond {
		t.Fatalf("delay fault: status %d after %s", status, time.Since(start))
	}
}
