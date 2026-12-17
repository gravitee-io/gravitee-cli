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

package cmdutil

import (
	"bytes"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

// Regression: a reverse-proxy path prefix in front of /management (AM served
// at https://host/am) used to be dropped, so every request hit the proxy's
// root and got its 404.
func TestParseLoginURLKeepsPathPrefix(t *testing.T) {
	tests := []struct {
		name, in                   string
		wantBase, wantOrg, wantEnv string
		wantDropped                string
	}{
		{
			name:     "prefix alone",
			in:       "https://host/am",
			wantBase: "https://host/am",
		},
		{
			name:     "prefix with trailing slash",
			in:       "https://host/am/",
			wantBase: "https://host/am",
		},
		{
			name:     "nested prefix",
			in:       "https://host:8443/gw/am",
			wantBase: "https://host:8443/gw/am",
		},
		{
			name:        "prefix with a pasted management path",
			in:          "https://host/am/management/organizations/DEFAULT/environments/DEFAULT/domains",
			wantBase:    "https://host/am",
			wantOrg:     "DEFAULT",
			wantEnv:     "DEFAULT",
			wantDropped: "/management/organizations/DEFAULT/environments/DEFAULT/domains",
		},
		{
			name:        "management root only",
			in:          "https://host/apim/management",
			wantBase:    "https://host/apim",
			wantDropped: "/management",
		},
		{
			name:        "management v2 path keeps the prefix",
			in:          "https://host/apim/management/v2/environments/DEFAULT/apis",
			wantBase:    "https://host/apim",
			wantDropped: "/management/v2/environments/DEFAULT/apis",
		},
		{
			name:     "a segment that only starts with management is a prefix",
			in:       "https://host/management-proxy",
			wantBase: "https://host/management-proxy",
		},
		{
			name:     "query and fragment are dropped but not reported as text",
			in:       "https://host/am?x=1#frag",
			wantBase: "https://host/am",
		},
		{
			name:        "APIM console URL is no prefix (review V15-1)",
			in:          "https://apim.example.com/console/",
			wantBase:    "https://apim.example.com",
			wantDropped: "/console",
		},
		{
			name:        "AM UI URL is no prefix (review V15-1)",
			in:          "https://am.example.com/am/ui/",
			wantBase:    "https://am.example.com",
			wantDropped: "/am/ui",
		},
		{
			name:        "deep console route",
			in:          "https://apim.example.com/Console/environments/default/apis",
			wantBase:    "https://apim.example.com",
			wantDropped: "/Console/environments/default/apis",
		},
		{
			name:        "ui segment in front of /management is a prefix",
			in:          "https://host/ui/management",
			wantBase:    "https://host/ui",
			wantDropped: "/management",
		},
		{
			name:     "a segment that only contains ui is a prefix",
			in:       "https://host/ui-gw",
			wantBase: "https://host/ui-gw",
		},
		{
			name:     "userinfo is never kept",
			in:       "https://user:pw@host/am",
			wantBase: "https://host/am",
		},
		{
			name:        "no prefix, management path (unchanged behaviour)",
			in:          "https://host/management/organizations/ACME/environments/prod",
			wantBase:    "https://host",
			wantOrg:     "ACME",
			wantEnv:     "prod",
			wantDropped: "/management/organizations/ACME/environments/prod",
		},
		{
			name:        "escaped characters in the prefix stay escaped",
			in:          "https://host/my%20am/management",
			wantBase:    "https://host/my%20am",
			wantDropped: "/management",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseLoginURLDetail(tt.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got.Base != tt.wantBase || got.Org != tt.wantOrg || got.Env != tt.wantEnv || got.Dropped != tt.wantDropped {
				t.Errorf("got %+v, want base=%q org=%q env=%q dropped=%q", got, tt.wantBase, tt.wantOrg, tt.wantEnv, tt.wantDropped)
			}

			base, org, env, err := ParseLoginURL(tt.in)
			if err != nil || base != tt.wantBase || org != tt.wantOrg || env != tt.wantEnv {
				t.Errorf("ParseLoginURL = %q %q %q %v", base, org, env, err)
			}
		})
	}
}

func TestParseLoginURLDetailRejectsBadInput(t *testing.T) {
	for _, in := range []string{"", "host/am", "https://host/%zz"} {
		if _, err := ParseLoginURLDetail(in); err == nil {
			t.Errorf("ParseLoginURLDetail(%q): no error", in)
		}

		if _, _, _, err := ParseLoginURL(in); err == nil {
			t.Errorf("ParseLoginURL(%q): no error", in)
		}
	}
}

func TestParseLoginURLDetailFlags(t *testing.T) {
	tests := []struct {
		in                        string
		prefix                    string
		management, ui, query, fr bool
	}{
		{"https://host", "", false, false, false, false},
		{"https://host/am", "/am", false, false, false, false},
		{"https://host/am/management", "/am", true, false, false, false},
		{"https://host/console", "", false, true, false, false},
		{"https://host/am?", "/am", false, false, true, false},
		{"https://host/am?access_token=X#id_token=Y", "/am", false, false, true, true},
	}

	for _, tt := range tests {
		got, err := ParseLoginURLDetail(tt.in)
		if err != nil {
			t.Fatal(err)
		}

		if got.Prefix != tt.prefix || got.Management != tt.management || got.UIPath != tt.ui ||
			got.DroppedQuery != tt.query || got.DroppedFragment != tt.fr {
			t.Errorf("%s: got %+v", tt.in, got)
		}
	}
}

// Regression (review SEC-WP15-01): a secret in the query or fragment of a
// URL never reaches the warning text.
func TestDroppedURLWarningNeverShowsQueryOrFragment(t *testing.T) {
	for _, in := range []string{
		"https://host/apim/management/organizations/DEFAULT?access_token=PROBEQSECRET#id_token=PROBEFRAG",
		"https://host/apim?api_key=PROBEQSECRET#PROBEFRAG",
		"https://host/console/?access_token=PROBEQSECRET#/PROBEFRAG",
	} {
		parsed, err := ParseLoginURLDetail(in)
		if err != nil {
			t.Fatal(err)
		}

		w := DroppedURLWarning("--url", parsed) + PrefixNotice("--url", parsed)
		if strings.Contains(w, "PROBEQSECRET") || strings.Contains(w, "PROBEFRAG") || strings.Contains(w, "access_token") {
			t.Errorf("%s: warning shows the query or fragment: %q", in, w)
		}

		if !strings.Contains(w, "the query string") || !strings.Contains(w, "the fragment") {
			t.Errorf("%s: warning does not name what was dropped: %q", in, w)
		}
	}
}

func TestUIPathWarningAndPrefixNotice(t *testing.T) {
	parsed, err := ParseLoginURLDetail("https://apim.example.com/console/")
	if err != nil {
		t.Fatal(err)
	}

	w := DroppedURLWarning("--url", parsed)
	for _, want := range []string{"Warning: --url", `"/console" looks like a console or UI path`, "using https://apim.example.com", "/<prefix>"} {
		if !strings.Contains(w, want) {
			t.Errorf("warning %q lacks %q", w, want)
		}
	}

	if n := PrefixNotice("--url", parsed); n != "" {
		t.Errorf("a UI URL keeps no prefix, notice = %q", n)
	}

	parsed, _ = ParseLoginURLDetail("https://host/gw")
	n := PrefixNotice("--url", parsed)

	for _, want := range []string{"Note: --url", `"/gw"`, "https://host/gw/management/...", "console or portal URL"} {
		if !strings.Contains(n, want) {
			t.Errorf("notice %q lacks %q", n, want)
		}
	}

	for _, in := range []string{"https://host", "https://host/am/management"} {
		parsed, _ = ParseLoginURLDetail(in)
		if n := PrefixNotice("--url", parsed); n != "" {
			t.Errorf("%s: unexpected notice %q", in, n)
		}
	}
}

// Regression (review SEC-WP15-02): human output never shows userinfo,
// query or fragment of a URL.
func TestDisplayURL(t *testing.T) {
	tests := map[string]string{
		"":                "",
		"https://host/am": "https://host/am",
		"http://proxyuser:PROBEPW@127.0.0.1:1/am": "http://127.0.0.1:1/am",
		"https://u@host/am?token=PROBEPW#PROBEPW": "https://host/am",
		"not-a-url":                "not-a-url",
		"user:PROBEPW@host/am":     "<unparseable URL>",
		"https://host/%zz?PROBEPW": "<unparseable URL>",
	}

	for in, want := range tests {
		if got := DisplayURL(in); got != want {
			t.Errorf("DisplayURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDroppedURLWarning(t *testing.T) {
	if w := DroppedURLWarning("--url", LoginURL{Base: "https://host/am"}); w != "" {
		t.Errorf("nothing dropped, got %q", w)
	}

	w := DroppedURLWarning("--url", LoginURL{Base: "https://host/am", Dropped: "/management/organizations/DEFAULT"})
	for _, want := range []string{"Warning: --url", `"/management/organizations/DEFAULT"`, "using https://host/am"} {
		if !strings.Contains(w, want) {
			t.Errorf("warning %q lacks %q", w, want)
		}
	}
}

// Regression: GCTL_AM_URL / GCTL_APIM_URL keep their path prefix, and a
// pasted /management path is dropped with a warning instead of being
// doubled into /management/management/....
func TestResolveProductContextEnvURLKeepsPrefix(t *testing.T) {
	tests := []struct {
		product, url, wantURL, wantWarn string
	}{
		{"am", "https://host/am", "https://host/am", ""},
		{"am", "https://host/am/management/organizations/DEFAULT", "https://host/am", "GCTL_AM_URL: dropped"},
		{"apim", "https://host/apim/", "https://host/apim/", ""},
		{"apim", "https://host/apim/management", "https://host/apim", "GCTL_APIM_URL: dropped"},
		{"apim", "https://host/console/", "https://host", "GCTL_APIM_URL: \"/console\" looks like a console or UI path"},
		{"apim", "https://host/apim?api_key=PROBEENVSECRET", "https://host/apim", "GCTL_APIM_URL: dropped the query string"},
		{"apim", "not-a-url", "not-a-url", ""},
	}

	for _, tt := range tests {
		t.Run(tt.product+" "+tt.url, func(t *testing.T) {
			t.Setenv("GCTL_ORG", "")
			t.Setenv("GCTL_ENV", "")
			t.Setenv(productEnvURL(tt.product), tt.url)
			t.Setenv(productEnvToken(tt.product), "synthetic-token")

			var errb bytes.Buffer

			f := &factory.Factory{Config: &config.Config{}, IOStreams: factory.IOStreams{Err: &errb}}
			if err := ResolveProductContext(f, tt.product); err != nil {
				t.Fatal(err)
			}

			if f.Resolved.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", f.Resolved.URL, tt.wantURL)
			}

			if tt.wantWarn == "" && errb.Len() != 0 {
				t.Errorf("unexpected warning %q", errb.String())
			}

			if tt.wantWarn != "" && !strings.Contains(errb.String(), tt.wantWarn) {
				t.Errorf("warning %q lacks %q", errb.String(), tt.wantWarn)
			}

			if strings.Contains(errb.String(), "synthetic-token") || strings.Contains(errb.String(), "PROBEENVSECRET") {
				t.Error("the warning shows a secret")
			}
		})
	}
}
