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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// D6b.6 (G0-pat for reads; G0-write for create/delete): portal reads
// agree with raw GETs; a dr-e2e subscription form is created (disabled),
// read back, updated (idempotent), disabled as a no-op and deleted.
// enable never runs live.
func TestD6b6_Portal(t *testing.T) {
	requireLive(t)

	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	cli := func() string {
		r := runCLI(t, "D6b.6", CLIOpts{}, "gctl-ro", "ai", "portal", "list", "-o", "json")
		if r.Code != 0 {
			t.Fatalf("portal list exit %d", r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
		_ = json.Unmarshal([]byte(r.Stdout), &list)

		return declarativeItoa(list.Pagination.TotalCount)
	}

	sandwich(t, func() string {
		_, body := rawGet(t, v2Base+"/portals")

		var p struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}

		_ = json.Unmarshal(body, &p)

		return declarativeItoa(p.Pagination.TotalCount)
	}, cli)

	if len(list.Data) == 0 {
		t.Skip("external-drift: no portal")
	}

	pid := list.Data[0].ID

	for _, args := range [][]string{
		{"portal", "get", pid}, {"portal", "nav", "list", pid}, {"portal", "category", "list"},
		{"portal", "subscription-form", "list"}, {"portal", "subscription-form", "template"},
	} {
		r := runCLI(t, "D6b.6", CLIOpts{}, "gctl-ro", append(append([]string{"ai"}, args...), "-o", "json")...)
		if r.Code != 0 {
			t.Fatalf("%v exit %d", args, r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	if len(declarativeWrites(t)) != 0 {
		t.Fatal("a portal read wrote")
	}

	if proxy.mode == modeWrite {
		declarativeFormLifecycle(t)
	}
}

func declarativeFormLifecycle(t *testing.T) {
	t.Helper()

	p := declarativeManifest(t, "form.yaml", "name: RUN-form\ngmdContent: '<gmd-input name=\"dr\" label=\"DR\" fieldKey=\"dr_field\"></gmd-input>'\napiIds: []\n")

	r := runCLI(t, "D6b.6", CLIOpts{}, "gctl", "ai", "portal", "subscription-form", "create", "-f", p, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("create exit %d", r.Code)
	}

	var created struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &created); err != nil || created.ID == "" || created.Enabled {
		t.Fatalf("create output: id %v enabled %v", created.ID != "", created.Enabled)
	}

	formPath := v2Base + "/subscription-forms/" + url.PathEscape(created.ID)
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, formPath, nil)
			t.Logf("cleanup form delete: %d", code)
		}
	})

	var got struct {
		Enabled bool   `json:"enabled"`
		Name    string `json:"name"`
	}

	_, body := rawGet(t, formPath)
	if err := json.Unmarshal(body, &got); err != nil || got.Enabled || got.Name != runPrefix()+"form" {
		t.Fatalf("read back: enabled %v name matches %v", got.Enabled, got.Name == runPrefix()+"form")
	}

	declarativeFormGet(t, created.ID, formPath)
	declarativeFormUpdate(t, created.ID, formPath)

	dry := runCLI(t, "D6b.6", CLIOpts{}, "gctl", "ai", "portal", "subscription-form", "delete", created.ID, "--dry-run", "-o", "json")

	d := runCLI(t, "D6b.6", CLIOpts{}, "gctl", "ai", "portal", "subscription-form", "delete", created.ID,
		"--confirm", declarativeTokenRE.FindString(dry.Stdout), "-o", "json")
	if d.Code != 0 {
		t.Fatalf("delete exit %d", d.Code)
	}

	deleted = true

	if s := declarativeRawStatus(t, formPath); s != http.StatusNotFound {
		t.Fatalf("the form survived: %d", s)
	}

	declarativeNoBlocked(t)
}

// declarativeFormGet: gctl-ro subscription-form get of this run's form agrees with
// the raw v2 GET on every key; a non-UUID id is a usage error (exit 2) sent
// nowhere.
func declarativeFormGet(t *testing.T, id, formPath string) {
	t.Helper()

	r := runCLI(t, "D6b.6", CLIOpts{}, "gctl-ro", "ai", "portal", "subscription-form", "get", id, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("subscription-form get exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	_, body := rawGet(t, formPath)

	var cli, raw map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &cli); err != nil {
		t.Fatal("subscription-form get output is not one object")
	}

	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal("raw form GET is not one object")
	}

	if !reflect.DeepEqual(cli, raw) {
		var differ []string

		for k := range raw {
			if !reflect.DeepEqual(cli[k], raw[k]) {
				differ = append(differ, k)
			}
		}

		for k := range cli {
			if _, ok := raw[k]; !ok {
				differ = append(differ, k)
			}
		}

		t.Fatalf("subscription-form get differs from the raw GET on keys %v", differ)
	}

	before := len(requestsOf(t))

	if bad := runCLI(t, "D6b.6", CLIOpts{}, "gctl-ro", "ai", "portal", "subscription-form", "get", "not-a-uuid", "-o", "json"); bad.Code != 2 {
		t.Fatalf("get of a non-UUID id: exit %d, want 2", bad.Code)
	}

	if n := len(requestsOf(t)) - before; n != 0 {
		t.Fatalf("get of a non-UUID id sent %d request(s)", n)
	}
}

// declarativeFormUpdate: update this run's (disabled) form → read back → the same
// file again sends nothing → disable of the disabled form sends nothing and
// needs no token. Enabling stays unit-only (an enabled form is shown to
// API consumers in the existing portal).
func declarativeFormUpdate(t *testing.T, id, formPath string) {
	t.Helper()

	gmd := `<gmd-input name="dr" label="DR v2" fieldKey="dr_field"></gmd-input>`
	p := declarativeManifest(t, "form2.yaml", "name: RUN-form\ngmdContent: '"+gmd+"'\n")

	u := runCLI(t, "D6b.6", CLIOpts{}, "gctl", "ai", "portal", "subscription-form", "update", id, "-f", p, "-o", "json")
	if u.Code != 0 || !strings.Contains(u.Stdout, `"updated"`) {
		t.Fatalf("update exit %d", u.Code)
	}

	var got struct {
		Enabled    bool   `json:"enabled"`
		GmdContent string `json:"gmdContent"`
	}

	_, body := rawGet(t, formPath)
	if err := json.Unmarshal(body, &got); err != nil || got.GmdContent != gmd || got.Enabled {
		t.Fatalf("update read back: enabled %v, content matches %v", got.Enabled, got.GmdContent == gmd)
	}

	mark := len(declarativeWrites(t))

	if again := runCLI(t, "D6b.6", CLIOpts{}, "gctl", "ai", "portal", "subscription-form", "update", id, "-f", p, "-o", "json"); again.Code != 0 || !strings.Contains(again.Stdout, `"unchanged"`) {
		t.Fatalf("update re-run exit %d", again.Code)
	}

	if off := runCLI(t, "D6b.6", CLIOpts{}, "gctl", "ai", "portal", "subscription-form", "disable", id, "-o", "json"); off.Code != 0 || !strings.Contains(off.Stdout, `"unchanged"`) {
		t.Fatalf("disable of a disabled form exit %d", off.Code)
	}

	if n := len(declarativeWrites(t)) - mark; n != 0 {
		t.Fatalf("the re-run and the no-op disable sent %d write(s)", n)
	}
}
