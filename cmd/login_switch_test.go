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

package cmd

import (
	"bytes"
	"strings"
	"testing"

	contextcmd "gravitee.io/gctl/cmd/context"
	"gravitee.io/gctl/internal/config"
)

func seededConfig() *config.Config {
	return &config.Config{Current: "local", Contexts: map[string]*config.Context{
		"local": {Org: "DEFAULT", Env: "DEFAULT", APIM: &config.ProductConfig{URL: "https://local.example.com", Token: "t"}},
	}}
}

// FB-07: login keeps making the context current (upstream behaviour) but
// says on stderr that it switched away from another one.
func TestLoginSwitchIsAnnounced(t *testing.T) {
	f, _ := setupInteractiveTest(t, seededConfig(), "")

	cmd := newLoginProductCmd(f, "apim")
	cmd.SetArgs([]string{"--url", "https://poc.example.com", "--token", "tok", "--context", "poc"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	saved, _ := config.LoadFrom(f.ConfigPath)
	if saved.Current != "poc" {
		t.Fatalf("current = %q", saved.Current)
	}

	eb, _ := f.IOStreams.Err.(*bytes.Buffer)
	if errOut := eb.String(); !strings.Contains(errOut, "changed from 'local' to 'poc'") || !strings.Contains(errOut, "--no-use") {
		t.Fatalf("stderr = %q", eb.String())
	}
}

// --no-use saves without switching; no notice. Re-login of the current
// context with --no-use keeps it current.
func TestLoginNoUse(t *testing.T) {
	f, out := setupInteractiveTest(t, seededConfig(), "")

	cmd := newLoginProductCmd(f, "apim")
	cmd.SetArgs([]string{"--url", "https://poc.example.com", "--token", "tok", "--context", "poc", "--no-use"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	saved, _ := config.LoadFrom(f.ConfigPath)
	if saved.Current != "local" || saved.Contexts["poc"] == nil || !strings.Contains(out.String(), "current context is unchanged") {
		t.Fatalf("current = %q, out = %s", saved.Current, out.String())
	}

	if eb, _ := f.IOStreams.Err.(*bytes.Buffer); strings.Contains(eb.String(), "changed from") {
		errOut := eb.String()
		t.Fatalf("stderr = %q", errOut)
	}

	f2, out2 := setupInteractiveTest(t, seededConfig(), "")
	cmd = newLoginProductCmd(f2, "apim")
	cmd.SetArgs([]string{"--url", "https://local.example.com", "--token", "tok2", "--context", "local", "--no-use"})

	if err := cmd.Execute(); err != nil || !strings.Contains(out2.String(), "set as current") {
		t.Fatalf("relogin: %v %s", err, out2.String())
	}
}

// FB-08: a new context stores the org and env it uses (DEFAULT when not
// given); an existing value is kept unless --org/--env is passed.
func TestLoginStoresDefaultOrgEnv(t *testing.T) {
	f, _ := setupInteractiveTest(t, nil, "")

	cmd := newLoginProductCmd(f, "apim")
	cmd.SetArgs([]string{"--url", "https://poc.example.com", "--token", "tok", "--context", "poc"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	saved, _ := config.LoadFrom(f.ConfigPath)
	if c := saved.Contexts["poc"]; c.Org != "DEFAULT" || c.Env != "DEFAULT" {
		t.Fatalf("stored org/env = %q/%q", c.Org, c.Env)
	}

	cfg := seededConfig()
	cfg.Contexts["local"].Org, cfg.Contexts["local"].Env = "ORG2", "ENV2"
	f2, _ := setupInteractiveTest(t, cfg, "")
	cmd = newLoginProductCmd(f2, "apim")
	cmd.SetArgs([]string{"--url", "https://local.example.com", "--token", "tok2", "--context", "local"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	saved, _ = config.LoadFrom(f2.ConfigPath)
	if c := saved.Contexts["local"]; c.Org != "ORG2" || c.Env != "ENV2" {
		t.Fatalf("kept org/env = %q/%q", c.Org, c.Env)
	}
}

// context list shows DEFAULT for a context stored without org/env.
func TestContextListShowsDefaults(t *testing.T) {
	cfg := seededConfig()
	cfg.Contexts["old"] = &config.Context{APIM: &config.ProductConfig{URL: "https://old.example.com", Token: "t"}}

	f, out := setupInteractiveTest(t, cfg, "")
	f.OutputFormat = "json"

	cmd := contextcmd.NewContextCmd(f)
	cmd.PersistentFlags().StringVarP(&f.OutputFormat, "output", "o", "json", "")
	cmd.SetArgs([]string{"list", "-o", "json"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	if strings.Count(out.String(), `"DEFAULT"`) < 4 {
		t.Fatalf("out = %s", out.String())
	}
}
