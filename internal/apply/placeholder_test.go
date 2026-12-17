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

package apply

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// two objects with a masked value at the same path get two placeholders;
// a name cut at the length cap stays unique.
func TestPlaceholderNamesArePerObject(t *testing.T) {
	const path = "/endpointGroups/0/endpoints/0/configuration/authentication/bearer"

	a, b := placeholderEnv("ApiV4Definition", "proxy-a", path), placeholderEnv("ApiV4Definition", "proxy-b", path)
	if a == b || a != "SECRET_API_V4_DEFINITION_PROXY_A_ENDPOINTGROUPS_0_ENDPOINTS_0_CONFIGURATION_AUTHENTICATION_BEARER" {
		t.Fatalf("names %s, %s", a, b)
	}

	if got := placeholderEnv("McpProxy", "orders", "/proxy/upstreamAuth/token"); got != "SECRET_MCP_PROXY_ORDERS_PROXY_UPSTREAMAUTH_TOKEN" {
		t.Fatalf("mcp proxy name %s", got)
	}

	long := strings.Repeat("x", 150)
	l1, l2 := placeholderEnv("Provider", long+"1", path), placeholderEnv("Provider", long+"2", path)

	if l1 == l2 || len(l1) > maxEnvName || len(l2) > maxEnvName || !strings.HasPrefix(l1, "SECRET_PROVIDER_XXX") {
		t.Fatalf("long names %s (%d), %s", l1, len(l1), l2)
	}

	// maskedWarnings writes the per-object name into the body.
	body := map[string]any{"token": redact.Mask}
	if w := maskedWarnings("AuthProfile", "cred", body); len(w) != 1 || !strings.Contains(w[0], "SECRET_AUTH_PROFILE_CRED_TOKEN") {
		t.Fatalf("warnings %v", w)
	}
}

// apply refuses a SECRET_ placeholder that two objects read; a variable of
// the user's own (no SECRET_ prefix) may be shared, and one object may read
// its placeholder twice.
func TestPlaceholderCollisionIsRefused(t *testing.T) {
	doc := func(hrid, env string) string {
		return "kind: Application\nhrid: " + hrid + "\nname: " + hrid + "\n" +
			"settings: {oauth: {clientSecret: {valueFrom: {env: " + env + "}}, other: {valueFrom: {env: " + env + "}}}}\n"
	}

	_, err := Load([]string{"-"}, strings.NewReader(doc("app-a", "SECRET_SHARED")+"---\n"+doc("app-b", "SECRET_SHARED")))
	if err == nil || clierr.Classify(err).Code != clierr.CodeUsage ||
		!strings.Contains(err.Error(), "SECRET_SHARED feeds both Application/app-a (stdin#1) and Application/app-b (stdin#2)") {
		t.Fatalf("err = %v", err)
	}

	if !strings.Contains(clierr.Classify(err).Hint, "does not start with SECRET_") {
		t.Fatalf("hint = %s", clierr.Classify(err).Hint)
	}

	if _, err := Load([]string{"-"}, strings.NewReader(doc("app-a", "MY_SHARED_KEY")+"---\n"+doc("app-b", "MY_SHARED_KEY"))); err != nil {
		t.Fatalf("a shared variable of the user's own: %v", err)
	}

	if _, err := Load([]string{"-"}, strings.NewReader(doc("app-a", "SECRET_A")+"---\n"+doc("app-b", "SECRET_B"))); err != nil {
		t.Fatalf("distinct placeholders: %v", err)
	}
}
