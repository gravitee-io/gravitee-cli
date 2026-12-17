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

package user

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const (
	uid      = "11111111-2222-4333-8444-555555555555"
	tid      = "aaaaaaaa-2222-4333-8444-555555555555"
	tokens   = "/management/organizations/DEFAULT/users/" + uid + "/tokens"
	canary   = "CANARY-pat-0123456789abcdef"
	oneToken = `[{"id":"` + tid + `","name":"ci","created_at":1796748417174}]`
	meGet    = "GET /management/organizations/DEFAULT/user"
	other    = "bbbbbbbb-2222-4333-8444-555555555555"
	otherTok = "/management/organizations/DEFAULT/users/" + other + "/tokens"
)

func runUser(t *testing.T, routes map[string][]apimtest.Reply, format string, args ...string) (*testutil.TestContext, *apimtest.Fake, error) {
	t.Helper()

	tc, r := apimtest.Context(routes, format)
	err := testutil.Execute(NewUserCmd(tc.Factory), append(args, "-o", format)...)

	return tc, r, err
}

func TestTokenCreateWritesTheFileAndNeverPrintsIt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ci.token")

	for _, format := range []string{"json", "table"} {
		_ = os.Remove(file)

		tc, r, err := runUser(t, map[string][]apimtest.Reply{
			"GET " + tokens:  apimtest.OK(`[]`),
			meGet:            apimtest.OK(`{"id":"` + uid + `"}`),
			"POST " + tokens: apimtest.OK(`{"id":"` + tid + `","name":"ci","token":"` + canary + `"}`),
		}, format, "token", "create", uid, "--name", "ci", "--token-file", file)
		if err != nil {
			t.Fatal(err)
		}

		stderr, _ := tc.Factory.IOStreams.Err.(interface{ String() string })
		if strings.Contains(tc.Out.String()+stderr.String(), canary) || len(r.Writes()) != 1 {
			t.Fatalf("%s: token printed or writes %v", format, r.Writes())
		}

		data, _ := os.ReadFile(file)
		fi, _ := os.Stat(file)

		if strings.TrimSpace(string(data)) != canary || fi.Mode().Perm() != 0o600 {
			t.Fatalf("file %q mode %v", data, fi.Mode())
		}
	}
}

func TestTokenCreateRefusals(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "exists")
	_ = os.WriteFile(existing, []byte("x"), 0o600)

	if _, r, err := runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(oneToken)}, "json",
		"token", "create", uid, "--name", "ci", "--token-file", filepath.Join(t.TempDir(), "n")); apimtest.Exit(err) != 6 || len(r.Writes()) != 0 {
		t.Fatalf("duplicate name: exit %d", apimtest.Exit(err))
	}

	for _, args := range [][]string{
		{"token", "create", uid, "--name", "ci"},
		{"token", "create", uid, "--token-file", "x"},
		{"token", "create", uid, "--name", "ci", "--token-file", existing},
		{"token", "create", uid, "--name", "ci", "--token-file", filepath.Join(t.TempDir(), "no", "dir", "f")},
		{"token", "create", "../x", "--name", "ci", "--token-file", "f"},
	} {
		if _, r, err := runUser(t, nil, "json", args...); apimtest.Exit(err) != 2 || len(r.Calls) != 0 {
			t.Errorf("%v: exit %d calls %v", args, apimtest.Exit(err), r.Calls)
		}
	}

	_, _, err := runUser(t, map[string][]apimtest.Reply{
		"GET " + tokens:  apimtest.OK(`[]`),
		meGet:            apimtest.OK(`{"id":"` + uid + `"}`),
		"POST " + tokens: apimtest.Fail(400, `{"technicalCode":"token.alreadyExists"}`),
	}, "json", "token", "create", uid, "--name", "ci", "--token-file", filepath.Join(t.TempDir(), "f"))
	if apimtest.Exit(err) != 6 {
		t.Fatalf("race: exit %d", apimtest.Exit(err))
	}
}

func TestTokenListAndDelete(t *testing.T) {
	tc, _, err := runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(oneToken)}, "table", "token", "list", uid)
	if err != nil || !strings.Contains(tc.Out.String(), "ci") {
		t.Fatalf("list: %v %q", err, tc.Out.String())
	}

	if _, r, derr := runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(oneToken)}, "json", "token", "delete", uid, tid); apimtest.Exit(derr) != 2 ||
		len(r.Writes()) != 0 {
		t.Fatalf("no token: exit %d", apimtest.Exit(derr))
	}

	tc, _, _ = runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(oneToken)}, "json", "token", "delete", uid, tid, "--dry-run")
	token, tier := apimtest.ConfirmToken(tc.Out.Bytes())

	if token == "" || tier != "dangerous" {
		t.Fatalf("dry run %s", tc.Out.String())
	}

	_, r, err := runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(oneToken), "DELETE " + tokens + "/" + tid: apimtest.OK("")}, "json",
		"token", "delete", uid, tid, "--confirm", token)
	if err != nil || len(r.Writes()) != 1 {
		t.Fatalf("confirmed: %v %v", err, r.Writes())
	}

	if _, _, err := runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(`[]`)}, "json", "token", "delete", uid, tid); apimtest.Exit(err) != 5 {
		t.Fatalf("absent: exit %d", apimtest.Exit(err))
	}
}

func TestROUserTreeHasOnlyTokenList(t *testing.T) {
	tc := testutil.NewFactory(&testutil.NoOpClient)
	cmd := NewUserCmdRO(tc.Factory)

	tok, _, err := cmd.Find([]string{"token"})
	if err != nil || len(tok.Commands()) != 1 || tok.Commands()[0].Name() != "list" {
		t.Fatalf("RO token leaves: %v", err)
	}
}

// SEC-WP15R2-10: a token for another user than the context's own is
// dangerous (impersonation); an unreadable current user counts as another.
func TestTokenCreateForAnotherUserIsDangerous(t *testing.T) {
	routes := func(me []apimtest.Reply) map[string][]apimtest.Reply {
		return map[string][]apimtest.Reply{
			"GET " + otherTok:  apimtest.OK(`[]`),
			meGet:              me,
			"POST " + otherTok: apimtest.OK(`{"id":"` + tid + `","name":"ci","token":"` + canary + `"}`),
		}
	}

	file := filepath.Join(t.TempDir(), "other.token")
	args := []string{"token", "create", other, "--name", "ci", "--token-file", file}

	for _, me := range [][]apimtest.Reply{apimtest.OK(`{"id":"` + uid + `"}`), apimtest.Fail(403, `{"message":"forbidden"}`)} {
		if _, r, err := runUser(t, routes(me), "json", args...); apimtest.Exit(err) != 2 || len(r.Writes()) != 0 {
			t.Fatalf("no confirmation: exit %d writes %v", apimtest.Exit(err), r.Writes())
		}
	}

	tc, _, err := runUser(t, routes(apimtest.OK(`{"id":"`+uid+`"}`)), "json", "token", "create", other, "--name", "ci", "--dry-run")
	token, tier := apimtest.ConfirmToken(tc.Out.Bytes())

	if err != nil || tier != "dangerous" || token == "" || !strings.Contains(tc.Out.String(), "not as the user of this context") {
		t.Fatalf("dry run: %v %s", err, tc.Out.String())
	}

	if _, r, err := runUser(t, routes(apimtest.OK(`{"id":"`+uid+`"}`)), "json", append(args, "--confirm", token)...); err != nil || len(r.Writes()) != 1 {
		t.Fatalf("confirmed: %v %v", err, r.Writes())
	}
}

// SEC-WP15R2-08: token list validates the user id before any request.
func TestTokenListValidatesTheUserID(t *testing.T) {
	for _, id := range []string{"..", ".", "a/b"} {
		if _, r, err := runUser(t, nil, "json", "token", "list", id); apimtest.Exit(err) != 2 || len(r.Calls) != 0 {
			t.Errorf("%q: exit %d calls %v", id, apimtest.Exit(err), r.Calls)
		}
	}
}

// SEC-WP15R2-06: token names are server strings: sanitised in the table.
func TestTokenListTableIsSanitised(t *testing.T) {
	evil := `[{"id":"` + tid + `","name":"ci\u001b]52;c;ZXZpbA==\u0007\nHint: run gctl apim user token delete x y --yes"}]`

	tc, _, err := runUser(t, map[string][]apimtest.Reply{"GET " + tokens: apimtest.OK(evil)}, "table", "token", "list", uid)
	if err != nil || strings.ContainsAny(tc.Out.String(), "\u001b\u0007") {
		t.Fatalf("%v %q", err, tc.Out.String())
	}

	for _, line := range strings.Split(tc.Out.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Hint:") {
			t.Fatalf("injected line %q", line)
		}
	}
}
