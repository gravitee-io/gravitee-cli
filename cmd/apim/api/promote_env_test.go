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

const envListG = "GET /management/organizations/DEFAULT/environments"

// --to-env STAGING on a single-environment install reached the
// import and failed with the server's "Invalid organization or environment"
// (exit 7). It is now refused before the export, exit 5, with the list.
func TestPromoteChecksTheTargetEnvironment(t *testing.T) {
	envs := `[{"id":"DEFAULT","hrids":["default"]}]`

	tc, r := promoteTC(t, map[string][]reply{envListG: ok(envs)})
	err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING")

	ce := clierr.Classify(err)
	if ce.Code != clierr.CodeNotFound || len(writes(r)) != 0 || len(r.calls) != 1 ||
		!strings.Contains(ce.Hint, "--to-context") || !strings.Contains(ce.Hint, "cannot create") {
		t.Fatalf("unknown env: %+v, calls %v", ce, r.calls)
	}

	d, _ := ce.Details.(map[string]any)
	if ids, _ := d["environments"].([]string); strings.Join(ids, ",") != "DEFAULT" {
		t.Errorf("details %v", ce.Details)
	}

	// An hrid in another case matches; the promotion goes on.
	tc, r = promoteTC(t, map[string][]reply{
		envListG: ok(`[{"id":"DEFAULT"},{"id":"e-2","hrids":["staging"]}]`),
		exportG:  ok(envelope), stgSearch: ok(page()), stgVerify: ok(`{"ok":true}`), stgImport: ok(`{"id":"t-1"}`),
	})
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING"); err != nil || len(writes(r)) != 1 {
		t.Fatalf("hrid match: %v, writes %v", err, writes(r))
	}

	// An unreadable or empty list checks nothing.
	for _, body := range []string{`[]`, `{"not":"a list"}`} {
		tc, r = promoteTC(t, map[string][]reply{
			envListG: ok(body), exportG: ok(envelope), stgSearch: ok(page()), stgVerify: ok(`{"ok":true}`), stgImport: ok(`{"id":"t-1"}`),
		})
		if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING"); err != nil || len(writes(r)) != 1 {
			t.Errorf("list %s: %v", body, err)
		}
	}
}

func TestPromoteToContextOfTheSameInstallAndEnvironment(t *testing.T) {
	prev := promoteTarget
	t.Cleanup(func() { promoteTarget = prev })

	promoteTarget = func(f *factory.Factory, _, env string) (apim.Service, *config.ResolvedContext, error) {
		rc := &config.ResolvedContext{Name: "prod-copy", URL: f.Resolved.URL + "/", Org: "DEFAULT", Env: "DEFAULT"}

		return apim.NewService(f.Client, rc), rc, nil
	}

	tc, r := promoteTC(t, nil)
	ce := clierr.Classify(testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-context", "prod-copy"))

	if ce.Code != clierr.CodeUsage || len(r.calls) != 0 || !strings.Contains(ce.Message, "same install") ||
		!strings.Contains(ce.Hint, "--to-env <another environment>") {
		t.Fatalf("same install: %+v, calls %v", ce, r.calls)
	}

	if !strings.Contains(newPromoteCmd(tc.Factory).Long, "cannot create environments") {
		t.Error("promote --help does not say environments are created outside gctl")
	}
}
