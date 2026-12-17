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

package api

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/testutil"
)

// The imperative create, import and update commands point to the
// declarative path with a PROXY manifest (R2-D1).
func TestCreateImportUpdateHelpLinkDeclarativePath(t *testing.T) {
	tc := testutil.NewFactory(&testutil.NoOpClient)

	for name, long := range map[string]string{
		"create": newCreateCmd(tc.Factory).Long,
		"import": newImportCmd(tc.Factory).Long,
		"update": newUpdateCmd(tc.Factory).Long,
	} {
		for _, want := range []string{"gctl ai apply", "gctl ai diff", "gctl ai export ApiV4Definition", "type: PROXY", "valueFrom.env"} {
			if !strings.Contains(long, want) {
				t.Errorf("%s --help lacks %q", name, want)
			}
		}
	}
}

// The manifest in the help is YAML of an ApiV4Definition PROXY with a
// STANDARD plan; e2e D15.H1 runs it through the server dry run.
func TestDeclarativeHelpManifestParses(t *testing.T) {
	manifest := helpManifest(t)

	var doc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Spec       struct {
			Hrid           string           `yaml:"hrid"`
			Type           string           `yaml:"type"`
			LifecycleState string           `yaml:"lifecycleState"`
			Listeners      []map[string]any `yaml:"listeners"`
			EndpointGroups []map[string]any `yaml:"endpointGroups"`
			Plans          []struct {
				Mode   string `yaml:"mode"`
				Status string `yaml:"status"`
			} `yaml:"plans"`
		} `yaml:"spec"`
	}

	if err := yaml.Unmarshal([]byte(manifest), &doc); err != nil {
		t.Fatalf("help manifest is not YAML: %v\n%s", err, manifest)
	}

	if doc.APIVersion != "gravitee.io/v1alpha1" || doc.Kind != "ApiV4Definition" || doc.Spec.Type != "PROXY" ||
		doc.Spec.Hrid == "" || len(doc.Spec.Listeners) != 1 || len(doc.Spec.EndpointGroups) != 1 ||
		len(doc.Spec.Plans) != 1 || doc.Spec.Plans[0].Mode != "STANDARD" {
		t.Fatalf("unexpected manifest: %+v", doc)
	}
}

// helpManifest cuts the indented manifest out of declarativeHelp, dedented.
func helpManifest(t *testing.T) string {
	t.Helper()

	_, rest, ok := strings.Cut(declarativeHelp, "(weather.yaml):\n\n")
	if !ok {
		t.Fatal("no manifest in the help")
	}

	body, _, _ := strings.Cut(rest, "\n\n")

	var b strings.Builder

	for _, line := range strings.Split(body, "\n") {
		b.WriteString(strings.TrimPrefix(line, "  ") + "\n")
	}

	return b.String()
}
