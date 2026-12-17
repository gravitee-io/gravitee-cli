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

package provider_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

const (
	pid   = "a0ab5bf4-3feb-5efb-a13e-3ff5933839c4"
	apid  = "22222222-aaaa-4bbb-8ccc-000000000003"
	provs = kittest.AIM + "/providers"
	prov  = provs + "/" + pid
	aps   = kittest.AIM + "/auth-profiles/" + apid
)

func stored(extra string) string {
	return `{"id":"` + pid + `","name":"p","slug":"p","visibility":"RESTRICTED",` +
		`"connection":{"type":"openai-compatible","targetUri":"https://llm.example.com/v1","headerNames":["X-Team"]},` +
		`"models":[{"id":"11111111-aaaa-4bbb-8ccc-000000000001","entityId":"e","name":"m1","taskType":"CHAT","pricingOverride":{"inputPer1M":1}}]` + extra + `}`
}

func file(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestReadLeaves(t *testing.T) {
	fk := kittest.New().
		On("GET", provs, 200, kittest.Fixture(t, "aim.providers")).
		On("GET", prov, 200, kittest.Fixture(t, "aim.provider")).
		On("GET", provs+"/_services", 200, kittest.Fixture(t, "aim.providers.services"))

	kittest.Run(t, fk, "provider", "list", "--per-page", "5").WantCode(t, 0)
	kittest.Run(t, fk, "provider", "get", pid).WantCode(t, 0)
	kittest.Run(t, fk, "provider", "services").WantCode(t, 0)
	kittest.AssertCalls(t, fk, "GET "+provs+"?page=1&perPage=5", "GET "+prov, "GET "+provs+"/_services")

	fk.Reset()
	kittest.Run(t, fk, "provider", "get", "not-a-uuid").WantCode(t, 2)
	kittest.Run(t, fk, "provider", "list", "--per-page", "0").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)

	ids := kittest.Run(t, fk, "provider", "list", "-o", "id").WantCode(t, 0)
	if ids.Stdout != pid+"\n" {
		t.Fatalf("-o id = %q", ids.Stdout)
	}
}

func TestCreateVerifiesTheSlugThenReadsBack(t *testing.T) {
	fk := kittest.New().
		On("POST", provs+"/_verify/slug", 200, `{"available":true}`).
		On("POST", provs, 201, `{"id":"`+pid+`"}`).
		On("GET", prov, 200, stored(""))

	r := kittest.Run(t, fk, "provider", "create", "--name", "p", "--target-uri", "https://llm.example.com/v1", "--model", "m1").WantCode(t, 0).JSON(t)
	if r["status"] != "created" || r["slug"] != "p" {
		t.Fatalf("result = %v", r)
	}

	kittest.AssertCalls(t, fk, "POST "+provs+"/_verify/slug", "POST "+provs, "GET "+prov)

	body := kittest.Obj(kittest.LastBody(t, fk, "POST", provs))
	if _, hasAuth := body["authProfileId"]; hasAuth || len(kittest.List(body["models"])) != 1 {
		t.Fatalf("body = %v", body)
	}

	// A taken slug: exit 6 and no create.
	fk.Reset()
	fk.On("POST", provs+"/_verify/slug", 200, `{"available":false}`)
	kittest.Run(t, fk, "provider", "create", "--name", "p", "--target-uri", "https://llm.example.com/v1").WantCode(t, 6)

	if m := fk.Mutations(); len(m) != 1 {
		t.Fatalf("mutations after a taken slug: %v", m)
	}

	// Without --model the plan says the server makes an outbound call.
	_, _, notes := kittest.Run(t, fk, "provider", "create", "--name", "p", "--target-uri", "https://x.example.com", "--dry-run").WantCode(t, 0).Plan(t)
	if !strings.Contains(strings.Join(notes, "|"), "outbound") {
		t.Fatalf("notes = %v", notes)
	}
}

// Header values arrive only through --headers-file, are registered with the
// scrubber, and never echo back on stdout or stderr.
func TestCreateHeadersAreScrubbed(t *testing.T) {
	const secret = "header-value-wp4-not-real-0001"

	fk := kittest.New().
		On("POST", provs+"/_verify/slug", 200, `{"available":true}`).
		On("POST", provs, 400, `{"message":"bad header `+secret+`"}`)

	r := kittest.Run(t, fk, "provider", "create", "--name", "p", "--target-uri", "https://x.example.com",
		"--headers-file", file(t, `{"X-Team":"`+secret+`"}`)).WantCode(t, 7)
	if strings.Contains(r.Stdout+r.Stderr+r.Rendered(), secret) {
		t.Fatal("the header value reached the output")
	}
}

// Mutant "provider update sends headers:{} when none were given": the PUT
// body carries no headers key, so the server keeps the stored values.
func TestUpdateKeepsHeadersAndIsIdempotent(t *testing.T) {
	fk := kittest.New().On("GET", prov, 200, stored("")).On("PUT", prov, 200, `{}`)

	kittest.Run(t, fk, "provider", "update", pid, "--visibility", "EVERYONE").WantCode(t, 6) // read back is still RESTRICTED

	body := kittest.Obj(kittest.LastBody(t, fk, "PUT", prov))
	conn := kittest.Obj(body["connection"])

	if _, has := conn["headers"]; has {
		t.Fatalf("PUT sent a headers key: %v", conn)
	}

	if _, has := conn["headerNames"]; has || body["visibility"] != "EVERYONE" || len(kittest.List(body["models"])) != 1 {
		t.Fatalf("PUT body = %v", body)
	}

	if m := kittest.Obj(kittest.List(body["models"])[0]); m["pricingOverride"] != nil || m["id"] != nil {
		t.Fatalf("model sent with read-only fields: %v", m)
	}

	// The same values again: no PUT.
	fk.Reset()
	if r := kittest.Run(t, fk, "provider", "update", pid, "--visibility", "RESTRICTED").WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
		t.Fatalf("status = %v", r["status"])
	}

	kittest.AssertNoMutations(t, fk)

	// A target change while header values (credentials) are stored is
	// dangerous and names the new host (F2).
	tier, _, notes := kittest.Run(t, fk, "provider", "update", pid, "--target-uri", "https://other.example.com", "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), "other.example.com") {
		t.Fatalf("plan %s notes = %v", tier, notes)
	}

	kittest.Run(t, fk, "provider", "update", pid, "--auth-profile", apid, "--no-auth-profile").WantCode(t, 2)
}

// A stored value that reads back redacted is never written back.
func TestUpdateRefusesARedactedStoredValue(t *testing.T) {
	fk := kittest.New().On("GET", prov, 200, strings.Replace(stored(""), "https://llm.example.com/v1", "https://u:pw-wp4-not-real@llm.example.com/v1", 1))

	kittest.Run(t, fk, "provider", "update", pid, "--visibility", "EVERYONE").WantCode(t, 7)
	kittest.AssertNoMutations(t, fk)
}

func TestDeleteNeedsATokenAndReadsBack(t *testing.T) {
	gone := false
	fk := kittest.New().
		Handle("GET", prov, func(kittest.Call) (int, string) {
			if gone {
				return 404, `{}`
			}

			return 200, stored("")
		}).
		Handle("DELETE", prov, func(kittest.Call) (int, string) { gone = true; return 204, "" })

	kittest.Run(t, fk, "provider", "delete", pid).Refused(t)
	kittest.AssertNoMutations(t, fk)

	_, done := kittest.Confirmed(t, fk, "provider", "delete", pid)
	if done.WantCode(t, 0).JSON(t)["status"] != "deleted" {
		t.Fatal(done.Stdout)
	}
}

func TestTestLeaf(t *testing.T) {
	fk := kittest.New().
		On("GET", prov, 200, stored(`,"authProfileId":"`+apid+`"`)).
		On("POST", provs+"/_test", 200, `{"credentialName":"team","elapsedMillis":12,"models":[{"name":"m1"},{"name":"m2"}]}`)

	r := kittest.Run(t, fk, "provider", "test", "--provider", pid).WantCode(t, 0).JSON(t)
	if r["status"] != "passed" || len(kittest.List(r["models"])) != 2 {
		t.Fatalf("result = %v", r)
	}

	body := kittest.Obj(kittest.LastBody(t, fk, "POST", provs+"/_test"))
	if body["providerId"] != pid || body["authProfileId"] != apid || body["connection"] == nil {
		t.Fatalf("test body = %v", body)
	}

	fk.Reset()
	kittest.Run(t, fk, "provider", "test").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

func rotateFake(passed bool) *kittest.Fake {
	rotated := "null"

	return kittest.New().
		On("GET", prov, 200, stored(`,"authProfileId":"`+apid+`"`)).
		Handle("GET", aps, func(kittest.Call) (int, string) {
			return 200, `{"id":"` + apid + `","strategy":"API_KEY","credentialContext":{"headerName":"Authorization"},"credentialsRotatedAt":` + rotated + `}`
		}).
		On("POST", aps+"/_test", 200, `{"providerId":"`+pid+`","passed":`+map[bool]string{true: "true", false: "false"}[passed]+`,"tested":true,"code":"provider.credential.rejected"}`).
		Handle("PUT", aps, func(kittest.Call) (int, string) { rotated = `"2026-12-15T00:00:00Z"`; return 200, `{}` })
}

// Mutant "rotate-key skips the _test": the test runs before the PUT, and a
// refused key stops the rotation.
func TestRotateKeyTestsFirst(t *testing.T) {
	const key = "new-key-wp4-not-real-000000001"

	fk := rotateFake(true)
	stdin := func() kittest.Opts { return kittest.Opts{Stdin: strings.NewReader(key + "\n")} }

	kittest.RunWith(t, fk, stdin(), "provider", "rotate-key", pid, "--key-stdin").Refused(t)
	kittest.AssertNoMutations(t, fk)

	dry := kittest.RunWith(t, fk, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--dry-run").WantCode(t, 0)
	if strings.Contains(dry.Stdout, key) {
		t.Fatal("the plan printed the key")
	}

	done := kittest.RunWith(t, fk, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--confirm", dry.Token(t)).WantCode(t, 0)
	if strings.Contains(done.Stdout+done.Stderr, key) || done.JSON(t)["status"] != "rotated" {
		t.Fatalf("rotate output: %s", done.Stdout)
	}

	m := fk.Mutations()
	if len(m) != 2 || m[0].Path != aps+"/_test" || m[1].Method != "PUT" {
		t.Fatalf("mutations = %v", m)
	}

	creds := kittest.Obj(kittest.Obj(m[1].Body)["credentials"])
	if creds["type"] != "api-key" || creds["headerName"] != "Authorization" || creds["value"] != key {
		t.Fatal("PUT credentials do not carry the new key under the stored header")
	}

	// A refused key: exit 7, no PUT (unless --allow-failed-test).
	fk2 := rotateFake(false)
	d2 := kittest.RunWith(t, fk2, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--dry-run").WantCode(t, 0)
	kittest.RunWith(t, fk2, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--confirm", d2.Token(t)).WantCode(t, 7)

	for _, c := range fk2.Mutations() {
		if c.Method == "PUT" {
			t.Fatal("a refused key was written")
		}
	}

	// F9: --allow-failed-test is in the plan, so a token minted without it
	// does not confirm a run with it.
	kittest.RunWith(t, fk2, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--confirm", d2.Token(t), "--allow-failed-test").WantCode(t, 6)

	d3 := kittest.RunWith(t, fk2, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--allow-failed-test", "--dry-run").WantCode(t, 0)
	if _, _, notes := d3.Plan(t); !strings.Contains(strings.Join(notes, "|"), "--allow-failed-test") {
		t.Fatalf("notes = %v", notes)
	}

	kittest.RunWith(t, fk2, stdin(), "provider", "rotate-key", pid, "--key-stdin", "--confirm", d3.Token(t), "--allow-failed-test").WantCode(t, 0)
}

func TestRotateKeyRefusals(t *testing.T) {
	fk := kittest.New().On("GET", prov, 200, stored(""))

	kittest.Run(t, fk, "provider", "rotate-key", pid).WantCode(t, 2) // no --key-stdin
	kittest.AssertNoCalls(t, fk)
	kittest.RunWith(t, fk, kittest.Opts{Stdin: strings.NewReader("k-wp4")}, "provider", "rotate-key", pid, "--key-stdin").WantCode(t, 7) // no auth profile

	fk2 := rotateFake(true)
	fk2.Handle("PUT", aps, func(kittest.Call) (int, string) { return 200, `{}` }) // rotatedAt never advances

	d := kittest.RunWith(t, fk2, kittest.Opts{Stdin: strings.NewReader("k-wp4-0000000001")}, "provider", "rotate-key", pid, "--key-stdin", "--dry-run")
	kittest.RunWith(t, fk2, kittest.Opts{Stdin: strings.NewReader("k-wp4-0000000001")}, "provider", "rotate-key", pid, "--key-stdin",
		"--confirm", d.Token(t)).WantCode(t, 6)
}
