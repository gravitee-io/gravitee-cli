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

package authprofile_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

func body(t *testing.T, s string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "b.json")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// create from -f sends the body as given; -f excludes the field flags; an
// API_KEY create from flags puts the secret under the header name; a
// create answer without an id is exit 7.
func TestCreateFromFileAndAPIKey(t *testing.T) {
	fk := kittest.New().On("GET", aps, 200, emptyList).On("POST", aps, 201, `{"id":"`+apid+`"}`).On("GET", ap, 200, profile("null"))

	f := body(t, `{"name":"team","strategy":"BASIC","credentials":{"type":"basic","username":"u","password":"`+secret+`"}}`)

	r := kittest.Run(t, fk, "auth-profile", "create", "-f", f).WantCode(t, 0)
	if r.JSON(t)["status"] != "created" || strings.Contains(r.Stdout, secret) {
		t.Fatalf("create -f: %s", r.Stdout)
	}

	kittest.RunWith(t, fk, stdin(secret), "auth-profile", "create", "--name", "k", "--strategy", "API_KEY", "--header-name", "X-Key",
		"--service", "openai", "--secret-stdin").WantCode(t, 0)

	sent := kittest.Obj(kittest.LastBody(t, fk, "POST", aps))
	if c := kittest.Obj(sent["credentials"]); c["headerName"] != "X-Key" || c["value"] != secret || sent["serviceId"] != "openai" {
		t.Fatal("the API_KEY create body does not carry the header name, the secret and the service")
	}

	fk.Reset()
	kittest.Run(t, fk, "auth-profile", "create", "-f", f, "--name", "x").WantCode(t, 2)
	kittest.Run(t, fk, "auth-profile", "create", "-f", body(t, `{"strategy":"BEARER"}`)).WantCode(t, 2)
	kittest.Run(t, fk, "auth-profile", "create").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)

	// A list that fails proves nothing about the name: no POST.
	denied := kittest.New().On("GET", aps, 403, `{"message":"forbidden"}`).On("POST", aps, 201, `{"id":"`+apid+`"}`)
	kittest.RunWith(t, denied, stdin(secret), "auth-profile", "create", "--name", "k", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 4)
	kittest.AssertNoMutations(t, denied)

	noID := kittest.New().On("GET", aps, 200, emptyList).On("POST", aps, 201, `{}`)
	kittest.RunWith(t, noID, stdin(secret), "auth-profile", "create", "--name", "k", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 7)
}

// update: unknown fields and non-objects are refused before any call; owner
// and expiry compare against the stored values; a name that does not read
// back is exit 6.
func TestUpdateFieldsAndReadBack(t *testing.T) {
	stored := `{"id":"` + apid + `","name":"team","strategy":"BEARER","expiresAt":"2027-01-01T00:00:00Z","owner":{"id":"o1"},"credentialsRotatedAt":null}`
	fk := kittest.New().On("GET", ap, 200, stored).On("PUT", ap, 200, `{}`)

	for _, b := range []string{`{"name":"team","expiresAt":"2027-01-01T00:00:00Z","owner":"o1"}`, `{"name":"team"}`} {
		if r := kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body(t, b)).WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
			t.Fatalf("%s: %v", b, r)
		}
	}

	kittest.AssertNoMutations(t, fk)

	if tier, methods, _ := kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body(t, `{"owner":"o2"}`), "--dry-run").WantCode(t, 0).Plan(t); tier != "write" ||
		strings.Join(methods, ",") != "PUT" {
		t.Fatalf("owner change plan: %s %v", tier, methods)
	}

	kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body(t, `{"clearOwner":true}`), "--dry-run").WantCode(t, 0)

	// The PUT is accepted but the name does not change: exit 6.
	kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body(t, `{"name":"team-2"}`)).WantCode(t, 6)

	fk.Reset()
	kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body(t, `{"color":"red"}`)).WantCode(t, 2)
	kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body(t, `[1]`)).WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

// rotate and test: an API_KEY profile keeps its header name; a strategy
// with several secret parts is refused (exit 8) before any write; test
// needs --provider and --secret-stdin.
func TestRotateStrategiesAndTestRefusals(t *testing.T) {
	rotated := "null"
	apiKey := func() string {
		return `{"id":"` + apid + `","name":"k","strategy":"API_KEY","credentialContext":{"headerName":"X-Key"},"credentialsRotatedAt":` + rotated + `}`
	}
	fk := kittest.New().
		Handle("GET", ap, func(kittest.Call) (int, string) { return 200, apiKey() }).
		Handle("PUT", ap, func(kittest.Call) (int, string) { rotated = `"2026-12-15T00:00:00Z"`; return 200, `{}` }).
		On("POST", ap+"/_test", 200, `{"providerId":"`+pid+`","passed":true,"tested":true}`)

	dry := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin", "--dry-run").WantCode(t, 0)
	kittest.RunWith(t, fk, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin", "--confirm", dry.Token(t)).WantCode(t, 0)

	if c := kittest.Obj(kittest.Obj(kittest.LastBody(t, fk, "PUT", ap))["credentials"]); c["headerName"] != "X-Key" || c["value"] != secret {
		t.Fatal("the API_KEY rotation does not keep the stored header name")
	}

	if r := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "test", apid, "--provider", pid, "--secret-stdin").WantCode(t, 0).JSON(t); r["status"] != "passed" {
		t.Fatalf("test = %v", r)
	}

	basic := kittest.New().On("GET", ap, 200, `{"id":"`+apid+`","strategy":"BASIC"}`)
	kittest.RunWith(t, basic, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin").WantCode(t, 8)
	kittest.AssertNoMutations(t, basic)

	kittest.Run(t, basic, "auth-profile", "rotate", apid).WantCode(t, 2)
	kittest.Run(t, basic, "auth-profile", "test", apid, "--secret-stdin").WantCode(t, 2)
	kittest.AssertNoMutations(t, basic)
}
