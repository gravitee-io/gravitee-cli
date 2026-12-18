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

package apply

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/cmdmeta"
)

// anthropicSource is an anthropic provider as the server reads it back:
// the anthropic-version under apiVersion, no anthropicVersion.
func anthropicSource() map[string]any {
	return map[string]any{"id": "src-1", "name": "Claude", "slug": "claude", "visibility": "PRIVATE",
		"connection": map[string]any{"type": "anthropic", "targetUri": "https://llm.example.com",
			"apiVersion": "2023-06-01", "deploymentName": nil},
		"models": []any{map[string]any{"id": "m-1", "name": "claude-x", "taskType": "CHAT"}}}
}

// An anthropic Provider round-trips: the export writes anthropicVersion
// (the write field), apply sends it, and a second diff of the same
// manifest against the read-back (apiVersion) is a noop.
func TestAnthropicProviderRoundTrip(t *testing.T) {
	src := newMemStack()
	src.modules["modules/aim/providers"] = []map[string]any{anthropicSource()}

	srcEng, _ := engineOn(src)

	x, err := ExportObject(srcEng.Auto, "Provider", "", "claude")
	if err != nil {
		t.Fatal(err)
	}

	conn, _ := x.Body["connection"].(map[string]any)
	if conn["anthropicVersion"] != "2023-06-01" || conn["apiVersion"] != nil {
		t.Fatalf("exported connection = %v", conn)
	}

	data, err := yaml.Marshal(x.Manifest("gko"))
	if err != nil {
		t.Fatal(err)
	}

	files := map[string]string{"p.yaml": string(data)}
	dst := newMemStack()

	e, rec := engineOn(dst)
	res := planOf(t, e, loadYAML(t, files))

	if it := res.Items[0]; it.Action != ActionCreate {
		t.Fatalf("plan = %+v", it)
	}

	e.Run(res, false)

	if res.Summary.Failed != 0 {
		t.Fatalf("apply failed: %s", res.Items[0].Error)
	}

	if got := strings.Join(mutating(rec), "\n"); !strings.Contains(got, "POST "+gammaEnv+"modules/aim/providers") {
		t.Fatalf("writes = %s", got)
	}

	// The fake stored the read shape (apiVersion), as the server does.
	stored, _ := dst.modules["modules/aim/providers"][0]["connection"].(map[string]any)
	if stored["apiVersion"] != "2023-06-01" || stored["anthropicVersion"] != nil {
		t.Fatalf("stored connection = %v", stored)
	}

	e2, rec2 := engineOn(dst)
	res2 := planOf(t, e2, loadYAML(t, files))

	if it := res2.Items[0]; it.Action != ActionNoop || it.Tier != cmdmeta.TierWrite || len(it.Diff) != 0 {
		t.Fatalf("second diff = %+v", it)
	}

	e2.Run(res2, false)

	if got := mutating(rec2); len(got) != 0 {
		t.Fatalf("second apply writes %v", got)
	}
}

// A manifest in the read shape (apiVersion, as older exports wrote it)
// applies too, and a version change is an update of anthropicVersion.
func TestAnthropicProviderReadShapeManifest(t *testing.T) {
	manifest := func(version string) map[string]string {
		return map[string]string{"p.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: Provider\nspec:\n" +
			"  name: Claude\n  slug: claude\n  visibility: PRIVATE\n" +
			"  connection: {type: anthropic, targetUri: https://llm.example.com, apiVersion: \"" + version + "\"}\n"}
	}

	stack := newMemStack()

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, manifest("2023-06-01")))
	e.Run(res, false)

	if res.Summary.Failed != 0 {
		t.Fatalf("apply failed: %s", res.Items[0].Error)
	}

	e2, _ := engineOn(stack)
	if it := planOf(t, e2, loadYAML(t, manifest("2023-06-01"))).Items[0]; it.Action != ActionNoop {
		t.Fatalf("second diff = %+v", it)
	}

	e3, _ := engineOn(stack)
	it := planOf(t, e3, loadYAML(t, manifest("2024-01-01"))).Items[0]

	if it.Action != ActionUpdate || len(it.Diff) != 1 || it.Diff[0].Path != "/connection/anthropicVersion" {
		t.Fatalf("version change = %+v", it)
	}

	e3.Run(&Result{Items: []*Item{it}}, false)

	stored, _ := stack.modules["modules/aim/providers"][0]["connection"].(map[string]any)
	if it.Status != StatusApplied || stored["apiVersion"] != "2024-01-01" {
		t.Fatalf("status %s, stored %v (%s)", it.Status, stored, it.Error)
	}
}
