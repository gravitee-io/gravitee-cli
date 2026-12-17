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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
)

// maskCall is a call that masks a secret a command prints.
var maskCall = regexp.MustCompile(`\b(maskApp|secretout\.MaskPaths|secretout\.MaskValue|maskClientSecret|maskKeys?|DeliverToken)\(`)

// maskHelpers define a masking helper (their callers declare the fields)
// or mask a value they never print.
var maskHelpers = map[string]string{
	"am/app/secrets.go":          "defines maskApp",
	"apim/apikey/helpers.go":     "defines maskKey and maskKeys",
	"apim/application/secret.go": "defines maskClientSecret (addSecretFileFlag declares)",
	"am/domain/apply.go":         "writes a created app's secret to a file; prints its own report, not the app",
}

// FB-E6 (V-GA-01): every source file under cmd/ that masks a secret in
// what it prints also declares the masked paths, so `gctl commands --json`
// marks them secret: true.
func TestEveryMaskingCommandDeclaresSecretOutputFields(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}

		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		src := string(b)
		if !maskCall.MatchString(src) || maskHelpers[filepath.ToSlash(path)] != "" {
			return nil
		}

		if !strings.Contains(src, "SecretOutputFields(") && !strings.Contains(src, "addSecretFileFlag(") {
			t.Errorf("%s masks a secret but declares no cmdmeta.SecretOutputFields", path)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The leaves the security review named carry the annotation, in both
// binaries where they exist. (am app settings is not registered in the
// command tree; its constructor declares the fields too.)
func TestNamedSecretLeavesAreAnnotated(t *testing.T) {
	leaves := map[string]string{
		"am app secret list": "[].secret",
		"am app change-type": "settings.oauth.clientSecret", "am token list": "[].token", "am token create": "token",
		"am org user-token create": "token", "am org user-token list": "[].token",
		"apim application get": "settings.oauth.clientSecret", "apim application create": "settings.oauth.clientSecret",
		"apim application update": "settings.oauth.clientSecret",
	}

	for name, root := range map[string]*cobra.Command{"gctl": NewRootCmd("t"), "gctl-ro": NewRootCmdRO("t")} {
		for path, want := range leaves {
			c, _, err := root.Find(strings.Fields(path))
			if err != nil || c.CommandPath() != "gctl "+path && c.CommandPath() != "gctl-ro "+path {
				if name == "gctl" {
					t.Errorf("gctl: %s not found", path)
				}

				continue
			}

			if !strings.Contains(c.Annotations[cmdmeta.KeySecretOutputFields], want) {
				t.Errorf("%s: %s declares %q, want %s", name, path, c.Annotations[cmdmeta.KeySecretOutputFields], want)
			}
		}
	}
}
