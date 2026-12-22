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

package doctor

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/gamma"
)

// lintRule returns the GAPL rule id an AI-AUTHZ-003 finding carries in its
// evidence keys (policyText.lint.<rule>.line).
func lintRule(fd Finding) string {
	for k := range fd.Evidence {
		if rest, ok := strings.CutPrefix(k, "policyText.lint."); ok {
			rule, _, _ := strings.Cut(rest, ".")

			return rule
		}
	}

	return ""
}

func policies(items ...string) func() (gamma.Page, error) {
	return func() (gamma.Page, error) {
		page := gamma.Page{}
		for _, it := range items {
			page.Items = append(page.Items, json.RawMessage(it))
		}

		return page, nil
	}
}

// AI-AUTHZ-003 reports the lint findings of DEPLOYED policies only, one
// per finding, with the rule's severity, the rule id and position as
// evidence and no policy text in the message.
func TestAuthzLintCheckFindings(t *testing.T) {
	f := healthy()
	f.DoctorPoliciesFunc = policies(
		`{"id":"p1","name":"broad","status":"DEPLOYED","policyText":"permit(principal, action, resource);"}`,
		`{"id":"p2","name":"draft","status":"DRAFT","policyText":"permit(principal, action, resource);"}`,
		`{"id":"p3","name":"named","status":"DEPLOYED","policyText":"permit(principal in Group::\"Secret Team\", action, resource) when { true };"}`,
	)

	r := run(t, f, Options{Only: []string{"AI-AUTHZ-003"}})
	fs := findings(r, "AI-AUTHZ-003")

	got := map[string]bool{}

	for _, fd := range fs {
		if fd.Status != StatusFail || fd.Resource == nil {
			t.Fatalf("finding = %+v", fd)
		}

		if fd.Resource.ID == "p2" {
			t.Fatal("a DRAFT policy was linted")
		}

		if strings.Contains(fd.Message, "Secret Team") {
			t.Fatal("the message quotes policy text")
		}

		got[fd.Resource.ID+" "+lintRule(fd)+" "+fd.Severity] = true
	}

	for _, want := range []string{"p1 GAPL-010 error", "p3 GAPL-001 error"} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
}

// GAPL-007 (group-wide permit) is dropped unless an AGENT policy is
// deployed, exactly as `authz lint --all-deployed` does.
func TestAuthzLintCheckBroadGroupPermitNeedsAnAgentPolicy(t *testing.T) {
	group := `{"id":"g1","status":"DEPLOYED","policyText":"permit(principal in Group::\"7c0e4a52-1111-4222-8333-944455556666\", action, resource);"}`
	agent := `{"id":"a1","status":"DEPLOYED","policyType":"AGENT","policyText":"permit(principal, action, resource) when { context.agent == AgentIdentity::\"x\" };"}`

	has007 := func(items ...string) bool {
		f := healthy()
		f.DoctorPoliciesFunc = policies(items...)

		for _, fd := range findings(run(t, f, Options{Only: []string{"AI-AUTHZ-003"}}), "AI-AUTHZ-003") {
			if lintRule(fd) == "GAPL-007" {
				return true
			}
		}

		return false
	}

	if has007(group) {
		t.Error("GAPL-007 reported without a deployed AGENT policy")
	}

	if !has007(group, agent) {
		t.Error("GAPL-007 missing with a deployed AGENT policy")
	}
}

func TestAuthzLintCheckPassesWithNoDeployedPolicy(t *testing.T) {
	f := healthy()
	f.DoctorPoliciesFunc = policies(`{"id":"p2","status":"DRAFT","policyText":"permit(principal, action, resource);"}`)

	if s := statusOf(t, run(t, f, Options{Only: []string{"AI-AUTHZ-003"}}), "AI-AUTHZ-003"); s != StatusPass {
		t.Fatalf("status = %s, want pass", s)
	}
}

// A deployed policy that names an existing group by its readable id passes.
func TestAuthzLintCheckKnownGroup(t *testing.T) {
	f := healthy()
	f.DoctorPoliciesFunc = policies(`{"id":"p1","status":"DEPLOYED","policyText":"permit(principal in Group::\"support\", action, resource == MCPTool::\"a.b\");"}`)

	only := Options{Only: []string{"AI-AUTHZ-003"}}
	if fs := findings(run(t, f, only), "AI-AUTHZ-003"); len(fs) != 1 || fs[0].Status != StatusFail {
		t.Fatalf("unknown group: %+v", fs)
	}

	f.DoctorGroupsFunc = policies(`{"entityId":"support","entityType":"Group"}`)
	if fs := findings(run(t, f, only), "AI-AUTHZ-003"); len(fs) != 1 || fs[0].Status != StatusPass {
		t.Fatalf("known group: %+v", fs)
	}
}
