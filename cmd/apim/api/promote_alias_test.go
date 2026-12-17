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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil"
)

// SEC-AF-01: --to-env naming the source environment another way (other
// case, or one of its hrids) planned a replace of the source API in place.
func TestPromoteRefusesAnAliasOfTheSourceEnvironment(t *testing.T) {
	for _, tt := range []struct{ name, envs, toEnv string }{
		{"case variant", `[{"id":"DEFAULT","hrids":["default"]}]`, "default"},
		{"hrid alias", `[{"id":"DEFAULT","hrids":["prod"]},{"id":"e-2","hrids":["staging"]}]`, "PROD"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tc, r := promoteTC(t, map[string][]reply{envListG: ok(tt.envs)})
			if tc.Factory.Resolved.Env != "DEFAULT" {
				t.Fatalf("fixture source env %q", tc.Factory.Resolved.Env)
			}

			err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", tt.toEnv,
				"--set", `api.description="x"`, "--dry-run")

			ce := clierr.Classify(err)
			if ce.Code != clierr.CodeUsage || !strings.Contains(ce.Message, "source environment") || len(writes(r)) != 0 {
				t.Fatalf("%s: %+v, calls %v", tt.toEnv, ce, r.calls)
			}

			for _, c := range r.calls {
				if strings.Contains(c, "_export") || strings.Contains(c, "_import") {
					t.Errorf("read or sent after the guard: %v", r.calls)
				}
			}
		})
	}
}

// A --to-context on the same install whose environment is an hrid of the
// source environment is the source too.
func TestPromoteRefusesASameInstallContextOnAnAlias(t *testing.T) {
	prev := promoteTarget
	t.Cleanup(func() { promoteTarget = prev })

	promoteTarget = func(f *factory.Factory, _, _ string) (apim.Service, *config.ResolvedContext, error) {
		rc := &config.ResolvedContext{Name: "prod-alias", URL: f.Resolved.URL, Org: "DEFAULT", Env: "prod"}

		return apim.NewService(f.Client, rc), rc, nil
	}

	tc, r := promoteTC(t, map[string][]reply{envListG: ok(`[{"id":"DEFAULT","hrids":["prod"]}]`)})
	ce := clierr.Classify(testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-context", "prod-alias"))

	if ce.Code != clierr.CodeUsage || !strings.Contains(ce.Message, "also named") || len(writes(r)) != 0 {
		t.Fatalf("same-install alias: %+v, calls %v", ce, r.calls)
	}

	// Another environment of the same install is still a promotion target,
	// and a same-install context does not need the environment listed.
	promoteTarget = func(f *factory.Factory, _, _ string) (apim.Service, *config.ResolvedContext, error) {
		rc := &config.ResolvedContext{Name: "stg", URL: f.Resolved.URL, Org: "DEFAULT", Env: "STAGING"}

		return apim.NewService(f.Client, rc), rc, nil
	}

	tc, r = promoteTC(t, map[string][]reply{
		envListG: ok(`[{"id":"DEFAULT","hrids":["prod"]}]`),
		exportG:  ok(envelope), stgSearch: ok(page()), stgVerify: ok(`{"ok":true}`), stgImport: ok(`{"id":"t-1"}`),
	})
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-context", "stg"); err != nil || len(writes(r)) != 1 {
		t.Fatalf("other env on the same install: %v, writes %v", err, writes(r))
	}
}
