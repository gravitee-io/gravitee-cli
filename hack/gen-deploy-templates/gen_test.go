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

package main

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/deploy"
)

// licenceBlob builds a synthetic signed-licence-shaped base64 value (no real
// licence content).
func licenceBlob() string {
	raw := strings.Repeat("\x00\x01pad", 40) + "companyExample" + "expiryDate2099-01-01" + "licenseSignature" + strings.Repeat("\x02sig", 40)

	return base64.StdEncoding.EncodeToString([]byte(raw))
}

// WP9-R1-03: a licence pasted as a docs example is redacted and recorded;
// an ordinary long base64 value is kept.
func TestRedactCredentialsLicence(t *testing.T) {
	body := "# the licence of your account\n#example: " + licenceBlob() + "x\nlicense:\n  key: \"\"\n"

	out, kinds := redactCredentials(body)
	if !strings.Contains(out, "#example: <redacted-by-gctl-licence>") || !slices.Contains(kinds, "licence") || strings.Contains(out, "licenseSignature") {
		t.Fatalf("licence not redacted: kinds %v\n%s", kinds, out)
	}

	plain := "caBundle: " + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("certificate bytes ", 20))) + "\n"
	if kept, plainKinds := redactCredentials(plain); kept != plain || len(plainKinds) != 0 {
		t.Fatalf("ordinary base64 changed: kinds %v", plainKinds)
	}

	jwt := "token: eyJ" + strings.Repeat("a", 24) + "." + strings.Repeat("b", 24) + ".sig\npassword: " + "admin" + "admin" + "\n"

	out, kinds = redactCredentials(jwt)
	if !slices.Equal(kinds, []string{"jwt-shaped-token", "default-password"}) || strings.Contains(out, "eyJ") {
		t.Fatalf("jwt and default password: kinds %v\n%s", kinds, out)
	}
}

func TestExtractBlocksKeepsContext(t *testing.T) {
	page := strings.Join([]string{
		"# Install",
		`## <a href="#x" id="run-it"></a>Run **it** with [Compose](https://example.com)`,
		"Use the docker-compose.yml below.",
		`{% code title="docker-compose.yml" %}`,
		"```yaml",
		"services:",
		"  gateway:",
		"    image: graviteeio/apim-gateway:4.14",
		"```",
		"{% endcode %}",
		"  ~~~",
		"  plain: text",
		"  ~~~",
	}, "\n")

	blocks := extractBlocks(page)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(blocks))
	}

	b := blocks[0]
	if b.line != 5 || b.lang != "yaml" || b.heading != "Run it with Compose" || b.anchor != "run-it" ||
		b.codeTitle != "docker-compose.yml" || !strings.Contains(b.context, "docker-compose.yml below") ||
		!strings.HasPrefix(b.body, "services:") {
		t.Fatalf("block = %+v", b)
	}

	if blocks[1].body != "plain: text\n" && blocks[1].body != "plain: text" {
		t.Fatalf("dedent: %q", blocks[1].body)
	}
}

func TestCleanHeadingAndSlug(t *testing.T) {
	if h, a := cleanHeading("Configure `gateway` **TLS**&#x20;"); h != "Configure gateway TLS" || a != "configure-gateway-tls" {
		t.Fatalf("heading %q anchor %q", h, a)
	}

	if s := slugify("Helm -- values.yaml (AKS)"); s != "helm-valuesyaml-aks" {
		t.Fatalf("slug %q", s)
	}
}

func TestClassify(t *testing.T) {
	top := map[string]bool{"api": true, "gateway": true, "ui": true, "portal": true, "mongo": true}

	cases := []struct {
		name     string
		b        block
		page     string
		kind     string
		fragment bool
		nearMiss bool
	}{
		{"compose file", block{lang: "yaml", body: "services:\n  gw:\n    image: graviteeio/apim-gateway\n    ports: [\"8082:8082\"]\n"}, "docker", deploy.KindCompose, false, false},
		{"services excerpt", block{lang: "sh", body: "gateway:\n  image: graviteeio/apim-gateway\n  environment: [A=1]\n"}, "docker", deploy.KindCompose, true, false},
		{"titled compose", block{lang: "yaml", codeTitle: "docker-compose.yml", body: "foo: bar\n"}, "docker", deploy.KindCompose, true, false},
		{"broken compose", block{lang: "yaml", body: "services:\n  gw:\n    image: x\n  bad: [\n"}, "docker", deploy.KindCompose, false, false},
		{"full values", block{lang: "yaml", context: "your values.yaml", body: "api: {}\ngateway: {}\nui: {}\nportal: {}\n"}, "x", deploy.KindHelm, false, false},
		{"values fragment", block{lang: "yaml", body: "gateway:\n  replicaCount: 2\n"}, "kubernetes/helm", deploy.KindHelm, true, false},
		{"near miss", block{lang: "yaml", context: "helm", body: "gateway: {}\nfoo: 1\nbar: 2\n"}, "x", "", false, true},
		{"kubernetes manifest", block{lang: "yaml", context: "helm", body: "apiVersion: v1\nkind: Secret\ngateway: {}\n"}, "x", "", false, false},
		{"gravitee.yml", block{lang: "yaml", codeTitle: "gravitee.yml", body: "gateway: {}\n"}, "kubernetes", "", false, false},
		{"no chart key", block{lang: "yaml", context: "helm", body: "foo: 1\n"}, "kubernetes", "", false, false},
		{"other language", block{lang: "json", body: "{}"}, "kubernetes", "", false, false},
		{"not yaml", block{lang: "yaml", body: ": : :\n\t-"}, "kubernetes", "", false, false},
		{"scalar", block{lang: "yaml", body: "just text"}, "kubernetes", "", false, false},
	}

	for _, c := range cases {
		got := classify(c.b, c.page, top)
		if got.kind != c.kind || got.fragment != c.fragment || (got.nearMiss != "") != c.nearMiss {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}
