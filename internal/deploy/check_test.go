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

package deploy

import (
	"encoding/json"
	"strings"
	"testing"
)

const canary = "CANARY-SECRET-deploy-7f3a9c"

func TestFindingsNeverEchoASecretValue(t *testing.T) {
	file := "services:\n  gateway:\n    image: graviteeio/apim-gateway:4.14.3\n    environment:\n" +
		"      - gravitee_management_mongodb_password=" + canary + "\n" +
		"      - gravitee_management_mongodb_uri=mongodb://user:" + canary + "@localhost:27017/gravitee\n" +
		"      - gravitee_tags=${" + canary + "\n"

	rep := Check("f", []byte(file), CheckOptions{Version: "4.14"})

	out, _ := json.Marshal(rep)
	if strings.Contains(string(out), canary) {
		t.Fatalf("a finding echoes the secret: %s", out)
	}

	for _, want := range []string{RuleInlineSecret, RuleLocalhostTarget, RuleComposeInterpolation} {
		if len(rulesIn(rep, want)) == 0 {
			t.Errorf("expected %s, got %+v", want, rep.Findings)
		}
	}
}

func TestHelmSecretsAreNotEchoed(t *testing.T) {
	rep := Check("v", []byte("smtp:\n  password: "+canary+"\n"), CheckOptions{Kind: KindHelm, Version: "4.14"})

	out, _ := json.Marshal(rep)
	if strings.Contains(string(out), canary) || len(rulesIn(rep, RuleInlineSecret)) != 1 {
		t.Fatalf("got %s", out)
	}
}

func TestKindProductAndChartInference(t *testing.T) {
	cases := []struct {
		name, file, kind, product, chart string
	}{
		{"compose", "services:\n  gw:\n    image: graviteeio/apim-gateway:4.14.3\n", KindCompose, ProductAPIM, ""},
		{"am compose", "services:\n  gw:\n    image: graviteeio/am-gateway:4.14.0\n", KindCompose, ProductAM, ""},
		{"helm default", "api:\n  replicaCount: 1\n", KindHelm, ProductAPIM, "apim 4.14.11"},
		{"helm from tags", "api:\n  image:\n    tag: 4.15.0\ngateway:\n  image:\n    tag: 4.15.0\n", KindHelm, ProductAPIM, "apim 4.15.0-alpha.6"},
		{"am helm", "oauth2:\n  enabled: true\n", KindHelm, ProductAM, "am 4.14.5"},
	}

	for _, c := range cases {
		rep := Check(c.name, []byte(c.file), CheckOptions{})
		if rep.Kind != c.kind || rep.Product != c.product || rep.Chart != c.chart {
			t.Errorf("%s: got %s/%s/%q, want %s/%s/%q", c.name, rep.Kind, rep.Product, rep.Chart, c.kind, c.product, c.chart)
		}
	}
}

func TestNotAMappingAndEmptyFile(t *testing.T) {
	for _, in := range []string{"", "- a\n- b\n", "just text"} {
		rep := Check("x", []byte(in), CheckOptions{})
		if rep.Errors != 1 || rep.Findings[0].Rule != RuleYAMLInvalid {
			t.Errorf("%q: %+v", in, rep)
		}
	}
}

func TestLicenceIsNeverReadWithoutBaseDir(t *testing.T) {
	file := "services:\n  gw:\n    image: graviteeio/apim-gateway:4.14.3\n    volumes:\n" +
		"      - ./testdata/rules/DEP-P001/p001-base64.license.key:/opt/graviteeio-gateway/license/license.key:ro\n"

	if rep := Check("x", []byte(file), CheckOptions{}); len(rulesIn(rep, RuleLicenceBase64)) != 0 {
		t.Fatalf("read a licence file with no base dir: %+v", rep.Findings)
	}

	if rep := Check("x", []byte(file), CheckOptions{BaseDir: "."}); len(rulesIn(rep, RuleLicenceBase64)) != 1 {
		t.Fatalf("base64 licence not detected: %+v", rep.Findings)
	}
}

func TestDefaultVersionIsTheNewestPublished(t *testing.T) {
	if v := mustCatalog(t).DefaultVersion(); v != "4.14" {
		t.Fatalf("default version %q", v)
	}
}

func TestDiffNormalisesAndMasks(t *testing.T) {
	base := "services:\n  gw:\n    image: graviteeio/apim-gateway:4.13\n    environment:\n" +
		"      - A=1\n      - B=2\n    volumes:\n      - ./logs:/logs\n"
	file := "services:\n  gw:\n    image: graviteeio/apim-gateway:4.14.3\n    environment:\n" +
		"      - B=2\n      - A=1\n      - gravitee_management_mongodb_password=" + canary + "\n" +
		"      - URI=mongodb://u:" + canary + "@mongo:27017/x\n" +
		"    volumes:\n      - ./logs:/logs\n      - ./plugins:/plugins\n  redis:\n    image: redis:8.6.2\n"

	changes, err := Diff([]byte(base), []byte(file))
	if err != nil {
		t.Fatal(err)
	}

	out, _ := json.Marshal(changes)
	if strings.Contains(string(out), canary) {
		t.Fatalf("diff leaks a secret: %s", out)
	}

	got := map[string]string{}
	for _, c := range changes {
		got[c.Path] = c.Op
	}

	want := map[string]string{
		"services.gw.image": OpChanged,
		"services.gw.environment.gravitee_management_mongodb_password": OpAdded,
		"services.gw.environment.URI":                                  OpAdded,
		"services.gw.volumes[./plugins:/plugins]":                      OpAdded,
		"services.redis": OpAdded,
	}

	if len(got) != len(want) {
		t.Fatalf("changes %+v", changes)
	}

	for p, op := range want {
		if got[p] != op {
			t.Errorf("%s: got %q, want %q (all: %+v)", p, got[p], op, changes)
		}
	}
}

func TestDiffNamedListsAndRemovals(t *testing.T) {
	base := "api:\n  env:\n    - name: A\n      value: \"1\"\n    - name: B\n      value: \"2\"\n  replicaCount: 1\n"
	file := "api:\n  env:\n    - name: B\n      value: \"3\"\n    - name: A\n      value: \"1\"\n"

	changes, err := Diff([]byte(base), []byte(file))
	if err != nil {
		t.Fatal(err)
	}

	if len(changes) != 2 || changes[0].Path != "api.env[B].value" || changes[0].Op != OpChanged ||
		changes[1].Path != "api.replicaCount" || changes[1].Op != OpRemoved {
		t.Fatalf("changes %+v", changes)
	}
}

func TestDiffRejectsInvalidFile(t *testing.T) {
	if _, err := Diff([]byte("a: 1\n"), []byte("a: [\n")); err == nil {
		t.Fatal("expected a parse error")
	}
}
