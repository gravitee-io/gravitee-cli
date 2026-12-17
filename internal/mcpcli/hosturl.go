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
	"net/url"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/clierr"
)

// UnderscoreHost returns the hostname of raw when it contains '_' (FB-37).
// An underscore is not valid in a URI host (RFC 3986 reg-name allows it,
// but Java's URI parser, which AIM uses, then reports no host): AIM answers
// "Endpoint must have a host" (discover.failed) or rejects the plan. Docker
// Compose service names often contain one.
func UnderscoreHost(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}

	h := u.Hostname()

	return h, strings.Contains(h, "_")
}

// CheckURLHost refuses a URL whose host contains '_' with a usage error
// (exit 2) before anything is sent.
func CheckURLHost(what, raw string) error {
	h, bad := UnderscoreHost(raw)
	if !bad {
		return nil
	}

	return clierr.Usage("%s: hostname %q contains '_', which is not valid in a URI host (the server answers "+
		"\"Endpoint must have a host\")", what, clierr.Sanitize(h)).
		WithHint("use a hostname without underscores: a Docker network alias (networks: <net>: aliases: [mcp-tenant-a]) " +
			"or a service name with '-'")
}

// CheckURLHosts walks a JSON-like value and refuses the first string that is
// an http(s) URL with an underscore host, naming its path.
func CheckURLHosts(what string, v any) error {
	return walkURLs(what, v)
}

func walkURLs(path string, v any) error {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") {
			return CheckURLHost(path, t)
		}
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}

		sort.Strings(keys)

		for _, k := range keys {
			if err := walkURLs(path+"."+k, t[k]); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range t {
			if err := walkURLs(path+"[]", e); err != nil {
				return err
			}
		}
	}

	return nil
}
