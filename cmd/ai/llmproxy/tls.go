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

package llmproxy

import "gravitee.io/gctl/cmd/ai/llmproxy/kit"

// escalateEndpointGroup lists the changes of an endpoint-group body that
// weaken or redirect the upstream connection, each of which makes the set
// dangerous (T7, WP9-R1-01): TLS checks turned off (trustAll true,
// hostnameVerifier or verifyHostname false), an upstream proxy turned on or
// moved, the key store or trust store changed, or the headers sent upstream
// changed.
func escalateEndpointGroup(before, after any) []string {
	bc := sharedConfiguration(before)
	ac := sharedConfiguration(after)
	bs, as := child(bc, "ssl"), child(ac, "ssl")

	var out []string

	if as["trustAll"] == true && bs["trustAll"] != true {
		out = append(out, "ssl.trustAll becomes true: the gateway trusts any upstream TLS certificate")
	}

	for _, k := range []string{"hostnameVerifier", "verifyHostname"} {
		if v, ok := as[k]; ok && v == false && bs[k] != false {
			out = append(out, "ssl."+k+" becomes false: the gateway stops checking the upstream TLS host name")
		}
	}

	for _, k := range []string{"keyStore", "trustStore"} {
		if !kit.Equal(bs[k], as[k]) {
			out = append(out, "ssl."+k+" changes: the TLS identity or trust of the upstream connection changes")
		}
	}

	bp, ap := child(bc, "proxy"), child(ac, "proxy")
	switch {
	case ap["enabled"] == true && bp["enabled"] != true:
		out = append(out, "proxy is enabled: upstream traffic (and any credential in it) goes through a proxy")
	case ap["enabled"] == true && !kit.Equal(proxyTarget(bp), proxyTarget(ap)):
		out = append(out, "the upstream proxy changes: traffic (and any credential in it) goes through another proxy")
	}

	if !kit.Equal(bc["headers"], ac["headers"]) {
		out = append(out, "the headers sent upstream change")
	}

	return out
}

func sharedConfiguration(v any) map[string]any {
	m, _ := v.(map[string]any)

	return child(m, "sharedConfiguration")
}

func child(m map[string]any, key string) map[string]any {
	c, _ := m[key].(map[string]any)
	if c == nil {
		return map[string]any{}
	}

	return c
}

// proxyTarget is the part of a proxy block that says where traffic goes.
func proxyTarget(p map[string]any) map[string]any {
	return map[string]any{"host": p["host"], "port": p["port"], "type": p["type"], "useSystemProxy": p["useSystemProxy"]}
}
