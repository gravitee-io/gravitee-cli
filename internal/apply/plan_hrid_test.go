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

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
)

// an exported plan without an hrid gets one from its name, unique within
// the API, and loses its source id; a plan's own hrid is kept.
func TestExportGivesPlansAnHrid(t *testing.T) {
	body := map[string]any{"plans": []any{
		map[string]any{"id": "p-1", "name": "Gold Plan"},
		map[string]any{"id": "p-2", "name": "gold plan"},
		map[string]any{"id": "p-3", "name": "Kept", "hrid": "gold-plan-2"},
		map[string]any{"id": "p-4", "name": "A"},
		map[string]any{"id": "p-5"},
		"not a plan",
	}}

	w := exportPlans(body)

	var got []string

	plans, _ := body["plans"].([]any)
	for _, p := range plans[:5] {
		pm, _ := p.(map[string]any)
		if _, ok := pm["id"]; ok {
			t.Fatalf("the source id is kept: %v", pm)
		}

		h, _ := pm["hrid"].(string)
		got = append(got, h)
	}

	if strings.Join(got, ",") != "gold-plan,gold-plan-3,gold-plan-2,plan-a,plan" {
		t.Fatalf("hrids = %v", got)
	}

	if len(w) != 1 || !strings.Contains(w[0], "gold-plan (/plans/0), gold-plan-3 (/plans/1)") || !strings.Contains(w[0], "planHrid") {
		t.Fatalf("warnings = %v", w)
	}

	if exportPlans(map[string]any{"plans": []any{map[string]any{"hrid": "x-1"}}}) != nil {
		t.Fatal("a warning without a derived hrid")
	}
}

// the console export of an API carries plan hrids a Subscription in the
// same set can reference; one that names no declared plan is refused at load.
func TestConsoleExportPlansAreReferencedBySubscriptions(t *testing.T) {
	const uuid = "6c530064-0b2c-4004-9300-640b2ca00499"

	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		return []byte(`{"id": "` + uuid + `", "name": "llm-1", "type": "LLM_PROXY",
			"plans": [{"id": "src-plan-id", "name": "Partner Keys", "security": {"type": "API_KEY"}}]}`), nil
	}})

	x, err := FromConsole(automation.NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}), "llm-proxy", uuid, "")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(strings.Join(x.Warnings, "\n"), "partner-keys (/plans/0)") {
		t.Fatalf("warnings = %v", x.Warnings)
	}

	api := mustYAML(t, x.Manifest("spec"))
	sub := strings.Replace(subYAML, "plan-1", "partner-keys", 1)

	if _, lerr := Load([]string{"-"}, strings.NewReader(api+"---\n"+sub)); lerr != nil {
		t.Fatalf("the subscription does not load with the exported plan hrid: %v", lerr)
	}

	_, err = Load([]string{"-"}, strings.NewReader(api+"---\n"+subYAML))
	if err == nil || clierr.Classify(err).Code != clierr.CodeUsage ||
		!strings.Contains(err.Error(), `references plan "plan-1", which ApiV4Definition/llm-1 (stdin#1) does not declare: its plans are partner-keys`) {
		t.Fatalf("err = %v", err)
	}

	// An API without plan hrids, a reference and an API outside the set
	// are left to the server.
	noHrid := strings.Replace(apiYAML, "hrid: plan-1, ", "", 1)
	if _, err := Load([]string{"-"}, strings.NewReader(noHrid+"---\n"+subYAML)); err == nil || !strings.Contains(err.Error(), "declares no plan with an hrid") {
		t.Fatalf("no plan hrids: %v", err)
	}

	ref := strings.Replace(subYAML, "planHrid: plan-1", "planHrid: '${ref:x}'", 1)
	for _, set := range []string{noHrid + "---\n" + ref, subYAML} {
		if _, err := Load([]string{"-"}, strings.NewReader(set)); err != nil {
			t.Fatalf("left to the server: %v", err)
		}
	}
}

func mustYAML(t *testing.T, v any) string {
	t.Helper()

	data, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
