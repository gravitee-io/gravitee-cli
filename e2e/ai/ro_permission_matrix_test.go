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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Least-privilege matrix (backs the docs' least-privilege section): a dr-e2e-<runid8>-ro console user with only the
// built-in ENVIRONMENT USER role gets a PAT; every gctl-ro `ai` read leaf
// that needs no argument and no required flag runs with that token, and a
// few writes are probed with gctl. The PAT is revoked and the user deleted
// in the same run. Only exit codes are recorded (secs1-matrix.json in the
// evidence folder); the PAT is never printed.
func TestLeastPrivilegeMatrix(t *testing.T) { //nolint:cyclop // one live scenario
	requireWrite(t)

	userID := userFixture(t, "ro")

	if r := runCLI(t, "ro-matrix", CLIOpts{}, "gctl", "apim", "user", "role", "add", userID, "--scope", "ENVIRONMENT", "--role", "USER", "-o", "json"); r.Code != 0 {
		t.Logf("role add ENVIRONMENT USER: exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	tokenFile := filepath.Join(t.TempDir(), "ro.token")
	args := []string{"apim", "user", "token", "create", userID, "--name", runPrefix() + "ro", "--token-file", tokenFile, "-o", "json"}

	r := runCLI(t, "ro-matrix", CLIOpts{}, "gctl", args...)
	if r.Code == 2 {
		var env struct {
			Error struct {
				Details struct {
					ConfirmToken string `json:"confirmToken"`
				} `json:"details"`
			} `json:"error"`
		}

		_ = json.Unmarshal([]byte(r.Stderr), &env)
		r = runCLI(t, "ro-matrix", CLIOpts{}, "gctl", append(args, "--confirm", env.Error.Details.ConfirmToken)...)
	}

	if r.Code != 0 {
		t.Fatalf("token create: exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	data, err := os.ReadFile(tokenFile) //nolint:gosec // test temp file
	if err != nil {
		t.Fatal(err)
	}

	roToken := strings.TrimSpace(string(data))
	if roToken == "" {
		t.Fatal("the token file is empty")
	}

	t.Cleanup(func() { secs1RevokeTokens(t, userID) })

	ro := CLIOpts{Token: roToken}
	matrix := map[string]int{}

	for _, leaf := range secs1Leaves(t) {
		res := runCLI(t, "ro-matrix", ro, "gctl-ro", append(strings.Fields(leaf), "-o", "json")...)
		if strings.Contains(res.Stdout+res.Stderr, roToken) || strings.Contains(res.Stdout+res.Stderr, liveToken) {
			t.Fatalf("%s printed a token", leaf)
		}

		matrix["gctl-ro "+leaf] = res.Code
	}

	probe := func(name string, args ...string) {
		res := runCLI(t, "ro-matrix", ro, "gctl", append(args, "-o", "json")...)
		matrix["gctl "+name] = res.Code
	}

	steps := filepath.Join(t.TempDir(), "steps.json")
	if err := os.WriteFile(steps, []byte(`[{"name":"probe","policy":"guardrail-llm-rule","enabled":true,"configuration":{"action":"BLOCK","pattern":"x"}}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	probe("ai guardrail create", "ai", "guardrail", "create", "--name", runPrefix()+"ro-probe", "--phase", "REQUEST", "--api-type", "llm-proxy", "--policy-file", steps)
	probe("ai llm-proxy create", "ai", "llm-proxy", "create", "--name", runPrefix()+"ro-probe", "--target", "https://llm.example.com/v1", "--model", "m")
	probe("ai identity provider create", "ai", "identity", "provider", "create", "--name", runPrefix()+"ro-probe", "--issuer-url", "https://example.com/"+runPrefix()+"ro")

	secs1Report(t, matrix)
}

// secs1Leaves lists the gctl-ro `ai` read leaves that take no positional
// argument and no required flag.
func secs1Leaves(t *testing.T) []string {
	t.Helper()

	r := runCLI(t, "ro-matrix", CLIOpts{NoCreds: true}, "gctl-ro", "commands", "--json", "--prefix", "ai")
	if r.Code != 0 {
		t.Fatalf("commands: exit %d", r.Code)
	}

	var infos []struct {
		Path  string `json:"path"`
		Args  string `json:"args"`
		Flags []struct {
			Required bool `json:"required"`
		} `json:"flags"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &infos); err != nil {
		t.Fatal(err)
	}

	var leaves []string

	for _, info := range infos {
		required := false

		for _, f := range info.Flags {
			required = required || f.Required
		}

		if strings.TrimSpace(info.Args) == "" && !required {
			leaves = append(leaves, info.Path)
		}
	}

	return leaves
}

func secs1RevokeTokens(t *testing.T, userID string) {
	r := runCLI(t, "ro-matrix", CLIOpts{}, "gctl", "apim", "user", "token", "list", userID, "-o", "json")

	var tokens []struct {
		ID string `json:"id"`
	}

	_ = json.Unmarshal([]byte(r.Stdout), &tokens)

	for _, tok := range tokens {
		args := []string{"apim", "user", "token", "delete", userID, tok.ID, "-o", "json"}
		dry := runCLI(t, "ro-matrix", CLIOpts{}, "gctl", append(args, "--dry-run")...)

		var plan struct {
			ConfirmToken string `json:"confirmToken"`
		}

		_ = json.Unmarshal([]byte(dry.Stdout), &plan)

		if d := runCLI(t, "ro-matrix", CLIOpts{}, "gctl", append(args, "--confirm", plan.ConfirmToken)...); d.Code != 0 {
			t.Errorf("RESTORE-FAILED: token delete exit %d", d.Code)
		}
	}
}

// secs1Report writes the matrix (exit codes only) to the evidence folder
// and logs the counts per exit code.
func secs1Report(t *testing.T, matrix map[string]int) {
	t.Helper()

	data, _ := json.MarshalIndent(matrix, "", "  ")
	_ = os.MkdirAll(evidenceDir, 0o700)
	_ = os.WriteFile(filepath.Join(evidenceDir, "secs1-matrix.json"), data, 0o600)

	byCode := map[int][]string{}
	for leaf, code := range matrix {
		byCode[code] = append(byCode[code], leaf)
	}

	codes := make([]int, 0, len(byCode))
	for c := range byCode {
		codes = append(codes, c)
	}

	sort.Ints(codes)

	for _, c := range codes {
		sort.Strings(byCode[c])
		t.Logf("least-privilege matrix: exit %d: %d command(s)", c, len(byCode[c]))
	}

	for _, leaf := range []string{"gctl ai guardrail create", "gctl ai llm-proxy create", "gctl ai identity provider create"} {
		if matrix[leaf] == 0 {
			t.Errorf("least-privilege matrix: %s succeeded with the read-only token", leaf)
		}
	}
}
