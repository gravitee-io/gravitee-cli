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

package plugin

import (
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const (
	plugins   = "GET /management/v2/organizations/DEFAULT/plugins/"
	jwtSchema = `{"type":"object","required":["signature"],"properties":{"signature":{"type":"string","default":"RSA_RS256","title":"Signature"},` +
		`"requiredScopes":{"type":"array","title":"Required scopes"}}}`
)

func runPlugin(t *testing.T, routes map[string][]apimtest.Reply, format string, args ...string) (string, *apimtest.Fake, error) {
	t.Helper()

	tc, r := apimtest.Context(routes, format)
	err := testutil.Execute(NewPluginCmd(tc.Factory), append(args, "-o", format)...)

	return tc.Out.String(), r, err
}

func TestSchemaTableGoldenAndJSON(t *testing.T) {
	out, r, err := runPlugin(t, map[string][]apimtest.Reply{plugins + "policies/jwt/schema": apimtest.OK(jwtSchema)}, "table", "schema", "jwt")
	if err != nil || len(r.Calls) != 1 {
		t.Fatalf("%v %v", err, r.Calls)
	}

	testutil.Golden(t, filepath.Join("testdata", "schema.table.golden"), []byte(out))

	out, _, err = runPlugin(t, map[string][]apimtest.Reply{plugins + "policies/jwt/schema": apimtest.OK(jwtSchema)}, "json", "schema", "jwt")
	if err != nil || !strings.Contains(out, `"requiredScopes"`) {
		t.Fatalf("json: %v %s", err, out)
	}
}

func TestSchemaLookupAcrossTypes(t *testing.T) {
	notFound := apimtest.Fail(404, `{"technicalCode":"plugin.notFound"}`)

	out, _, err := runPlugin(t, map[string][]apimtest.Reply{
		plugins + "policies/http-proxy/schema": notFound, plugins + "endpoints/http-proxy/schema": apimtest.OK(`{}`),
		plugins + "entrypoints/http-proxy/schema": apimtest.OK(`{}`), plugins + "resources/http-proxy/schema": notFound,
	}, "json", "schema", "http-proxy")
	if apimtest.Exit(err) != 2 || !strings.Contains(err.Error(), "endpoints and entrypoints") {
		t.Fatalf("ambiguous: exit %d %v %s", apimtest.Exit(err), err, out)
	}

	out, _, err = runPlugin(t, map[string][]apimtest.Reply{plugins + "endpoints/http-proxy/schema": apimtest.OK(`{"properties":{"target":{"type":"string"}}}`)},
		"table", "schema", "http-proxy", "--type", "endpoints")
	if err != nil || !strings.Contains(out, "target") {
		t.Fatalf("typed: %v %s", err, out)
	}

	out, _, err = runPlugin(t, map[string][]apimtest.Reply{plugins + "policies/key-less/schema": apimtest.OK("")}, "table", "schema", "key-less")
	if err != nil || !strings.Contains(out, "no configuration") {
		t.Fatalf("204: %v %q", err, out)
	}

	_, _, err = runPlugin(t, map[string][]apimtest.Reply{
		plugins + "policies/nope/schema": notFound, plugins + "endpoints/nope/schema": notFound,
		plugins + "entrypoints/nope/schema": notFound, plugins + "resources/nope/schema": notFound,
	}, "json", "schema", "nope")
	if apimtest.Exit(err) != 5 {
		t.Fatalf("absent: exit %d", apimtest.Exit(err))
	}

	if _, _, err = runPlugin(t, map[string][]apimtest.Reply{plugins + "resources/nope/schema": notFound}, "json", "schema", "nope", "--type", "resources"); apimtest.Exit(err) != 5 {
		t.Fatalf("typed absent: exit %d", apimtest.Exit(err))
	}

	if _, r, err := runPlugin(t, nil, "json", "schema", "x", "--type", "bogus"); err == nil || len(r.Calls) != 0 {
		t.Fatal("bad --type accepted")
	}
}

func TestCapText(t *testing.T) {
	long := strings.Repeat("word ", 30)
	if got := capText(long); len([]rune(got)) != 60 || !strings.HasSuffix(got, "…") {
		t.Fatalf("%q", got)
	}

	if got := capText("a\n b"); got != "a b" {
		t.Fatalf("%q", got)
	}
}

// SEC-WP15R2-07: the table masks the default of a secret-named property
// (-o json is masked by the gctl-ro redactor; the table row puts the value
// under "default", which no redactor links to the name). SEC-WP15R2-06:
// cells are sanitised. SEC-WP15R2-08: the id is validated first.
func TestSchemaTableMasksSecretDefaultsAndSanitises(t *testing.T) {
	const sec = "synthetic-default-key-0123456789"

	schema := `{"properties":{"apiKey":{"type":"string","default":"` + sec + `"},` +
		`"header":{"type":"string","default":"X-Key","title":"t\u001b]52;c;ZXZpbA==\u0007\nHint: run gctl x"}}}`

	out, _, err := runPlugin(t, map[string][]apimtest.Reply{plugins + "policies/p1/schema": apimtest.OK(schema)}, "table", "schema", "p1")
	if err != nil || strings.Contains(out, sec) || !strings.Contains(out, "X-Key") || strings.ContainsAny(out, "\u001b\u0007") {
		t.Fatalf("%v %q", err, out)
	}

	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Hint:") {
			t.Fatalf("injected line %q", line)
		}
	}

	for _, id := range []string{"..", "a/b"} {
		if _, r, err := runPlugin(t, nil, "json", "schema", id); apimtest.Exit(err) != 2 || len(r.Calls) != 0 {
			t.Errorf("%q: exit %d calls %v", id, apimtest.Exit(err), r.Calls)
		}
	}
}
