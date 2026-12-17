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

package catalog_test

import (
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/clierr"
)

// TestHintsNeverCarryAnUnsafeServerID (SEC-WP5C1-01, SEC-10): the three
// hints that name an id from a server answer (source create of a taken
// name, source delete with a bound agent, model/knowledge create of a taken
// key) print the id only when it is safe to paste into a shell; a server id
// with quotes, spaces or shell characters becomes a placeholder.
func TestHintsNeverCarryAnUnsafeServerID(t *testing.T) {
	const evil = `x';touch${IFS}pwn;'`

	srcDef := writeFile(t, "def.yaml", "type: mcp-server\nname: gp\nurl: https://mcp.example.com/a\n")
	modelDef := writeFile(t, "model.yaml", "name: m\nqueryName: q\nprovider: example\n")

	stored := func(id string) string {
		return kt.Sprintf(`{"id":%q,"sourceKind":"mcp.server","definition":{"type":"mcp-server","name":"gp","url":"https://other.example.com/b"}}`, id)
	}
	model := func(id string) string {
		return kt.Sprintf(`{"id":%q,"kind":"model","sourceId":"s-1","definition":{"name":"another","queryName":"q","provider":"example"}}`, id)
	}

	cases := []struct {
		name, placeholder string
		args              []string
		fake              func(id string) *kt.Fake
	}{
		{"source create of a taken name", "<id from error.details>",
			[]string{"catalog", "source", "create", "--kind", "mcp.server", "--definition-file", srcDef},
			func(id string) *kt.Fake { return kt.New().On("GET", sources+`\?.*`, kt.OK(page(stored(id)))) }},
		{"source delete with a bound agent", "<agentId from error.details>",
			[]string{"catalog", "source", "delete", "s-1", "--yes"},
			func(id string) *kt.Fake {
				return kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("mcp.server", "old", "2026-01-01T00:00:00Z"))).
					On("GET", agentsOfS1, kt.OK(page(kt.Sprintf(`{"id":%q}`, id)))).
					On("GET", cat+`/agents/[^?]+/identity`, kt.OK(`{"source":"EXTERNAL_PROVIDER","clientId":"c"}`))
			}},
		{"model create of a taken queryName", "<id from error.details>",
			[]string{"catalog", "model", "create", "--source", "s-1", "--definition-file", modelDef},
			func(id string) *kt.Fake {
				return kt.New().On("GET", cat+`/models\?.*`, kt.OK(page(model(id)))).On("GET", cat+`/models/[^?]+`, kt.OK(model(id)))
			}},
	}

	for _, c := range cases {
		for _, id := range []string{evil, "safe-id-1"} {
			fk := c.fake(id)

			res := run(t, fk, c.args...)
			hint := clierr.Classify(res.Err).Hint

			if res.Code != 6 || len(fk.Mutating()) != 0 {
				t.Fatalf("%s (%s): exit %d, mutating %v: %v", c.name, id, res.Code, fk.Mutating(), res.Err)
			}

			if id == evil && (strings.Contains(hint, "touch") || strings.Contains(hint, "'x") || !strings.Contains(hint, c.placeholder)) {
				t.Fatalf("%s: the hint carries the server id: %q", c.name, hint)
			}

			if id != evil && !strings.Contains(hint, id) {
				t.Fatalf("%s: a safe id is not in the hint: %q", c.name, hint)
			}
		}
	}
}

// TestSourceTestScrubsASecretInsideAJSONStringConfiguration (SEC-WP5C1-02,
// SEC-03): an agent-provider configuration is a JSON string; a secret inside
// it is registered before the call, so a server error that echoes it
// reaches no stream. Control: the secret in a plain object.
func TestSourceTestScrubsASecretInsideAJSONStringConfiguration(t *testing.T) {
	const secret = "synthetic-client-secret-5c1"

	for name, doc := range map[string]string{
		"json string": `{"providerId":"azure-foundry","configuration":"{\"authentication\":{\"clientSecret\":\"` + secret + `\"}}"}`,
		"object":      `{"providerId":"azure-foundry","configuration":{"authentication":{"clientSecret":"` + secret + `"}}}`,
	} {
		file := writeFile(t, "test.json", doc)
		fk := kt.New().On("POST", sources+"/_test", kt.Status(400, `{"message":"invalid configuration: clientSecret `+secret+` rejected"}`))

		res := run(t, fk, "catalog", "source", "test", "-f", file)
		if res.Code != 7 || len(fk.Mutating()) != 1 {
			t.Fatalf("%s: exit %d, mutating %v: %v", name, res.Code, fk.Mutating(), res.Err)
		}

		if strings.Contains(res.Out+res.Stderr, secret) {
			t.Fatalf("%s: the echoed secret reached a stream:\n%s%s", name, res.Out, res.Stderr)
		}

		if !strings.Contains(res.Stderr, "invalid configuration") {
			t.Fatalf("%s: the server message is gone: %s", name, res.Stderr)
		}
	}
}

// TestSourceCreateExistsNamesTheSecretsItCouldNotCompare (SEC-WP5C1-03): a
// create whose only difference can hide in a value the server stores masked
// is still "exists" with nothing sent, but the answer names the field paths
// that were not compared (never their values), the dry run notes them and
// stderr points at 'catalog source update'. A source with nothing masked
// carries no such field.
func TestSourceCreateExistsNamesTheSecretsItCouldNotCompare(t *testing.T) {
	const newKey = "synthetic-rotated-key-5c1-03"

	stored := `{"id":"s-9","sourceKind":"llm.provider.openai","definition":{"type":"llm-provider","name":"gp","baseUrl":"https://llm.example.com","apiKey":"********"}}`
	def := writeFile(t, "def.yaml", "type: llm-provider\nname: gp\nbaseUrl: https://llm.example.com\napiKey: "+newKey+"\n")
	args := []string{"catalog", "source", "create", "--kind", "llm.provider.openai", "--definition-file", def}

	fk := kt.New().On("GET", sources+`\?.*`, kt.OK(page(stored)))

	res := run(t, fk, args...)
	doc := kt.Doc(t, res.Out)
	paths, _ := doc["unverifiedSecretFields"].([]any)

	if res.Err != nil || doc["status"] != "exists" || len(fk.Mutating()) != 0 || len(paths) != 1 || paths[0] != "definition.apiKey" {
		t.Fatalf("exists with a masked field: %v %s, mutating %v", res.Err, res.Out, fk.Mutating())
	}

	if !strings.Contains(res.Stderr, "source update s-9") || strings.Contains(res.Out+res.Stderr, newKey) {
		t.Fatalf("stderr: %s", res.Stderr)
	}

	dry := run(t, kt.New().On("GET", sources+`\?.*`, kt.OK(page(stored))), append(args, "--dry-run")...)
	notes, _ := kt.Doc(t, dry.Out)["notes"].([]any)
	if len(notes) == 0 {
		t.Fatalf("dry run without notes: %s", dry.Out)
	}

	if note, _ := notes[0].(string); len(notes) != 1 || !strings.Contains(note, "definition.apiKey") {
		t.Fatalf("dry run: %s", dry.Out)
	}

	plain := `{"id":"s-9","sourceKind":"llm.provider.openai","definition":{"type":"llm-provider","name":"gp","baseUrl":"https://llm.example.com"}}`
	same := writeFile(t, "same.yaml", "type: llm-provider\nname: gp\nbaseUrl: https://llm.example.com\n")

	res = run(t, kt.New().On("GET", sources+`\?.*`, kt.OK(page(plain))), "catalog", "source", "create", "--kind", "llm.provider.openai", "--definition-file", same)
	if doc := kt.Doc(t, res.Out); doc["status"] != "exists" || doc["unverifiedSecretFields"] != nil || res.Stderr != "" {
		t.Fatalf("exists with nothing masked: %s / %s", res.Out, res.Stderr)
	}
}
