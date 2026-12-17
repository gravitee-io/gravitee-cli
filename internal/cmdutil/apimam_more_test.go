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

package cmdutil

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func apiArgCmd(f *factory.Factory, got *string) *cobra.Command {
	cmd := &cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }}
	AddAPIFlagOrArg(f, cmd, got)

	return cmd
}

func TestAddAPIFlagOrArg(t *testing.T) {
	f := &factory.Factory{}
	f.SetAPIMService(&apim.MockService{ResolveAPIFunc: func(p string) (string, error) {
		if p == "/weather" {
			return "api-1", nil
		}

		return p, nil
	}})

	for _, c := range []struct {
		args    []string
		want    string
		wantErr string
	}{
		{[]string{"/weather"}, "api-1", ""},
		{[]string{"--api", "api-2"}, "api-2", ""},
		{[]string{"api-2", "--api", "api-2"}, "api-2", ""},
		{[]string{"api-1", "--api", "api-2"}, "", "different APIs"},
		{nil, "", "--api <apiId>"},
		{[]string{" "}, "", "cannot be empty"},
		{[]string{"a", "b"}, "", "accepts at most 1 arg"},
	} {
		var got string

		cmd := apiArgCmd(f, &got)
		cmd.SetArgs(c.args)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true

		err := cmd.Execute()
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%v: err %v, want %q", c.args, err, c.wantErr)
			}

			continue
		}

		if err != nil || got != c.want {
			t.Errorf("%v: got %q err %v", c.args, got, err)
		}
	}
}

func TestAddAPIFlagHintsOnAnArgument(t *testing.T) {
	var id string

	cmd := &cobra.Command{Use: "get", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return nil }}
	AddAPIFlag(cmd, &id)
	cmd.SetArgs([]string{"api-1"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true

	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "pass the API with --api <apiId>") {
		t.Fatalf("err %v", err)
	}
}

func TestSmallHelpers(t *testing.T) {
	f := &factory.Factory{Resolved: &config.ResolvedContext{Name: "env", URL: "https://apim.example.com", Org: "O", Env: "E", Domain: "D", Type: "am"}}

	if V2EnvPath(f, "apis") != "/management/v2/environments/E/apis" || !strings.Contains(V1EnvPath(f, "apis"), "/organizations/O/environments/E/apis") ||
		!strings.Contains(AMEnvPath(f, "domains"), "/E/") || !strings.Contains(AMDomainPath(f, "apps"), "/D/") ||
		!strings.Contains(AMDomainPathFor(f, "X", "apps"), "/X/") {
		t.Error("path helpers")
	}

	if h := ContextHeader(f, "apim"); !strings.Contains(h, "GCTL_APIM_URL") || ContextHeader(&factory.Factory{}, "apim") != "" {
		t.Errorf("header %q", h)
	}

	if err := RequireAMDomain(f); err != nil {
		t.Error(err)
	}

	f.Resolved.Domain = ""
	if err := RequireAMDomain(f); err == nil {
		t.Error("no domain accepted")
	}
}

func TestFieldHelpers(t *testing.T) {
	if StringField(map[string]any{"n": float64(3)}, "n") != "3" || StringField("x", "n") != "" || StringField(map[string]any{}, "n") != "" {
		t.Error("StringField")
	}

	if TimestampField(map[string]any{"t": float64(0)}, "t") != "1970-01-01T00:00:00Z" || TimestampField(map[string]any{"t": "s"}, "t") != "s" ||
		TimestampField(map[string]any{"t": true}, "t") != "true" || TimestampField(1, "t") != "" || TimestampField(map[string]any{}, "t") != "" {
		t.Error("TimestampField")
	}

	if ValidateEnum("A", "x", []string{"A"}) != nil || ValidateEnum("B", "x", []string{"A"}) == nil {
		t.Error("ValidateEnum")
	}
}

func TestPaginationOutputAndFileHelpers(t *testing.T) {
	f := &factory.Factory{}

	var out, errOut bytes.Buffer

	p := printer.New(printer.FormatTable, &out, &errOut, false, false)
	PrintPaginationHint(p, 1, 10, 3, 25, 10, false)
	PrintPaginationHint(p, 3, 10, 3, 25, 5, false)
	PrintPaginationHint(p, 1, 10, 1, 0, 0, false)

	if !strings.Contains(out.String()+errOut.String(), "--all") {
		t.Errorf("pagination hint %q", out.String()+errOut.String())
	}

	cmd := &cobra.Command{}
	AddOutputFlags(cmd, f)

	if cmd.PersistentFlags().Lookup("output") == nil {
		t.Error("AddOutputFlags")
	}

	file := filepath.Join(t.TempDir(), "a.json")
	_ = os.WriteFile(file, []byte(`{"a":1}`), 0o600)

	if data, err := ReadJSONFile(file); err != nil || string(data) == "" {
		t.Errorf("ReadJSONFile: %v", err)
	}
}

func TestResolvePasswordFromStdin(t *testing.T) {
	if pw, err := ResolvePassword("", true, "", strings.NewReader("s3\n"), &bytes.Buffer{}); err != nil || pw != "s3" {
		t.Fatalf("%q %v", pw, err)
	}

	if pw, err := ResolvePassword("flag", false, "", nil, &bytes.Buffer{}); err != nil || pw != "flag" {
		t.Fatalf("%q %v", pw, err)
	}

	for _, in := range []string{"", "\n"} {
		if _, err := ResolvePassword("", true, "", strings.NewReader(in), &bytes.Buffer{}); err == nil {
			t.Errorf("stdin %q accepted", in)
		}
	}

	if _, err := ResolvePassword("x", true, "", strings.NewReader("y\n"), &bytes.Buffer{}); err == nil {
		t.Error("both sources accepted")
	}

	// Not a terminal under go test: the prompt refuses.
	if _, err := ResolvePassword("", false, "", nil, &bytes.Buffer{}); err == nil {
		t.Error("no source accepted")
	}
}

func TestSetupConfigLoadsOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	f := &factory.Factory{}
	if err := SetupConfig(f); err != nil || f.Config == nil || f.ConfigPath == "" {
		t.Fatalf("%v", err)
	}

	cfg := f.Config
	if err := SetupConfig(f); err != nil || f.Config != cfg {
		t.Fatal("config reloaded")
	}
}
