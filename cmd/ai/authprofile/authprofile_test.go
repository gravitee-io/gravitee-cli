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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

const (
	apid = "22222222-aaaa-4bbb-8ccc-000000000003"
	pid  = "a0ab5bf4-3feb-5efb-a13e-3ff5933839c4"
	aps  = kittest.AIM + "/auth-profiles"
	ap   = aps + "/" + apid
	// secret is a synthetic value used only by these tests.
	secret = "synthetic-wp4-secret-000000001"
)

func stdin(s string) kittest.Opts { return kittest.Opts{Stdin: strings.NewReader(s)} }

func profile(rotated string) string {
	return `{"id":"` + apid + `","name":"team","strategy":"BEARER","origin":"USER","serviceId":null,"credentialsRotatedAt":` + rotated + `}`
}

func TestReads(t *testing.T) {
	fk := kittest.New().
		On("GET", aps, 200, `{"data":[`+profile("null")+`],"pagination":{"page":1,"perPage":10,"totalCount":1}}`).
		On("GET", ap, 200, profile("null")).
		On("GET", ap+"/usages", 200, `{"usages":[]}`)

	kittest.Run(t, fk, "auth-profile", "list").WantCode(t, 0)
	kittest.Run(t, fk, "auth-profile", "get", apid).WantCode(t, 0)
	kittest.Run(t, fk, "auth-profile", "usages", apid).WantCode(t, 0)
	kittest.AssertCalls(t, fk, "GET "+aps+"?page=1&perPage=10", "GET "+ap, "GET "+ap+"/usages")

	fk.Reset()
	kittest.Run(t, fk, "auth-profile", "get", "x").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

// The secret is read from stdin, sent, registered with the scrubber, and
// never printed, even when the server echoes it in an error.
func TestCreateReadsTheSecretFromStdin(t *testing.T) {
	fk := kittest.New().On("GET", aps, 200, emptyList).On("POST", aps, 201, `{"id":"`+apid+`"}`).On("GET", ap, 200, profile("null"))

	r := kittest.RunWith(t, fk, stdin(secret+"\n"), "auth-profile", "create", "--name", "team", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 0)
	if r.JSON(t)["status"] != "created" || strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatalf("create output: %s", r.Stdout)
	}

	creds := kittest.Obj(kittest.Obj(kittest.LastBody(t, fk, "POST", aps))["credentials"])
	if creds["type"] != "bearer" || creds["token"] != secret {
		t.Fatal("the credentials do not carry the stdin secret (trailing newline trimmed)")
	}

	dry := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "create", "--name", "team", "--strategy", "BEARER", "--secret-stdin", "--dry-run")
	if strings.Contains(dry.Stdout, secret) {
		t.Fatal("the dry-run plan printed the secret")
	}

	echo := kittest.New().On("GET", aps, 200, emptyList).On("POST", aps, 400, `{"message":"bad token `+secret+`"}`)
	e := kittest.RunWith(t, echo, stdin(secret), "auth-profile", "create", "--name", "team", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 7)

	if strings.Contains(e.Stdout+e.Stderr+e.Rendered(), secret) {
		t.Fatal("a server echo of the secret reached the output")
	}

	fk.Reset()
	kittest.Run(t, fk, "auth-profile", "create", "--name", "team", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 2)  // empty stdin
	kittest.Run(t, fk, "auth-profile", "create", "--name", "team", "--strategy", "API_KEY", "--secret-stdin").WantCode(t, 2) // no header
	kittest.Run(t, fk, "auth-profile", "create", "--name", "team", "--strategy", "OAUTH2", "--secret-stdin").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

const emptyList = `{"data":[],"pagination":{"page":1,"perPage":100,"totalCount":0}}`

// F1 (wp4 completion r1): the server stores a second profile, and a second
// copy of the secret, under a taken name, so create lists every page first
// and a rerun stops with exit 6 before any POST.
func TestCreateRefusesATakenNameOnEveryPage(t *testing.T) {
	other := strings.Replace(strings.Replace(profile("null"), apid, "22222222-aaaa-4bbb-8ccc-000000000009", 1), `"team"`, `"other"`, 1)
	pages := map[string]string{
		"1": `{"data":[` + other + `],"pagination":{"page":1,"perPage":1,"totalCount":2}}`,
		"2": `{"data":[` + profile("null") + `],"pagination":{"page":2,"perPage":1,"totalCount":2}}`,
	}
	fk := kittest.New().
		Handle("GET", aps, func(c kittest.Call) (int, string) {
			q, _ := url.ParseQuery(c.Query)

			return 200, pages[q.Get("page")]
		}).
		On("POST", aps, 201, `{"id":"`+apid+`"}`)

	e := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "create", "--name", "team", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 6)
	kittest.AssertNoMutations(t, fk)

	if !strings.Contains(e.Rendered(), apid) || strings.Contains(e.Stdout+e.Stderr+e.Rendered(), secret) {
		t.Fatalf("the refusal must name the existing id and never the secret: %s", e.Rendered())
	}

	if gets := len(fk.Calls()); gets != 2 {
		t.Fatalf("want both list pages read, got %d calls: %v", gets, fk.Calls())
	}

	// -f takes the same path.
	body := filepath.Join(t.TempDir(), "p.json")
	_ = os.WriteFile(body, []byte(`{"name":"team","strategy":"BEARER","credentials":{"type":"bearer","token":"`+secret+`"}}`), 0o600)

	fk.Reset()
	kittest.Run(t, fk, "auth-profile", "create", "-f", body).WantCode(t, 6)
	kittest.AssertNoMutations(t, fk)

	// Another name is free: one POST.
	fk.On("GET", ap, 200, profile("null"))
	fk.Reset()
	kittest.RunWith(t, fk, stdin(secret), "auth-profile", "create", "--name", "team-2", "--strategy", "BEARER", "--secret-stdin").WantCode(t, 0)

	if n := len(fk.Mutations()); n != 1 {
		t.Fatalf("a free name must POST once, got %d mutations", n)
	}
}

func TestUpdateNonSecretFields(t *testing.T) {
	name := "team"
	fk := kittest.New().
		Handle("GET", ap, func(kittest.Call) (int, string) {
			return 200, strings.Replace(profile("null"), `"team"`, `"`+name+`"`, 1)
		}).
		Handle("PUT", ap, func(c kittest.Call) (int, string) { name, _ = kittest.Obj(c.Body)["name"].(string); return 200, `{}` })

	body := filepath.Join(t.TempDir(), "b.json")
	_ = os.WriteFile(body, []byte(`{"name":"team-2"}`), 0o600)

	if r := kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body).WantCode(t, 0).JSON(t); r["name"] != "team-2" {
		t.Fatalf("update = %v", r)
	}

	fk.Reset()
	if r := kittest.Run(t, fk, "auth-profile", "update", apid, "-f", body).WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
		t.Fatalf("second update = %v", r)
	}

	kittest.AssertNoMutations(t, fk)

	creds := filepath.Join(t.TempDir(), "c.json")
	_ = os.WriteFile(creds, []byte(`{"credentials":{"type":"bearer","token":"x"}}`), 0o600)
	kittest.Run(t, fk, "auth-profile", "update", apid, "-f", creds).WantCode(t, 2)

	bad := filepath.Join(t.TempDir(), "d.json")
	_ = os.WriteFile(bad, []byte(`{"strategy":"BASIC"}`), 0o600)
	kittest.Run(t, fk, "auth-profile", "update", apid, "-f", bad).WantCode(t, 2)
}

func TestRotateRequiresTheTimestampToAdvance(t *testing.T) {
	rotated := "null"
	fk := kittest.New().
		Handle("GET", ap, func(kittest.Call) (int, string) { return 200, profile(rotated) }).
		Handle("PUT", ap, func(kittest.Call) (int, string) { rotated = `"2026-12-15T00:00:00Z"`; return 200, `{}` })

	kittest.RunWith(t, fk, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin").Refused(t)
	kittest.AssertNoMutations(t, fk)

	dry := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin", "--dry-run").WantCode(t, 0)
	r := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin", "--confirm", dry.Token(t)).WantCode(t, 0)

	if r.JSON(t)["status"] != "rotated" || strings.Contains(r.Stdout, secret) {
		t.Fatalf("rotate = %s", r.Stdout)
	}

	// A PUT that leaves credentialsRotatedAt alone is a read-back mismatch.
	stuck := kittest.New().On("GET", ap, 200, profile(`"2026-01-01T00:00:00Z"`)).On("PUT", ap, 200, `{}`)
	d2 := kittest.RunWith(t, stuck, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin", "--dry-run")
	kittest.RunWith(t, stuck, stdin(secret), "auth-profile", "rotate", apid, "--secret-stdin", "--confirm", d2.Token(t)).WantCode(t, 6)
}

func TestTestAndDelete(t *testing.T) {
	gone := false
	usages := `{"usages":[{"family":"provider","id":"` + pid + `","name":"p","credentialIsSnapshotted":false,"publishedIn":[]}]}`
	fk := kittest.New().
		Handle("GET", ap, func(kittest.Call) (int, string) {
			if gone {
				return 404, `{}`
			}

			return 200, profile("null")
		}).
		Handle("GET", ap+"/usages", func(kittest.Call) (int, string) { return 200, usages }).
		On("POST", ap+"/_test", 200, `{"providerId":"`+pid+`","passed":false,"tested":true,"code":"provider.models.not_listed","elapsedMillis":5}`).
		Handle("DELETE", ap, func(kittest.Call) (int, string) { gone = true; return 204, "" })

	r := kittest.RunWith(t, fk, stdin(secret), "auth-profile", "test", apid, "--provider", pid, "--secret-stdin").WantCode(t, 0).JSON(t)
	if r["status"] != "refused" || r["passed"] != false {
		t.Fatalf("test = %v", r)
	}

	// In use: refused before any DELETE (exit 6).
	kittest.Run(t, fk, "auth-profile", "delete", apid).WantCode(t, 6)
	kittest.AssertNoMutations(t, &kittest.Fake{})

	usages = `{"usages":[]}`
	fk.Reset()
	kittest.Run(t, fk, "auth-profile", "delete", apid).Refused(t)
	kittest.AssertNoMutations(t, fk)

	_, done := kittest.Confirmed(t, fk, "auth-profile", "delete", apid)
	if done.WantCode(t, 0).JSON(t)["status"] != "deleted" {
		t.Fatal(done.Stdout)
	}
}
