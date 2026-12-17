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

package aicmd

import (
	"testing"

	"github.com/spf13/cobra"
)

func targetCmd(t *testing.T, args ...string) *cobra.Command {
	t.Helper()

	root := &cobra.Command{Use: "gctl"}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")

	leaf := &cobra.Command{Use: "leaf", RunE: func(*cobra.Command, []string) error { return nil }}
	root.AddCommand(leaf)
	root.SetArgs(append([]string{"leaf"}, args...))

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	return leaf
}

// TestTargetConflictMatrix is the SEC-07 env x flag matrix.
func TestTargetConflictMatrix(t *testing.T) {
	tests := []struct {
		env      map[string]string
		name     string
		args     []string
		wantCode int
	}{
		{name: "context flag alone", args: []string{"--context", "dev"}},
		{name: "context flag with env creds", env: map[string]string{EnvAPIMURL: "https://x.example.com", EnvAPIMToken: "t"}, args: []string{"--context", "dev"}, wantCode: 2},
		{name: "env creds without context flag", env: map[string]string{EnvAPIMURL: "https://x.example.com", EnvAPIMToken: "t"}},
		{name: "url without token is not env mode", env: map[string]string{EnvAPIMURL: "https://x.example.com"}, args: []string{"--context", "dev"}},
		{name: "conflicting org", env: map[string]string{EnvOrg: "A"}, args: []string{"--org", "B"}, wantCode: 2},
		{name: "equal org", env: map[string]string{EnvOrg: "A"}, args: []string{"--org", "A"}},
		{name: "conflicting env", env: map[string]string{EnvEnv: "A"}, args: []string{"--env", "B"}, wantCode: 2},
		{name: "env var without flag", env: map[string]string{EnvEnv: "A"}},
		{name: "flag without env var", args: []string{"--env", "B"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{EnvAPIMURL, EnvAPIMToken, EnvOrg, EnvEnv} {
				t.Setenv(k, tt.env[k])
			}

			if got := code(CheckTargetConflict(targetCmd(t, tt.args...))); got != tt.wantCode {
				t.Fatalf("exit = %d, want %d", got, tt.wantCode)
			}
		})
	}
}

func TestTargetOfStripsUserinfoAndKeepsBasePath(t *testing.T) {
	f, _ := testFactory(nil, "prod", true)

	got := TargetOf(f)
	want := Target{Context: "prod", Host: "https://apim.example.com:8443", BasePath: "/base", Org: "DEFAULT", Env: "DEFAULT", Protected: true}

	if got != want {
		t.Fatalf("TargetOf = %+v, want %+v", got, want)
	}
}

func TestBasePathNormalisation(t *testing.T) {
	for raw, want := range map[string]string{
		"https://h.example.com":              "",
		"https://h.example.com/":             "",
		"https://h.example.com/prod":         "/prod",
		"https://h.example.com/prod/":        "/prod",
		"https://h.example.com//prod/./x/..": "/prod",
		"https://u:p@h.example.com/prod?q=1": "/prod",
		"not a url":                          "",
	} {
		if got := basePath(raw); got != want {
			t.Errorf("basePath(%q) = %q, want %q", raw, got, want)
		}
	}
}
