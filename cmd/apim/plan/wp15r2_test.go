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

package plan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const plansP = "/management/v2/environments/DEFAULT/apis/api-1/plans"

func runPlan(t *testing.T, routes map[string][]apimtest.Reply, args ...string) (string, *apimtest.Fake, error) {
	t.Helper()

	tc, r := apimtest.Context(routes, "json")
	err := testutil.Execute(NewPlanCmd(tc.Factory), append(args, "-o", "json")...)

	return tc.Out.String(), r, err
}

const listP = "GET " + plansP + "?page=1&perPage=100&statuses=STAGING%2CPUBLISHED%2CDEPRECATED"

func TestPlanCreateFromFlags(t *testing.T) {
	_, r, err := runPlan(t, map[string][]apimtest.Reply{listP: apimtest.OK(apimtest.Page()), "POST " + plansP: apimtest.OK(`{"id":"p-1","name":"jwt"}`)},
		"create", "--api", "api-1", "--name", "jwt", "--type", "JWT", "--validation", "MANUAL",
		"--config", `{"signature":"RSA_RS256","publicKeyResolver":"GATEWAY_KEYS"}`, "--description", "d")
	if err != nil {
		t.Fatal(err)
	}

	var body map[string]any
	_ = json.Unmarshal(r.Bodies["POST "+plansP], &body)

	sec, _ := body["security"].(map[string]any)
	cfg, _ := sec["configuration"].(map[string]any)

	if body["definitionVersion"] != "V4" || body["mode"] != "STANDARD" || body["validation"] != "MANUAL" || sec["type"] != "JWT" ||
		cfg["publicKeyResolver"] != "GATEWAY_KEYS" || body["description"] != "d" {
		t.Fatalf("body %s", r.Bodies["POST "+plansP])
	}

	for _, args := range [][]string{
		{"create", "--api", "api-1", "--name", "x"},
		{"create", "--api", "api-1", "--name", " ", "--type", "KEY_LESS"},
		{"create", "--api", "api-1", "--name", "x", "--type", "KEY_LESS", "--config", "{}"},
		{"create", "--api", "api-1", "--name", "x", "--type", "JWT", "--config", "[1]"},
		{"create", "--api", "api-1", "--name", "x", "--type", "API_KEY", "--validation", "LATER"},
		{"create", "--api", "api-1", "--name", "x", "-f", "plan.json"},
		{"create", "--example", "JWT", "--name", "x"},
		{"create", "--example", "BASIC"},
	} {
		if _, r, err := runPlan(t, nil, args...); err == nil || len(r.Calls) != 0 {
			t.Errorf("%v: accepted, calls %v", args, r.Calls)
		}
	}

	if _, _, err := runPlan(t, nil, "create", "--name", "x", "--type", "KEY_LESS"); err == nil || !strings.Contains(err.Error(), "api") {
		t.Errorf("missing --api: %v", err)
	}
}

func TestPlanCreateExamplesAreValidBodies(t *testing.T) {
	for _, typ := range validPlanSecurity {
		out, r, err := runPlan(t, nil, "create", "--example", typ)
		if err != nil || len(r.Calls) != 0 {
			t.Fatalf("%s: %v", typ, err)
		}

		var body map[string]any
		if json.Unmarshal([]byte(out), &body) != nil {
			t.Fatalf("%s: %s", typ, out)
		}

		sec, _ := body["security"].(map[string]any)
		if body["definitionVersion"] != "V4" || sec["type"] != typ {
			t.Fatalf("%s: %s", typ, out)
		}
	}

	long := newCreateCmd(testutil.NewFactory(&testutil.NoOpClient).Factory).Long
	for _, want := range []string{"checkRequiredScopes", "revocationCheck", "without an exp claim", "until the token expires",
		"about\n    10 seconds", "per gateway"} {
		if !strings.Contains(long, want) {
			t.Errorf("plan create --help lacks %q", want)
		}
	}
}

func TestPlanListTakesThePositionalAPI(t *testing.T) {
	listQ := "GET " + plansP + "?page=1&perPage=10&statuses=STAGING%2CPUBLISHED%2CDEPRECATED%2CCLOSED"

	if _, r, err := runPlan(t, map[string][]apimtest.Reply{listQ: apimtest.OK(apimtest.Page())}, "list", "api-1"); err != nil || len(r.Calls) != 1 {
		t.Fatalf("positional: %v %v", err, r.Calls)
	}

	if _, _, err := runPlan(t, map[string][]apimtest.Reply{listQ: apimtest.OK(apimtest.Page())}, "list", "--api", "api-1"); err != nil {
		t.Fatalf("flag: %v", err)
	}

	if _, _, err := runPlan(t, nil, "list", "api-1", "--api", "api-2"); err == nil || !strings.Contains(err.Error(), "different APIs") {
		t.Fatalf("both: %v", err)
	}

	if _, _, err := runPlan(t, nil, "list"); err == nil || !strings.Contains(err.Error(), "--api") {
		t.Fatalf("none: %v", err)
	}

	if _, _, err := runPlan(t, nil, "get", "p-1", "api-1", "--api", "api-1"); err == nil || !strings.Contains(err.Error(), "--api <apiId>") {
		t.Fatalf("extra argument hint: %v", err)
	}
}

// CV-WP15R2-1: a re-run of the flag form finds the plan by name and exits 6
// with no write; a CLOSED plan of that name does not count; --dry-run sends
// no write and masks secrets in the body it prints.
func TestPlanCreateFlagFormIsRerunSafe(t *testing.T) {
	args := []string{"create", "--api", "api-1", "--name", "p", "--type", "KEY_LESS"}

	_, r, err := runPlan(t, map[string][]apimtest.Reply{
		listP: apimtest.OK(apimtest.Page(`{"id":"p-1","name":"p","status":"STAGING"}`)),
	}, args...)
	if apimtest.Exit(err) != 6 || len(r.Writes()) != 0 {
		t.Fatalf("re-run: exit %d writes %v", apimtest.Exit(err), r.Writes())
	}

	_, r, err = runPlan(t, map[string][]apimtest.Reply{
		listP:            apimtest.OK(apimtest.Page(`{"id":"p-0","name":"p","status":"CLOSED"}`)),
		"POST " + plansP: apimtest.OK(`{"id":"p-2","name":"p"}`),
	}, args...)
	if err != nil || len(r.Writes()) != 1 {
		t.Fatalf("closed namesake: %v writes %v", err, r.Writes())
	}

	const secret = "synthetic-hmac-key-0123456789abcdef"

	out, r, err := runPlan(t, map[string][]apimtest.Reply{listP: apimtest.OK(apimtest.Page())},
		"create", "--api", "api-1", "--name", "jwt", "--type", "JWT", "--dry-run",
		"--config", `{"signature":"HMAC_HS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"`+secret+`","clientSecret":"`+secret+`"}`)
	if err != nil || len(r.Writes()) != 0 || !strings.Contains(out, `"dryRun": true`) || strings.Contains(out, secret) {
		t.Fatalf("dry run: %v writes %v out %s", err, r.Writes(), out)
	}

	if _, r, err := runPlan(t, nil, "create", "--api", "api-1", "-f", "plan.json", "--dry-run"); apimtest.Exit(err) != 2 || len(r.Calls) != 0 {
		t.Fatalf("-f --dry-run: exit %d", apimtest.Exit(err))
	}
}

// SEC-WP15R2-10: --config-file keeps the configuration off argv, and the
// values under secret keys join the known secrets.
func TestPlanCreateConfigFile(t *testing.T) {
	const secret = "synthetic-config-secret-0123456789"

	file := filepath.Join(t.TempDir(), "cfg.json")
	if err := os.WriteFile(file, []byte(`{"signature":"RSA_RS256","clientSecret":"`+secret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	aicmd.ResetSecrets()
	t.Cleanup(aicmd.ResetSecrets)

	_, r, err := runPlan(t, map[string][]apimtest.Reply{listP: apimtest.OK(apimtest.Page()), "POST " + plansP: apimtest.OK(`{"id":"p-1"}`)},
		"create", "--api", "api-1", "--name", "jwt", "--type", "JWT", "--config-file", file)
	if err != nil || !strings.Contains(string(r.Bodies["POST "+plansP]), secret) {
		t.Fatalf("config file: %v body %s", err, r.Bodies["POST "+plansP])
	}

	if strings.Contains(aicmd.ScrubString("echo "+secret), secret) {
		t.Fatal("the --config-file secret is not a known secret")
	}

	if _, r, err := runPlan(t, nil, "create", "--api", "api-1", "--name", "jwt", "--type", "JWT", "--config", "{}", "--config-file", file); apimtest.Exit(err) != 2 || len(r.Calls) != 0 {
		t.Fatalf("both: exit %d", apimtest.Exit(err))
	}
}
