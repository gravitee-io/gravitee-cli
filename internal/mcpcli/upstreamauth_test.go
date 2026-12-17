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

package mcpcli

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

func TestCheckUpstreamAuth(t *testing.T) {
	for _, ok := range []map[string]any{
		{"type": "none"}, {"type": "passthrough"}, {"type": "bearer", "token": "t"},
		{"type": "api-key", "apiKey": "k"}, {"type": "api-key", "apiKey": "k", "apiKeyHeader": "X-K"},
		{"type": "basic", "username": "u", "password": "p"},
		{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c", "scopes": []any{}},
	} {
		if err := CheckUpstreamAuth(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}

	for _, bad := range []map[string]any{
		{}, {"type": "bogus"}, {"type": "bearer"}, {"type": "bearer", "token": ""}, {"type": "bearer", "token": "t", "apiKeyHeader": "X"},
		{"type": "basic", "username": "u"}, {"type": "basic", "username": "u", "password": true},
		{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t"},
		{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c", "scopes": []any{""}},
		{"type": "passthrough", "token": "t"},
	} {
		if err := CheckUpstreamAuth(bad); clierr.Classify(err).Code != clierr.CodeUsage {
			t.Errorf("%v: %v, want a usage error", bad, err)
		}
	}

	if got := strings.Join(UpstreamAuthTypes(), ","); got != "api-key,basic,bearer,elicitation-oauth,none,passthrough" {
		t.Fatalf("types = %s", got)
	}
}

func TestUpstreamAuthDiff(t *testing.T) {
	oauth := map[string]any{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c",
		"clientSecret": "s", "scopes": []any{"read"}}

	for name, tc := range map[string]struct {
		sent, stored map[string]any
		want         string
	}{
		"same":                {oauth, map[string]any{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c", "clientSecret": "********", "scopes": []any{"read"}, "apiKeyHeader": "X-API-Key"}, ""},
		"masked non-secret":   {map[string]any{"type": "basic", "username": "u", "password": "p"}, map[string]any{"type": "basic", "username": "********", "password": "********"}, ""},
		"other scopes":        {oauth, map[string]any{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c", "clientSecret": "x", "scopes": []any{}}, "scopes"},
		"no secret stored":    {map[string]any{"type": "bearer", "token": "t"}, map[string]any{"type": "bearer"}, "no token"},
		"empty secret stored": {map[string]any{"type": "bearer", "token": "t"}, map[string]any{"type": "bearer", "token": ""}, "no token"},
		"other type":          {map[string]any{"type": "bearer", "token": "t"}, map[string]any{"type": "basic"}, "type basic"},
		"none absent":         {map[string]any{"type": "none"}, nil, ""},
		"go slice":            {map[string]any{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c", "scopes": []string{"r"}}, map[string]any{"type": "elicitation-oauth", "authorizeUrl": "a", "tokenUrl": "t", "clientId": "c", "scopes": []any{"r"}}, ""},
		"other header":        {map[string]any{"type": "api-key", "apiKey": "k", "apiKeyHeader": "X-A"}, map[string]any{"type": "api-key", "apiKey": "k", "apiKeyHeader": "X-B"}, "apiKeyHeader"},
	} {
		if got := UpstreamAuthDiff(tc.sent, tc.stored); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// PatchDiff names the first sent key a read-back does not show: a dropped or
// changed value; a credential key only needs to be present (masked); a masked
// value is not compared.
func TestPatchDiff(t *testing.T) {
	for name, tc := range map[string]struct {
		sent, stored map[string]any
		want         string
	}{
		"equal":              {map[string]any{"a": "x", "n": float64(1)}, map[string]any{"a": "x", "n": float64(1), "z": 1}, ""},
		"dropped":            {map[string]any{"a": "x", "b": "y"}, map[string]any{"a": "x"}, "b"},
		"changed":            {map[string]any{"a": "x"}, map[string]any{"a": "w"}, "a"},
		"first sorted":       {map[string]any{"z": 1, "c": 1}, map[string]any{}, "c"},
		"list of strings":    {map[string]any{"v": []string{"a"}}, map[string]any{"v": []any{"a"}}, ""},
		"credential masked":  {map[string]any{"authHeaderValue": "s"}, map[string]any{"authHeaderValue": redact.Mask}, ""},
		"credential missing": {map[string]any{"authHeaderValue": "s"}, map[string]any{}, "authHeaderValue"},
		"credential cleared": {map[string]any{"authHeaderValue": ""}, map[string]any{}, ""},
		"masked other key":   {map[string]any{"note": "x"}, map[string]any{"note": redact.Mask}, ""},
		"nil stored map":     {map[string]any{"a": "x"}, nil, "a"},
	} {
		if got := PatchDiff(tc.sent, tc.stored); got != tc.want {
			t.Errorf("%s: PatchDiff = %q, want %q", name, got, tc.want)
		}
	}
}

// FB-36: which credentials end up in the studio's API definition.
func TestUpstreamAuthHasSecret(t *testing.T) {
	for auth, want := range map[string]bool{
		`{"type":"none"}`:                                 false,
		`{"type":"passthrough"}`:                          false,
		`{"type":"bearer","token":"t"}`:                   true,
		`{"type":"api-key","apiKey":"k"}`:                 true,
		`{"type":"basic","username":"u","password":"p"}`:  true,
		`{"type":"elicitation-oauth","clientId":"c"}`:     false,
		`{"type":"elicitation-oauth","clientSecret":"s"}`: true,
		`{"type":"unknown","token":"t"}`:                  false,
	} {
		var m map[string]any
		if err := json.Unmarshal([]byte(auth), &m); err != nil {
			t.Fatal(err)
		}

		if got := UpstreamAuthHasSecret(m); got != want {
			t.Fatalf("%s: %v, want %v", auth, got, want)
		}
	}
}
