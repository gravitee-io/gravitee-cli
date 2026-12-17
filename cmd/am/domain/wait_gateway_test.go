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

package domain

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

// FB-29: --gateway-url is the gateway; without it (and without AM_GATEWAY)
// the entrypoint is probed, said on stderr, and a timeout names the fix.
func TestWaitGatewayURLSource(t *testing.T) {
	t.Setenv("AM_GATEWAY", "")

	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer gw.Close()

	domain := func(_ string) ([]byte, error) {
		return json.Marshal(map[string]any{"id": "dom-1", "hrid": "h", "path": "/h"})
	}

	tc := testutil.NewFactory(&client.FakeClient{GetFunc: domain})
	if err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--gateway-url", gw.URL, "--interval", "1ms"); err != nil {
		t.Fatal(err)
	}

	if eb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer); strings.Contains(eb.String(), "Probing") {
		t.Fatalf("flag given, stderr = %q", eb.String())
	}

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer dead.Close()

	fake := &client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		if strings.Contains(p, "entrypoints") {
			return json.Marshal([]map[string]any{{"url": dead.URL}})
		}

		return domain(p)
	}}

	tc = testutil.NewFactory(fake)
	err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--interval", "5ms", "--timeout", "20ms")

	eb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	if err == nil || !strings.Contains(err.Error(), "--gateway-url") || !strings.Contains(eb.String(), "Probing "+dead.URL) {
		t.Fatalf("err = %v, stderr = %q", err, eb.String())
	}
}

// gctl-ro has domain wait with --for.
func TestROHasDomainWait(t *testing.T) {
	root := NewDomainCmdRO(testutil.NewFactory(nil).Factory)

	c, _, err := root.Find([]string{"wait"})
	if err != nil || c.Name() != "wait" || c.Flags().Lookup("for") == nil || c.Flags().Lookup("gateway-url") == nil {
		t.Fatalf("wait: %v", err)
	}
}
