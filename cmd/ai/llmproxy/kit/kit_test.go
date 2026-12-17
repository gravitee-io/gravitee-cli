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

package kit_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

func decode(t *testing.T, s string) any {
	t.Helper()

	v, err := kit.Decode([]byte(s))
	if err != nil {
		t.Fatal(err)
	}

	return v
}

func TestSubset(t *testing.T) {
	for _, tc := range []struct {
		want, got string
		ok        bool
	}{
		{`{"a":1}`, `{"a":1,"id":"x"}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{`{"l":[{"p":"x"}]}`, `{"l":[{"p":"x","id":"1"}]}`, true},
		{`{"l":[{"p":"x"}]}`, `{"l":[{"p":"x"},{"p":"y"}]}`, false},
		{`{"a":null}`, `{}`, true},
		{`{"n":1.50}`, `{"n":1.5}`, true},
	} {
		if got := kit.Subset(decode(t, tc.want), decode(t, tc.got)); got != tc.ok {
			t.Errorf("Subset(%s, %s) = %v", tc.want, tc.got, got)
		}
	}
}

func TestRemovedSteps(t *testing.T) {
	before := kit.Steps(decode(t, `[{"name":"f","request":[{"policy":"authz-pep","configuration":{"a":1}},{"policy":"x","enabled":false}]}]`))

	for after, removed := range map[string]bool{
		`[{"name":"f","request":[{"policy":"authz-pep","configuration":{"a":1}}]}]`:                  false,
		`[{"name":"f","request":[{"policy":"authz-pep","configuration":{"a":1}},{"policy":"new"}]}]`: false,
		`[{"name":"g","response":[{"policy":"authz-pep","configuration":{"a":1}}]}]`:                 false,
		`[{"name":"f","request":[]}]`: true,
		`[{"name":"f","request":[{"policy":"authz-pep","configuration":{"a":2}}]}]`:                        true,
		`[{"name":"f","request":[{"policy":"authz-pep","enabled":false,"configuration":{"a":1}}]}]`:        true,
		`[{"name":"f","enabled":false,"request":[{"policy":"authz-pep","configuration":{"a":1}}]}]`:        true,
		`[{"name":"f","request":[{"policy":"authz-pep","condition":"{#false}","configuration":{"a":1}}]}]`: true,
	} {
		if got := len(kit.RemovedSteps(before, kit.Steps(decode(t, after)))) > 0; got != removed {
			t.Errorf("%s: removed = %v, want %v", after, got, removed)
		}
	}
}

func TestDecimal(t *testing.T) {
	for in, ok := range map[string]bool{"0": true, "1.5": true, "10": true, "abc": false, "-1": false, "1e3": false, "1.": false, ".5": false, "": false} {
		if _, err := kit.Decimal("x", in); (err == nil) != ok {
			t.Errorf("Decimal(%q) err = %v", in, err)
		}
	}
}

func TestWriteNewFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "out")

	if n, err := kit.WriteNewFile(p, []byte("abc"), false); err != nil || n != 3 {
		t.Fatalf("write: %d %v", n, err)
	}

	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}

	if _, err := kit.WriteNewFile(p, []byte("x"), false); err == nil {
		t.Fatal("an existing file was overwritten without force")
	}

	if _, err := kit.WriteNewFile(p, []byte("xy"), true); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "link")
	_ = os.Symlink(p, link)

	if _, err := kit.WriteNewFile(link, []byte("x"), true); err == nil {
		t.Fatal("wrote through a symlink")
	}

	if _, err := kit.WriteNewFile(dir, []byte("x"), true); err == nil {
		t.Fatal("wrote over a directory")
	}
}

func factoryWith(in string) *factory.Factory {
	return &factory.Factory{IOStreams: factory.IOStreams{In: strings.NewReader(in), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}}
}

func TestReadBodyRefusesMasksAndRegistersSecrets(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	f := factoryWith(`{"a":{"apiKey":"********"}}`)
	if _, err := kit.ReadBody(f, "-"); err == nil || !strings.Contains(err.Error(), "/a/apiKey") {
		t.Fatalf("masked body: %v", err)
	}

	const s1, s2 = "body-secret-wp4-not-real-01", "header-value-wp4-not-real-02"

	f = factoryWith(fmt.Sprintf("name: x\ncredentials:\n  value: %s\nconnection:\n  headers:\n    X-Team: %s\n", s1, s2))

	v, err := kit.ReadBody(f, "-")
	if err != nil {
		t.Fatal(err)
	}

	if b, _ := json.Marshal(v); !strings.Contains(string(b), s1) {
		t.Fatal("YAML body not decoded")
	}

	for _, s := range []string{s1, s2} {
		if aicmd.ScrubString("x "+s+" y") == "x "+s+" y" {
			t.Errorf("%q was not registered with the scrubber", s[:12])
		}
	}

	if _, err := kit.ReadBody(factoryWith(""), "-"); err == nil {
		t.Fatal("empty body accepted")
	}

	if _, err := kit.ReadBody(factoryWith("{}"), ""); err == nil {
		t.Fatal("no -f accepted")
	}
}

func TestReadSecret(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	s, err := kit.ReadSecret(factoryWith("stdin-secret-wp4-not-real\r\n"), "--x")
	if err != nil || s != "stdin-secret-wp4-not-real" {
		t.Fatalf("ReadSecret = %q, %v", s, err)
	}

	if _, err := kit.ReadSecret(factoryWith("\n"), "--x"); err == nil {
		t.Fatal("empty secret accepted")
	}
}

func TestSameAs(t *testing.T) {
	server := map[string]bool{"id": true}

	for _, tc := range []struct {
		want, stored string
		same         bool
	}{
		{`{"flows":[{"name":"f","request":[]}]}`, `{"flows":[{"id":"x","name":"f","request":[],"publish":[],"subscribe":[]}]}`, true},
		{`{"flows":[{"name":"f"}]}`, `{"flows":[{"name":"f","condition":"{#a}"}]}`, false},
		{`{"flows":[{"name":"f"}]}`, `{"flows":[{"name":"f"},{"name":"g"}]}`, false},
		{`{"a":null}`, `{}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{`{"a":1.50}`, `{"a":1.5}`, true},
	} {
		if got := kit.SameAs(decode(t, tc.want), decode(t, tc.stored), server); got != tc.same {
			t.Errorf("SameAs(%s, %s) = %v", tc.want, tc.stored, got)
		}
	}
}

// F4: a masked read-back matches any non-empty wanted value in
// ReadBackHolds, never in Subset (an idempotence check must not take a new
// secret for the stored one).
func TestReadBackHoldsMaskedSecrets(t *testing.T) {
	want := decode(t, `{"auth":{"type":"API_KEY","apiKey":"new-wp4-not-real"},"headers":[{"name":"Authorization","value":"Bearer x"}]}`)
	got := decode(t, `{"auth":{"type":"API_KEY","apiKey":"********"},"headers":[{"name":"Authorization","value":"********"}],"id":"1"}`)

	if !kit.ReadBackHolds(want, got) {
		t.Fatal("a masked read-back of the request is a mismatch")
	}

	if kit.Subset(want, got) {
		t.Fatal("Subset took a new secret for the masked stored one")
	}

	if kit.ReadBackHolds(decode(t, `{"auth":{"type":"BEARER"}}`), got) {
		t.Fatal("a non-secret difference passed the read-back")
	}

	if kit.ReadBackHolds(decode(t, `{"auth":{"apiKey":""}}`), got) {
		t.Fatal("an empty wanted value matched a masked one")
	}
}

// F1: a step's identity holds the scope of its flow, with empty server
// defaults pruned.
func TestStepsCarryTheFlowScope(t *testing.T) {
	step := `"request":[{"policy":"authz-pep","enabled":true,"configuration":{"a":1}}]`
	open := kit.Steps(decode(t, `[{"name":"f",`+step+`,"selectors":[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH","methods":[]}]}]`))
	same := kit.Steps(decode(t, `[{"name":"g",`+step+`,"selectors":[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"}]}]`))
	narrow := kit.Steps(decode(t, `[{"name":"f",`+step+`,"selectors":[{"type":"HTTP","path":"/never","pathOperator":"EQUALS"}]}]`))
	cond := kit.Steps(decode(t, `[{"name":"f",`+step+`,"condition":"{#false}","selectors":[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"}]}]`))

	if r := kit.RemovedSteps(open, same); len(r) != 0 {
		t.Fatalf("an empty methods key or a flow rename changed the step: %v", r)
	}

	for name, after := range map[string][]kit.Step{"narrowed": narrow, "conditioned": cond} {
		if r := kit.RemovedSteps(open, after); len(r) != 1 {
			t.Errorf("%s flow: reasons %v, want one", name, r)
		}
	}
}

func TestPruneAndHelpers(t *testing.T) {
	got := kit.Canonical(kit.Prune(decode(t, `{"a":null,"b":"","c":[],"d":{},"e":{"f":[]},"g":[{"h":null,"i":1}],"j":0}`)))
	if got != `{"g":[{"i":1}],"j":0}` {
		t.Fatalf("Prune = %s", got)
	}

	if kit.Host("https://llm.example.com:8443/v1") != "llm.example.com:8443" || kit.Host("") != "(none)" || kit.Host("not a url") != "not a url" {
		t.Fatal("Host")
	}

	for p, want := range map[string]bool{
		`{"authentication":{"type":"NONE"}}`: false, `{"authentication":{"type":"API_KEY"}}`: true,
		`{"credentials":{"apiKey":"x"}}`: true, `{"credentialId":"c1"}`: true, `{}`: false,
	} {
		m, _ := decode(t, p).(map[string]any)
		if kit.HasCredential(m) != want {
			t.Errorf("HasCredential(%s) != %v", p, want)
		}
	}

	if r := kit.EnforceUsageOff(decode(t, `{"enforceUsage":true}`), decode(t, `{}`)); len(r) != 1 {
		t.Fatalf("EnforceUsageOff = %v", r)
	}
}
