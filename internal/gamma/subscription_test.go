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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

const keyCanary = "6f1d2c3b-4a59-4e7f-8d10-canarykeyvalue"

func TestSubscriptionKeysAreMasked(t *testing.T) {
	detail := `{"id":"s1","status":"ACCEPTED","apiKeys":[{"id":"k1","key":"` + keyCanary + `","createdAt":"2026-01-01T00:00:00Z"}]}`
	renew := `{"id":"k2","key":"` + keyCanary + `","createdAt":"2026-01-02T00:00:00Z"}`
	v2 := `{"data":[{"id":"k1","key":"` + keyCanary + `","revoked":false}],"pagination":{"totalCount":1}}`

	fake := &client.FakeClient{
		GetFunc: func(p string) ([]byte, error) {
			if strings.Contains(p, "/api-keys") {
				return []byte(v2), nil
			}

			return []byte(detail), nil
		},
		PostFunc: func(p string, _ any) ([]byte, error) {
			if strings.HasSuffix(p, "_renew") {
				return []byte(renew), nil
			}

			return []byte(detail), nil
		},
	}
	s := testService(client.NewRecordingClient(fake))

	outs := map[string]func() ([]byte, error){
		"get":    func() ([]byte, error) { return s.GetProxySubscription(MCPProxy, "a1", "s1") },
		"create": func() ([]byte, error) { return s.CreateProxySubscription(MCPProxy, "a1", "app", "p1") },
		"pause":  func() ([]byte, error) { return s.ProxySubscriptionAction(MCPProxy, "a1", "s1", SubPause, nil) },
		"renew":  func() ([]byte, error) { return s.RenewProxySubscriptionKey(LLMProxy, "a1", "s1") },
		"v2":     func() ([]byte, error) { return s.SubscriptionAPIKeys("a1", "s1") },
	}

	for name, fn := range outs {
		out, err := fn()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if strings.Contains(string(out), keyCanary) || !strings.Contains(string(out), redact.Mask) {
			t.Fatalf("%s: key not masked: %s", name, out)
		}

		if !json.Valid(out) {
			t.Fatalf("%s: invalid JSON", name)
		}
	}
}

func keysServer(body string) *client.FakeClient {
	return &client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }}
}

func TestRevealPicksTheNewestUsableKey(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	body := fmt.Sprintf(`{"data":[
		{"id":"old","key":"old-key-value-1","createdAt":"2026-01-01T00:00:00Z"},
		{"id":"new","key":"%s","createdAt":"2026-02-01T00:00:00Z"},
		{"id":"rev","key":"revoked-key-val","createdAt":"2026-03-01T00:00:00Z","revoked":true},
		{"id":"exp","key":"expired-key-val","createdAt":"2026-04-01T00:00:00Z","expired":true}]}`, keyCanary)

	rec := client.NewRecordingClient(keysServer(body))

	sec, id, err := testService(rec).RevealSubscriptionAPIKey("a1", "s1", "")
	if err != nil || id != "new" || sec.UnsafeValue() != keyCanary {
		t.Fatalf("id %s err %v", id, err)
	}

	if fmt.Sprint(sec) != "[secret]" {
		t.Fatal("a Secret rendered its value")
	}

	if got := rec.Calls()[0].String(); got != "GET /management/v2/organizations/DEFAULT/environments/DEFAULT/apis/a1/subscriptions/s1/api-keys?perPage=100" {
		t.Fatalf("route %s", got)
	}

	sec, id, err = testService(keysServer(body)).RevealSubscriptionAPIKey("a1", "s1", "old")
	if err != nil || id != "old" || sec.UnsafeValue() != "old-key-value-1" {
		t.Fatalf("by id: %s %v", id, err)
	}

	_, _, err = testService(keysServer(body)).RevealSubscriptionAPIKey("a1", "s1", "nope")
	if ce, ok := clierr.As(err); !ok || ce.Code != clierr.CodeNotFound {
		t.Fatalf("unknown key id: %v", err)
	}

	_, _, err = testService(keysServer(`{"data":[{"id":"r","key":"x-revoked-1","revoked":true}]}`)).RevealSubscriptionAPIKey("a1", "s1", "")
	if ce, ok := clierr.As(err); !ok || ce.Code != clierr.CodeNotFound {
		t.Fatalf("no usable key: %v", err)
	}
}

func TestSubscriptionRefusesUnknownActions(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{})
	s := testService(rec)

	if _, err := s.ProxySubscriptionAction(MCPProxy, "a1", "s1", "_delete", nil); err == nil {
		t.Fatal("unknown subscription action accepted")
	}

	if _, err := s.ProxySubscriptionKeyAction(MCPProxy, "a1", "s1", "k1", "_renew", nil); err == nil {
		t.Fatal("unknown key action accepted")
	}

	if len(rec.Calls()) != 0 {
		t.Fatal("calls made")
	}
}

func TestMaskKeysLeavesOtherShapesAlone(t *testing.T) {
	for _, in := range []string{``, `[]`, `{"apiKeys":"x"}`, `{"metadata":{"key":"name"}}`} {
		out, err := maskKeys([]byte(in), "apiKeys")
		if err != nil || (in != "" && !strings.Contains(string(out), strings.Trim(in, "{}")[:0])) {
			t.Fatalf("%q: %s %v", in, out, err)
		}
	}

	out, _ := maskKeys([]byte(`{"metadata":{"key":"name"}}`), "apiKeys")
	if !strings.Contains(string(out), `"key":"name"`) {
		t.Fatalf("a nested non-key-list 'key' was masked: %s", out)
	}
}
