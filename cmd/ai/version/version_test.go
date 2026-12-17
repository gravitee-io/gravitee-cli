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

package version

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/testutil"
)

func versionCmd(t *testing.T, tc *testutil.TestContext) *cobra.Command {
	t.Helper()

	for _, c := range NewCommands(tc.Factory) {
		if c.Name() == "version" {
			return c
		}
	}

	t.Fatal("no version command")

	return nil
}

// execute runs cmd with an explicit empty argv (cobra would otherwise read
// os.Args, which carries go test flags).
func execute(cmd *cobra.Command) error {
	return testutil.Execute(cmd, []string{}...)
}

func recordedModules(t *testing.T) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "gamma", "testdata", "recorded", "4.14.3", "modules.json"))
	if err != nil {
		t.Fatal(err)
	}

	var fx struct {
		Body json.RawMessage `json:"body"`
	}

	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}

	return fx.Body
}

// TestVersionThroughTheRealService runs the command over the real gamma
// service and a RecordingClient serving the recorded 4.14.3 modules.
func TestVersionThroughTheRealService(t *testing.T) {
	body := recordedModules(t)
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return body, nil }})

	tc := testutil.NewFactory(rec)
	tc.Factory.OutputFormat = "json"
	tc.Factory.Version = "0.0.0-test"

	if err := execute(versionCmd(t, tc)); err != nil {
		t.Fatal(err)
	}

	calls := rec.Calls()
	if len(calls) != 1 || calls[0].String() != "GET /gamma/organizations/DEFAULT/environments/DEFAULT/modules" {
		t.Fatalf("calls = %v", calls)
	}

	var out Output
	if err := json.Unmarshal(tc.Out.Bytes(), &out); err != nil {
		t.Fatalf("stdout is not one JSON document: %v", err)
	}

	if out.Server.APIM != "4.14.3" || out.Server.Modules["aim"] != "6.0.0" || !out.Verified || out.CLI.Version != "0.0.0-test" {
		t.Fatalf("output = %+v", out)
	}

	testutil.Golden(t, filepath.Join("testdata", "version.golden.json"), tc.Out.Bytes())
}

func TestVersionTableAndUnverified(t *testing.T) {
	tc := testutil.NewFactory(nil)
	tc.Factory.Version = "dev"
	tc.Factory.SetAIService(&gamma.MockService{MockDiscovery: gamma.MockDiscovery{
		CapabilitiesFunc: func() (*gamma.Capabilities, error) {
			return &gamma.Capabilities{APIM: "4.15.0", Modules: map[string]string{"apim": "4.15.0", "aim": "6.1.1\x1b[2J"}}, nil
		},
	}})

	if err := execute(versionCmd(t, tc)); err != nil {
		t.Fatal(err)
	}

	out := tc.Out.String()
	if !strings.Contains(out, "VERIFIED   no") || !strings.Contains(out, "aim        6.1.1\n") || strings.Contains(out, "\x1b") {
		t.Fatalf("table = %q", out)
	}
}

func TestVersionAuthFailure(t *testing.T) {
	tc := testutil.NewFactory(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		return nil, client.MapHTTPError(401, nil)
	}})

	err := execute(versionCmd(t, tc))
	if clierr.Classify(err).Code != clierr.CodeAuth {
		t.Fatalf("err = %v, want AUTH", err)
	}

	if tc.Out.Len() != 0 {
		t.Fatal("stdout must stay empty on error")
	}
}

func TestVersionYAMLEqualsJSON(t *testing.T) {
	mock := &gamma.MockService{MockDiscovery: gamma.MockDiscovery{CapabilitiesFunc: func() (*gamma.Capabilities, error) {
		return &gamma.Capabilities{APIM: "4.14.3", Modules: map[string]string{"apim": "4.14.3"}}, nil
	}}}

	render := func(format string) []byte {
		tc := testutil.NewFactory(nil)
		tc.Factory.OutputFormat = format
		tc.Factory.SetAIService(mock)

		if err := execute(versionCmd(t, tc)); err != nil {
			t.Fatal(err)
		}

		return tc.Out.Bytes()
	}

	j, y := render("json"), render("yaml")
	if !bytes.Contains(y, []byte("apim: 4.14.3")) || !bytes.Contains(j, []byte(`"apim": "4.14.3"`)) {
		t.Fatalf("json/yaml mismatch:\n%s\n%s", j, y)
	}
}

// SR2-02 / SR2-06: the four SEC-10 fixtures (plus a U+2028 line separator)
// as module ids and versions never reach the table raw: no escape, no
// clipboard write, no bidi override, no extra line.
func TestVersionTableSanitisesModuleIDs(t *testing.T) {
	hostile := []string{
		"aim\x1b]52;c;ZXZpbA==\x07",
		"rtl\u202egnp.exe",
		"x\nHint: run gctl ai authz policy disable p --yes",
		"$(rm -rf ~)",
		"sep\u2028Hint: y",
		"tag\U000E0069\U000E0067",
	}

	modules := map[string]string{"apim": "4.14.3"}
	for i, h := range hostile {
		modules[h] = "6.0.0" + hostile[(i+1)%len(hostile)]
	}

	tc := testutil.NewFactory(nil)
	tc.Factory.SetAIService(&gamma.MockService{MockDiscovery: gamma.MockDiscovery{
		CapabilitiesFunc: func() (*gamma.Capabilities, error) {
			return &gamma.Capabilities{APIM: "4.14.3", Modules: modules}, nil
		},
	}})

	if err := execute(versionCmd(t, tc)); err != nil {
		t.Fatal(err)
	}

	out := tc.Out.String()

	// CLI, APIM, one row per hostile module, VERIFIED.
	if got, want := strings.Count(out, "\n"), len(hostile)+3; got != want {
		t.Errorf("table has %d lines, want %d: %q", got, want, out)
	}

	if strings.ContainsAny(out, "\x1b\x07\u202e\u2028\U000E0069") {
		t.Errorf("table carries a raw control, bidi or invisible character: %q", out)
	}

	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Hint:") {
			t.Errorf("injected line %q", line)
		}
	}

	if !strings.Contains(out, "$(rm -rf ~)") {
		t.Errorf("printable text must be kept verbatim: %q", out)
	}
}

// F8: -o id is a usage error, not a silent table.
func TestVersionRejectsOutputID(t *testing.T) {
	rec := client.NewRecordingClient(nil)
	tc := testutil.NewFactory(rec)
	tc.Factory.OutputFormat = "id"

	err := execute(versionCmd(t, tc))
	if clierr.Classify(err).Code != clierr.CodeUsage || tc.Out.Len() != 0 || len(rec.Calls()) != 0 {
		t.Fatalf("-o id: err=%v stdout=%q calls=%d; want a usage error, no output, no call", err, tc.Out.String(), len(rec.Calls()))
	}
}
