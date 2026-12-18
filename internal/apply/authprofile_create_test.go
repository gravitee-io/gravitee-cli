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

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

const bareAuthProfile = "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: cred\nstrategy: BEARER\n"

// An AuthProfile create without credentials (the server refuses it, and
// no export used to carry them) fails the plan with APPLY-007 (exit 7)
// before any write, in apply, apply --lint=warn and diff alike.
func TestAuthProfileCreateWithoutCredentialsIsRefused(t *testing.T) {
	for name, eng := range map[string]func(*Engine){
		"apply":      func(*Engine) {},
		"lint=warn":  func(e *Engine) { e.Lint.Warn = true },
		"diff":       func(e *Engine) { e.KeepGoing = true },
		"diff, warn": func(e *Engine) { e.KeepGoing, e.Lint.Warn = true, true },
	} {
		t.Run(name, func(t *testing.T) {
			e, rec := engineOn(newMemStack())
			eng(e)

			res := NewResult("ai apply", aicmd.Target{Context: "test", Org: "DEFAULT", Env: "DEFAULT"})
			err := e.Plan(loadYAML(t, map[string]string{"c.yaml": bareAuthProfile}), res)

			if ce := clierr.Classify(err); err == nil || ce.Code != clierr.CodeInvalid || !strings.Contains(ce.Hint, "nothing was written") {
				t.Fatalf("plan error = %v", err)
			}

			it := res.Items[0]
			if it.Action != ActionCreate || len(it.Lint) != 1 || it.Lint[0].Rule != "APPLY-007" || it.Lint[0].Severity != SeverityError ||
				!strings.Contains(it.Lint[0].Message, "add credentials with valueFrom {env|file}") {
				t.Fatalf("item = %+v", it)
			}

			if f := res.BlockingFindings(); len(f) != 1 || f[0].Rule != "APPLY-007" {
				t.Fatalf("blocking findings = %+v", f)
			}

			if got := mutating(rec); len(got) != 0 {
				t.Fatalf("writes = %v", got)
			}
		})
	}
}

// The credentials are write-only: an update of an existing profile
// without them plans normally.
func TestAuthProfileUpdateWithoutCredentialsIsPlanned(t *testing.T) {
	stack := newMemStack()
	stack.modules["modules/aim/auth-profiles"] = []map[string]any{{"id": "ap-1", "name": "cred", "strategy": "BEARER"}}

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"c.yaml": bareAuthProfile + "serviceId: svc\n"}))

	if it := res.Items[0]; it.Action != ActionUpdate || len(it.Lint) != 0 {
		t.Fatalf("item = %+v", it)
	}
}

// The export reads the credentials from one SECRET_ placeholder holding
// the object as JSON; once it is set the manifest applies.
func TestExportedAuthProfileAppliesWithItsPlaceholder(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	src := newMemStack()
	src.modules["modules/aim/auth-profiles"] = []map[string]any{{"id": "ap-1", "name": "xAI (Grok)", "strategy": "BEARER", "serviceId": "xai"}}

	se, _ := engineOn(src)

	x, err := ExportObject(se.Auto, "AuthProfile", "", "xAI (Grok)")
	if err != nil {
		t.Fatal(err)
	}

	const env = "SECRET_AUTH_PROFILE_XAI_GROK_CREDENTIALS"

	vf, _ := valueFrom(x.Body["credentials"])
	if vf["env"] != env || !strings.Contains(strings.Join(x.Warnings, "\n"), "valueFrom.env "+env) {
		t.Fatalf("credentials %v, warnings %v", x.Body["credentials"], x.Warnings)
	}

	data, err := yaml.Marshal(x.Manifest("gko"))
	if err != nil {
		t.Fatal(err)
	}

	files := map[string]string{"c.yaml": string(data)}

	// Not JSON: refused (exit 2) without echoing the value, nothing sent.
	t.Setenv(env, "not-json-synthetic-0001")

	e, rec := engineOn(newMemStack())

	err = e.Plan(loadYAML(t, files), NewResult("ai apply", res0()))
	if ce := clierr.Classify(err); err == nil || ce.Code != clierr.CodeUsage || strings.Contains(err.Error(), "not-json-synthetic") {
		t.Fatalf("plan error = %v", err)
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls = %v", callStrings(rec))
	}

	t.Setenv(env, `{"type":"bearer","token":"synthetic-token-value-0002"}`)

	dst := newMemStack()
	e2, _ := engineOn(dst)
	res := planOf(t, e2, loadYAML(t, files))

	if it := res.Items[0]; it.Action != ActionCreate || len(it.Lint) != 0 {
		t.Fatalf("item = %+v", it)
	}

	if !strings.Contains(string(redact.ScrubKnown([]byte("x synthetic-token-value-0002"))), redact.Mask) {
		t.Fatal("the decoded token is not registered with the scrubber")
	}

	e2.Run(res, false)

	if res.Summary.Failed != 0 {
		t.Fatalf("apply failed: %s", res.Items[0].Error)
	}

	creds, _ := dst.modules["modules/aim/auth-profiles"][0]["credentials"].(map[string]any)
	if creds["type"] != "bearer" || creds["token"] != "synthetic-token-value-0002" {
		t.Fatalf("sent credentials = %v", creds)
	}
}

// Two profiles whose names differ only in punctuation get two variables
// in a bulk export (apply refuses one variable that feeds two objects).
func TestCredentialsPlaceholdersAreUnique(t *testing.T) {
	w := &walker{envs: map[string]bool{}}
	rk := reconcileKindByName("AuthProfile")

	a := reconcileExport(rk, map[string]any{"name": "team.key", "strategy": "BEARER"})
	b := reconcileExport(rk, map[string]any{"name": "team_key", "strategy": "BEARER"})

	w.uniquePlaceholders(a)
	w.uniquePlaceholders(b)

	va, _ := valueFrom(a.Body["credentials"])
	vb, _ := valueFrom(b.Body["credentials"])
	envA, _ := va["env"].(string)
	envB, _ := vb["env"].(string)

	if envA != "SECRET_AUTH_PROFILE_TEAM_KEY_CREDENTIALS" || envB == envA ||
		!strings.HasPrefix(envB, "SECRET_AUTH_PROFILE_TEAM_KEY_CREDENTIALS_") {
		t.Fatalf("placeholders %v, %v", envA, envB)
	}

	if !strings.Contains(strings.Join(b.Warnings, "\n"), envB) {
		t.Fatalf("warnings %v", b.Warnings)
	}
}
