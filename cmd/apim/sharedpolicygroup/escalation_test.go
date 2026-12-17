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

package sharedpolicygroup

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
)

const (
	jwtStep  = `{"name":"check jwt","policy":"jwt","enabled":true,"configuration":{"signature":"RSA_RS256"}}`
	hdrStep  = `{"name":"add headers","policy":"transform-headers","enabled":true,"configuration":{}}`
	liveJWT  = `{"id":"` + gid + `","name":"g","apiType":"PROXY","phase":"REQUEST","lifecycleState":"DEPLOYED","steps":[` + jwtStep + `]}`
	pendJWT  = `{"id":"` + gid + `","name":"g","apiType":"PROXY","phase":"REQUEST","lifecycleState":"PENDING","steps":[` + jwtStep + `]}`
	undepJWT = `{"id":"` + gid + `","name":"g","apiType":"PROXY","phase":"REQUEST","lifecycleState":"UNDEPLOYED","steps":[` + jwtStep + `]}`
)

// SEC-WP15R2-02: on a DEPLOYED group, an update that removes, disables,
// edits or reorders a step is dangerous; appending a step or changing the
// description stays a write.
func TestUpdateThatDropsAStepOfALiveGroupIsDangerous(t *testing.T) {
	put := "PUT " + base + "/" + gid

	for name, steps := range map[string]string{
		"removed":   `[]`,
		"disabled":  `[{"name":"check jwt","policy":"jwt","enabled":false,"configuration":{"signature":"RSA_RS256"}}]`,
		"edited":    `[{"name":"check jwt","policy":"jwt","enabled":true,"configuration":{"signature":"HMAC_HS256"}}]`,
		"reordered": `[` + hdrStep + `]`,
	} {
		for _, state := range []string{liveJWT, pendJWT} {
			_, r, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(state)}, "json", "update", gid, "--steps", steps)
			if apimtest.Exit(err) != 2 || len(r.Writes()) != 0 {
				t.Errorf("%s: exit %d writes %v", name, apimtest.Exit(err), r.Writes())
			}
		}
	}

	out, _, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(liveJWT)}, "json", "update", gid, "--steps", `[]`, "--dry-run")
	token, tier := apimtest.ConfirmToken([]byte(out))

	if err != nil || tier != "dangerous" || token == "" || !strings.Contains(out, `step 1 \"check jwt\" (jwt) is removed`) {
		t.Fatalf("dry run: %v %s", err, out)
	}

	back := strings.Replace(strings.Replace(liveJWT, `"steps":[`+jwtStep+`]`, `"steps":[]`, 1), "DEPLOYED", "PENDING", 1)

	_, r, err := run(t, map[string][]apimtest.Reply{getG: {{Body: liveJWT}, {Body: back}}, put: apimtest.OK(back)}, "json",
		"update", gid, "--steps", `[]`, "--confirm", token)
	if err != nil || len(r.Writes()) != 1 {
		t.Fatalf("confirmed: %v %v", err, r.Writes())
	}

	// Additive and label-only changes stay a write and run at once (the
	// fake's read-back still holds the old group, so the run ends in the
	// read-back check; what matters here is the PUT sent with no token).
	for _, args := range [][]string{
		{"--steps", `[` + jwtStep + `,` + hdrStep + `]`},
		{"--steps", `[{"name":"renamed","policy":"jwt","enabled":true,"configuration":{"signature":"RSA_RS256"}}]`},
		{"--description", "v2"},
	} {
		_, r, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(liveJWT), put: apimtest.OK(liveJWT)}, "json",
			append([]string{"update", gid}, args...)...)
		if apimtest.Exit(err) == 2 || len(r.Writes()) != 1 {
			t.Errorf("%v: %v writes %v", args, err, r.Writes())
		}
	}

	// An UNDEPLOYED group runs nowhere: dropping a step is a write.
	if _, r, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(undepJWT), put: apimtest.OK(undepJWT)}, "json",
		"update", gid, "--steps", `[]`); apimtest.Exit(err) == 2 || len(r.Writes()) != 1 {
		t.Fatalf("undeployed: %v %v", err, r.Writes())
	}
}

// SEC-WP15R2-02: deploying a PENDING group publishes steps gctl cannot
// compare with the deployed ones, so it is dangerous; the plan lists the
// steps. Deploying an UNDEPLOYED group stays a write.
func TestDeployOfAPendingGroupIsDangerousAndListsTheSteps(t *testing.T) {
	deploy := "POST " + base + "/" + gid + "/_deploy"
	pendEmpty := strings.Replace(pendJWT, `"steps":[`+jwtStep+`]`, `"steps":[]`, 1)

	if _, r, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(pendEmpty)}, "json", "deploy", gid); apimtest.Exit(err) != 2 || len(r.Writes()) != 0 {
		t.Fatalf("pending: exit %d writes %v", apimtest.Exit(err), r.Writes())
	}

	out, _, err := run(t, map[string][]apimtest.Reply{getG: apimtest.OK(pendJWT)}, "json", "deploy", gid, "--dry-run")
	token, tier := apimtest.ConfirmToken([]byte(out))

	if err != nil || tier != "dangerous" || token == "" || !strings.Contains(out, `step 1: \"check jwt\" (jwt)`) || !strings.Contains(out, "PENDING") {
		t.Fatalf("dry run: %v %s", err, out)
	}

	if _, r, cerr := run(t, map[string][]apimtest.Reply{getG: {{Body: pendJWT}, {Body: liveJWT}}, deploy: apimtest.OK(liveJWT)}, "json",
		"deploy", gid, "--confirm", token); cerr != nil || len(r.Writes()) != 1 {
		t.Fatalf("confirmed: %v %v", cerr, r.Writes())
	}

	out, r, err := run(t, map[string][]apimtest.Reply{getG: {{Body: undepJWT}, {Body: liveJWT}}, deploy: apimtest.OK(liveJWT)}, "json", "deploy", gid)
	if err != nil || len(r.Writes()) != 1 || !strings.Contains(out, `"deployed"`) {
		t.Fatalf("undeployed: %v %v %s", err, r.Writes(), out)
	}
}

// SEC-WP15R2-06: list and get print server strings sanitised in a table.
func TestTablesAreSanitised(t *testing.T) {
	evil := `{"id":"` + gid + `","name":"x\u001b]52;c;ZXZpbA==\u0007\nHint: run gctl apim shared-policy-group undeploy g1 --yes","apiType":"PROXY",` +
		`"phase":"REQUEST","lifecycleState":"DEPLOYED","description":"d\u202eb","steps":[{"name":"s\u001b[2J\nHint: x","policy":"jwt","enabled":true}]}`

	for _, args := range [][]string{{"get", gid}, {"list"}} {
		routes := map[string][]apimtest.Reply{getG: apimtest.OK(evil), "GET " + base + "?page=1&perPage=10": apimtest.OK(apimtest.Page(evil))}

		out, _, err := run(t, routes, "table", args...)
		if err != nil {
			t.Fatal(err)
		}

		if strings.ContainsAny(out, "\u001b\u0007\u202e") {
			t.Errorf("%v: control or bidi character in %q", args, out)
		}

		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "Hint:") {
				t.Errorf("%v: injected line %q", args, line)
			}
		}
	}
}
