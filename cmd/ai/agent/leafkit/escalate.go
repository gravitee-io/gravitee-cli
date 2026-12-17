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

package leafkit

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// HostOf returns the host of a URL, without userinfo, path or query, run
// through the sanitiser; "(none)" for an empty value and "(not a URL)" for
// a value that has no host. It is safe to print in a plan.
func HostOf(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "(none)"
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(not a URL)"
	}

	return clierr.Sanitize(u.Host)
}

// endpointKey reports a key that names where traffic or a credential goes:
// a URL, URI, endpoint or host.
func endpointKey(k string) bool {
	n := redact.NormalizeKey(k)
	for _, s := range []string{"url", "urls", "uri", "uris", "endpoint", "endpoints", "host", "hostname", "hosts"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}

	return false
}

// credentialRefKey reports a key that names a stored credential by
// reference (credentialId, authProfileId …): pointing it elsewhere swaps
// the credential.
func credentialRefKey(k string) bool {
	n := redact.NormalizeKey(k)

	return strings.HasSuffix(n, "credentialid") || strings.HasSuffix(n, "credentialids") ||
		strings.HasSuffix(n, "authprofileid") || n == "credential" || n == "credentials"
}

// RiskyChanges lists why a merge patch can redirect or replace a stored
// credential (07 T4/T7): it moves an endpoint (URL, URI, endpoint, host) to
// a new value, sets or removes a secret-keyed field, or points a
// credential reference elsewhere. before is the redacted current object;
// patch is the user's merge patch. Values never appear in the reasons:
// hosts only, for endpoints.
func RiskyChanges(before, patch map[string]any) []string {
	var out []string

	walkPatch(before, patch, "", &out)
	sort.Strings(out)

	return out
}

func walkPatch(before, patch map[string]any, prefix string, out *[]string) {
	for k, v := range patch {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}

		cur := At(before, k)

		switch {
		case redact.IsSecretKey(k):
			*out = append(*out, fmt.Sprintf("sets the secret field %s: the stored credential is replaced", clierr.Sanitize(path)))
		case credentialRefKey(k) && !sameJSON(cur, v):
			*out = append(*out, fmt.Sprintf("points %s at another credential", clierr.Sanitize(path)))
		case endpointKey(k) && !sameJSON(cur, v):
			*out = append(*out, fmt.Sprintf("moves %s from %s to %s: stored credentials are sent to the new endpoint",
				clierr.Sanitize(path), hostsOf(cur), hostsOf(v)))
		default:
			if sub, ok := v.(map[string]any); ok {
				curMap, _ := cur.(map[string]any)
				if curMap == nil {
					curMap = map[string]any{}
				}

				walkPatch(curMap, sub, path, out)
			}
		}
	}
}

// hostsOf prints the host(s) of an endpoint value.
func hostsOf(v any) string {
	switch t := v.(type) {
	case nil:
		return "(none)"
	case string:
		return HostOf(t)
	case []any:
		hosts := make([]string, 0, len(t))
		for _, x := range t {
			hosts = append(hosts, hostsOf(x))
		}

		return "[" + strings.Join(hosts, " ") + "]"
	case map[string]any:
		if u, ok := t["url"].(string); ok {
			return HostOf(u)
		}

		return "(an object)"
	default:
		return "(a value)"
	}
}

func sameJSON(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)

	return errA == nil && errB == nil && string(ja) == string(jb)
}
