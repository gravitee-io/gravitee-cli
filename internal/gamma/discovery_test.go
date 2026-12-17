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

package gamma

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

func discoveryService(get func(string) ([]byte, error), post func(string, any) ([]byte, error)) (Service, *client.RecordingClient) {
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: get, PostFunc: post})

	return NewService(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}), rec
}

// Mutant guard: secretReferences (and values) are masked whole, at any depth,
// while booleans and other fields stay.
func TestMaskSecretReferences(t *testing.T) {
	in := `{"id":"c1","configuration":{"headerName":"X-Api-Key"},"secretReferences":{"value":{"reference":"/gravitee/credential.c1.value","managed":true}},` +
		`"nested":[{"values":{"value":"plain"}}]}`

	out, err := MaskSecretReferences([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	s := string(out)
	if strings.Contains(s, "/gravitee/credential") || strings.Contains(s, "plain") {
		t.Fatalf("a reference or value survived: %s", s)
	}

	if !strings.Contains(s, `"managed":true`) || !strings.Contains(s, `"headerName":"X-Api-Key"`) {
		t.Fatalf("non-secret fields changed: %s", s)
	}

	if got, _ := MaskSecretReferences([]byte("not json")); string(got) != "not json" {
		t.Fatal("a non-JSON body must pass through")
	}
}

func TestCredentialServiceMasksEveryResponse(t *testing.T) {
	body := `{"id":"c1","secretReferences":{"value":{"reference":"/gravitee/ref","managed":true}}}`
	svc, _ := discoveryService(func(string) ([]byte, error) { return []byte(body), nil },
		func(string, any) ([]byte, error) { return []byte(body), nil })

	for name, call := range map[string]func() ([]byte, error){
		"get":    func() ([]byte, error) { return svc.CredentialGet("c1") },
		"create": func() ([]byte, error) { return svc.CredentialCreate(map[string]any{}) },
		"rotate": func() ([]byte, error) { return svc.CredentialRotate("c1", map[string]any{}) },
	} {
		out, err := call()
		if err != nil || strings.Contains(string(out), "/gravitee/ref") {
			t.Errorf("%s: %s %v", name, out, err)
		}
	}
}

// only FAIL + NOT_MET is a failure.
func TestEdgeFailures(t *testing.T) {
	doc := `{"apps":[{"name":"a","routes":[{"path":"/p","outcomes":[` +
		`{"id":"1","severity":"FAIL","status":"NOT_MET"},{"id":"2","severity":"FAIL","status":"NOT_APPLICABLE"},` +
		`{"id":"3","severity":"FAIL","status":"MET"},{"id":"4","severity":"WARNING","status":"NOT_MET"}]}]}]}`

	fs, err := EdgeFailures([]byte(doc))
	if err != nil || len(fs) != 1 || fs[0].Check != "1" || fs[0].App != "a" || fs[0].Route != "/p" {
		t.Fatalf("failures = %+v, %v", fs, err)
	}

	outcomes, _ := EdgeOutcomes([]byte(doc))
	if len(outcomes) != 4 {
		t.Fatalf("outcomes = %d", len(outcomes))
	}
}

func TestEdgeAPIUnwrapsAndMaps404(t *testing.T) {
	svc, _ := discoveryService(func(p string) ([]byte, error) {
		if strings.HasSuffix(p, "/gone") {
			return []byte(`[]`), nil
		}

		return []byte(`[{"id":"a1"}]`), nil
	}, nil)

	if got, err := svc.EdgeAPI("a1"); err != nil || string(got) != `{"id":"a1"}` {
		t.Fatalf("EdgeAPI = %s, %v", got, err)
	}

	var apiErr *client.APIError
	if _, err := svc.EdgeAPI("gone"); !errors.As(err, &apiErr) || apiErr.Status != 404 {
		t.Fatalf("empty answer: %v", err)
	}
}

func TestEdgeAPIsEnvelope(t *testing.T) {
	svc, rec := discoveryService(func(string) ([]byte, error) {
		return []byte(`{"items":[{"id":"a"},{"id":"b"}],"matchingApis":36,"truncated":true}`), nil
	}, nil)

	page, err := svc.EdgeAPIs("x y")
	if err != nil || len(page.Items) != 2 || page.TotalCount != 36 || !page.Truncated {
		t.Fatalf("page = %+v, %v", page, err)
	}

	if q := rec.Calls()[0].Query; q != "q=x+y" {
		t.Fatalf("query = %s", q)
	}
}

func TestEdgeSaveConfigurationRefusesUnknownSections(t *testing.T) {
	svc, rec := discoveryService(nil, nil)

	if _, err := svc.EdgeSaveConfiguration("../daemon", map[string]any{}); err == nil || len(rec.Calls()) != 0 {
		t.Fatalf("err = %v calls = %v", err, rec.Calls())
	}
}

func TestPluginKindErrorsMakeNoCall(t *testing.T) {
	svc, rec := discoveryService(nil, nil)

	if _, err := svc.PluginGet(PluginKindProxyResource, "x"); err == nil {
		t.Fatal("proxy-resource has no get route")
	}

	if _, err := svc.PluginDocs(PluginKindAgentProvider, "x"); err == nil {
		t.Fatal("agent-provider has no documentation route")
	}

	if _, err := svc.PluginList("bogus"); err == nil {
		t.Fatal("unknown kind")
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls = %v", rec.Calls())
	}
}

// AIM identity is 0-based: CLI page 1 is page=0.
func TestAMItemsPageIsZeroBased(t *testing.T) {
	a := amItemsPage{}

	if q := a.Query(1, 10); q.Get("page") != "0" || q.Get("perPage") != "10" {
		t.Fatalf("query = %v", q)
	}

	items, total, per, err := a.Decode([]byte(`{"items":[{"id":"x"}],"page":0,"perPage":5,"total":7}`))
	if err != nil || len(items) != 1 || total != 7 || per != 5 {
		t.Fatalf("decode = %d %d %d %v", len(items), total, per, err)
	}
}

const oneTime = "synthetic-one-time-secret-0123456789"

// Mutant guard: the AM agent client secret never stays in the returned body.
func TestAMAgentCreateTakesTheSecretOut(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	svc, _ := discoveryService(nil, func(string, any) ([]byte, error) {
		return []byte(`{"id":"g1","clientId":"cid","clientSecret":"` + oneTime + `"}`), nil
	})

	body, secret, err := svc.AMAgentCreate("e", "d", map[string]any{"name": "x"})
	if err != nil || secret.Empty() {
		t.Fatalf("err = %v, empty = %v", err, secret.Empty())
	}

	if strings.Contains(string(body), oneTime) || !strings.Contains(string(body), `"clientId":"cid"`) {
		t.Fatalf("body = %s", body)
	}

	for _, s := range []string{fmt.Sprint(secret), fmt.Sprintf("%v %+v %#v %s", secret, secret, secret, secret)} {
		if strings.Contains(s, oneTime) {
			t.Fatal("the secret prints through fmt")
		}
	}

	if j, _ := json.Marshal(map[string]any{"s": secret}); strings.Contains(string(j), oneTime) {
		t.Fatal("the secret prints through json")
	}

	if got := string(redact.ScrubKnown([]byte("x " + oneTime))); strings.Contains(got, oneTime) {
		t.Fatal("the secret is not registered with the scrubber")
	}
}

func TestOneTimeSecretWriteFile(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	dir := t.TempDir()
	s := newOneTimeSecret(oneTime)
	path := filepath.Join(dir, "s")

	if n, err := s.WriteFile(path, false); err != nil || n != len(oneTime) {
		t.Fatalf("write = %d, %v", n, err)
	}

	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}

	if _, err := s.WriteFile(path, false); !errors.Is(err, ErrSecretFileExists) {
		t.Fatalf("existing file without force: %v", err)
	}

	if _, err := s.WriteFile(path, true); err != nil {
		t.Fatalf("existing file with force: %v", err)
	}

	link := filepath.Join(dir, "l")
	_ = os.Symlink(path, link)

	if _, err := s.WriteFile(link, true); !errors.Is(err, ErrSecretFileSymlink) {
		t.Fatalf("symlink with force: %v", err)
	}

	if err := CheckSecretFile(filepath.Join(dir, "missing", "x"), false); err == nil {
		t.Fatal("a missing directory must be refused before the create")
	}

	if err := CheckSecretFile(filepath.Join(dir, "new"), false); err != nil {
		t.Fatalf("a new file in an existing directory: %v", err)
	}

	if _, err := (OneTimeSecret{}).WriteFile(filepath.Join(dir, "empty"), false); err == nil {
		t.Fatal("an empty secret must not be written")
	}
}

func TestExtOfFindsTheRealServiceExtension(t *testing.T) {
	svc, _ := discoveryService(nil, nil)

	if _, ok := ExtOf(svc); !ok {
		t.Fatal("the real service must implement DiscoveryExt")
	}

	if _, ok := ExtOf(&MockService{}); ok {
		t.Fatal("a plain MockService must not claim DiscoveryExt")
	}
}
