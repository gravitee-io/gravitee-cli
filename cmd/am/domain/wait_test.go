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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

func TestWaitDomain(t *testing.T) {
	t.Run("waits until the gateway serves discovery", func(t *testing.T) {
		var calls atomic.Int32
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/my-hrid/oidc/.well-known/openid-configuration" {
				t.Errorf("unexpected gateway path: %s", r.URL.Path)
			}
			if calls.Add(1) < 3 {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{}`))
		}))
		defer gw.Close()

		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				return json.Marshal(map[string]any{"id": "dom-1", "hrid": "my-hrid", "path": "/my-hrid"})
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--for", "serving", "--gateway", gw.URL, "--interval", "1ms")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "serving")
		if calls.Load() != 3 {
			t.Errorf("expected 3 gateway calls, got %d", calls.Load())
		}
	})

	t.Run("waits until the domain returns 404", func(t *testing.T) {
		calls := 0
		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				calls++
				if calls < 2 {
					return json.Marshal(map[string]any{"id": "dom-1"})
				}
				return nil, client.MapHTTPError(404, nil)
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--for", "deleted", "--interval", "1ms")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "deleted")
	})

	t.Run("fails after the timeout", func(t *testing.T) {
		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				return json.Marshal(map[string]any{"id": "dom-1"})
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--for", "deleted", "--interval", "5ms", "--timeout", "20ms")

		testutil.AssertErrorContains(t, err, "is not deleted after")
		testutil.AssertErrorContains(t, err, "last check: the domain still exists")
	})

	t.Run("rejects an interval that is not positive", func(t *testing.T) {
		tc := testutil.NewFactory(&client.FakeClient{})

		err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--for", "deleted", "--interval", "0s")

		testutil.AssertErrorContains(t, err, "--interval must be greater than 0")
	})

	t.Run("checks a vhost domain with its virtual host", func(t *testing.T) {
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "auth.example.com" || r.URL.Path != "/oidc/.well-known/openid-configuration" {
				t.Errorf("unexpected request: host %s, path %s", r.Host, r.URL.Path)
			}
			_, _ = w.Write([]byte(`{}`))
		}))
		defer gw.Close()

		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				return json.Marshal(map[string]any{"id": "dom-1", "hrid": "h", "path": "/h", "vhostMode": true,
					"vhosts": []map[string]any{{"host": "auth.example.com", "path": "/"}}})
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--for", "serving", "--gateway", gw.URL, "--interval", "1ms")

		testutil.AssertNoError(t, err)
	})

	t.Run("returns other API errors", func(t *testing.T) {
		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				return nil, client.MapHTTPError(403, nil)
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newWaitCmd(tc.Factory), "dom-1", "--for", "deleted", "--interval", "1ms")

		testutil.AssertErrorContains(t, err, "access denied")
	})
}
