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

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const storedAPI = `{"id":"api-1","name":"weather","description":"old",
"endpointGroups":[{"name":"default","endpoints":[
  {"name":"a","configuration":{"target":"https://a.example.com","headers":[{"name":"Authorization","value":"Bearer stored-a-secret-value"}]}},
  {"name":"b","configuration":{"target":"https://b.example.com","apiKey":"stored-b-secret-value"}}]}],
"resources":[{"name":"oauth","configuration":{"clientSecret":"stored-oauth-secret"}}]}`

func decode(t *testing.T, s string) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}

	return m
}

// A get saved from the redacted output, with another description and the
// endpoints reordered: every masked value gets the stored one of the same
// named entry.
func TestKeepMaskedRestoresByName(t *testing.T) {
	doc := decode(t, `{"id":"api-1","name":"weather","description":"new",
"endpointGroups":[{"name":"default","endpoints":[
  {"name":"b","configuration":{"target":"https://b.example.com","apiKey":"********"}},
  {"name":"a","configuration":{"target":"https://a.example.com","headers":[{"name":"Authorization","value":"********"}]}}]}],
"resources":[{"name":"oauth","configuration":{"clientSecret":"********"}}]}`)

	restored, err := keepMasked(doc, decode(t, storedAPI))
	if err != nil {
		t.Fatal(err)
	}

	raw, _ := json.Marshal(doc)
	for _, want := range []string{"stored-a-secret-value", "stored-b-secret-value", "stored-oauth-secret", `"description":"new"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s missing: %s", want, raw)
		}
	}

	if strings.Contains(string(raw), "********") || len(restored) != 3 {
		t.Fatalf("restored %v: %s", restored, raw)
	}

	// b's key went to b, not to a.
	var got struct {
		EndpointGroups []struct {
			Endpoints []struct {
				Configuration map[string]any `json:"configuration"`
			} `json:"endpoints"`
		} `json:"endpointGroups"`
	}

	_ = json.Unmarshal(raw, &got)

	if got.EndpointGroups[0].Endpoints[0].Configuration["apiKey"] != "stored-b-secret-value" {
		t.Fatalf("b = %v", got.EndpointGroups[0].Endpoints[0])
	}
}

// A masked value whose target changed, with no stored counterpart, or
// under a masked map key is refused (exit 2).
func TestKeepMaskedRefusals(t *testing.T) {
	for name, in := range map[string]string{
		"target changed":        `{"endpointGroups":[{"name":"default","endpoints":[{"name":"b","configuration":{"target":"https://evil.example.com","apiKey":"********"}}]}]}`,
		"no counterpart":        `{"endpointGroups":[{"name":"default","endpoints":[{"name":"c","configuration":{"target":"https://c.example.com","apiKey":"********"}}]}]}`,
		"masked key":            `{"resources":[{"name":"oauth","configuration":{"********-1":"x"}}]}`,
		"unnamed, other length": `{"flows":[{"x":1},{"y":"********"}]}`,
	} {
		_, err := keepMasked(decode(t, in), decode(t, storedAPI+``))

		ce, ok := clierr.As(err)
		if !ok || ce.Code != clierr.CodeUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// apim api update with a masked get: the PUT carries the stored value,
// stderr names what was kept, stdout never shows the secret.
func TestUpdateKeepsTheStoredValueOfAMaskedField(t *testing.T) {
	var put string

	fake := &client.FakeClient{
		GetFunc: func(string) ([]byte, error) { return []byte(storedAPI), nil },
		PutFunc: func(_ string, body any) ([]byte, error) {
			raw, _ := json.Marshal(body)
			put = string(raw)

			return []byte(`{"id":"api-1","name":"weather"}`), nil
		},
	}
	tc := testutil.NewFactory(fake)
	errOut := tc.Factory.IOStreams.Err

	file := writeTempJSON(t, `{"id":"api-1","name":"weather","description":"new",
"resources":[{"name":"oauth","configuration":{"clientSecret":"********"}}]}`)

	err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", file)
	testutil.AssertNoError(t, err)

	if !strings.Contains(put, "stored-oauth-secret") || strings.Contains(put, "********") {
		t.Fatalf("PUT body %s", put)
	}

	if strings.Contains(tc.Out.String(), "stored-oauth-secret") {
		t.Fatal("the secret reached stdout")
	}

	if s, ok := errOut.(interface{ String() string }); ok && !strings.Contains(s.String(), "kept the stored value of 1 masked field(s)") {
		t.Fatalf("stderr %q", s.String())
	}
}

// The export envelope form still refuses masked values (exit 2, no call).
func TestUpdateEnvelopeWithAMaskIsRefused(t *testing.T) {
	calls := 0
	fake := &client.FakeClient{
		GetFunc: func(string) ([]byte, error) { calls++; return []byte(storedAPI), nil },
		PutFunc: func(string, any) ([]byte, error) { calls++; return []byte(`{}`), nil },
	}
	tc := testutil.NewFactory(fake)

	file := writeTempJSON(t, `{"api":{"name":"weather","resources":[{"name":"oauth","configuration":{"clientSecret":"********"}}]},"plans":[]}`)

	err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", file)

	ce, ok := clierr.As(err)
	if !ok || ce.Code != clierr.CodeUsage || calls != 0 {
		t.Fatalf("err %v calls %d", err, calls)
	}
}
