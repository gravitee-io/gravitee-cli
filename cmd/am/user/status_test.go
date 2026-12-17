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
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/testutil"
)

// statusMock records the calls of the user PUT and of the status route.
type statusMock struct {
	puts, statuses []string
}

func (s *statusMock) service(statusErr error) *am.MockService {
	return &am.MockService{
		UpdateUserFunc: func(_, id string, body json.RawMessage) (json.RawMessage, error) {
			s.puts = append(s.puts, string(body))

			return json.Marshal(map[string]any{"id": id, "username": "alice", "email": "new@example.com"})
		},
		UpdateUserStatusFunc: func(_, id string, body json.RawMessage) (json.RawMessage, error) {
			s.statuses = append(s.statuses, string(body))
			if statusErr != nil {
				return nil, statusErr
			}

			return json.Marshal(map[string]any{"id": id, "username": "alice", "email": "new@example.com", "enabled": false})
		},
	}
}

func stderr(tc *testutil.TestContext) string {
	b, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)

	return b.String()
}

// --enabled false went through the plain PUT, which stores the flag
// but leaves the user's tokens valid; it must use the status route.
func TestUpdateEnabledUsesTheStatusRoute(t *testing.T) {
	for _, c := range []struct {
		args              []string
		wantPuts, wantSts []string
		wantNote          bool
	}{
		{[]string{"--enabled", "false"}, nil, []string{`{"enabled":false}`}, true},
		{[]string{"--enabled", "true"}, nil, []string{`{"enabled":true}`}, false},
		{[]string{"--email", "new@example.com", "--enabled", "false"}, []string{`{"email":"new@example.com"}`}, []string{`{"enabled":false}`}, true},
		{[]string{"--email", "new@example.com"}, []string{`{"email":"new@example.com"}`}, nil, false},
	} {
		domainID := "dom-1"
		rec := &statusMock{}
		tc := testutil.NewFactory(nil)
		newTestUser(tc, rec.service(nil), domainID)

		if err := testutil.Execute(newUpdateCmd(tc.Factory, &domainID), append([]string{"user-1"}, c.args...)...); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}

		if strings.Join(rec.puts, "|") != strings.Join(c.wantPuts, "|") || strings.Join(rec.statuses, "|") != strings.Join(c.wantSts, "|") {
			t.Errorf("%v: PUT %v, status %v", c.args, rec.puts, rec.statuses)
		}

		if got := strings.Contains(stderr(tc), "disabled, not deleted"); got != c.wantNote {
			t.Errorf("%v: note on stderr %v, want %v", c.args, got, c.wantNote)
		}

		testutil.AssertOutputContains(t, tc.Out, "alice")
	}
}

func TestUpdateEnabledStatusErrorIsReturned(t *testing.T) {
	domainID := "dom-1"
	rec := &statusMock{}
	tc := testutil.NewFactory(nil)
	newTestUser(tc, rec.service(errors.New("status failed")), domainID)

	err := testutil.Execute(newUpdateCmd(tc.Factory, &domainID), "user-1", "--enabled", "false")
	testutil.AssertErrorContains(t, err, "status failed")
}

func TestUpdateEnabledJSONPrintsTheStatusResponse(t *testing.T) {
	domainID := "dom-1"
	rec := &statusMock{}
	tc := testutil.NewFactory(nil)
	tc.Factory.OutputFormat = "json"
	newTestUser(tc, rec.service(nil), domainID)

	if err := testutil.Execute(newUpdateCmd(tc.Factory, &domainID), "user-1", "--enabled", "false"); err != nil {
		t.Fatal(err)
	}

	testutil.AssertOutputContains(t, tc.Out, `"enabled": false`)
}

func TestDisableAndEnable(t *testing.T) {
	for _, c := range []struct {
		cmd      func(*testutil.TestContext, *string) *cobra.Command
		body     string
		msg      string
		wantNote bool
	}{
		{func(tc *testutil.TestContext, d *string) *cobra.Command { return newDisableCmd(tc.Factory, d) }, `{"enabled":false}`, "User 'user-1' disabled.", true},
		{func(tc *testutil.TestContext, d *string) *cobra.Command { return newEnableCmd(tc.Factory, d) }, `{"enabled":true}`, "User 'user-1' enabled.", false},
	} {
		domainID := "dom-1"
		rec := &statusMock{}
		tc := testutil.NewFactory(nil)
		newTestUser(tc, rec.service(nil), domainID)

		if err := testutil.Execute(c.cmd(tc, &domainID), "user-1"); err != nil {
			t.Fatal(err)
		}

		if len(rec.puts) != 0 || len(rec.statuses) != 1 || rec.statuses[0] != c.body {
			t.Errorf("PUT %v, status %v", rec.puts, rec.statuses)
		}

		testutil.AssertOutputContains(t, tc.Out, c.msg)

		if got := strings.Contains(stderr(tc), "disabled, not deleted"); got != c.wantNote {
			t.Errorf("%s: note %v", c.msg, got)
		}
	}
}

func TestDisableErrors(t *testing.T) {
	domainID := "dom-1"
	tc := testutil.NewFactory(nil)
	newTestUser(tc, (&statusMock{}).service(errors.New("boom")), domainID)

	testutil.AssertErrorContains(t, testutil.Execute(newDisableCmd(tc.Factory, &domainID), "user-1"), "boom")

	tc.Factory.Resolved = nil
	testutil.AssertErrorContains(t, testutil.Execute(newDisableCmd(tc.Factory, &domainID), "user-1"), "no context configured")
	testutil.AssertErrorContains(t, testutil.Execute(newEnableCmd(tc.Factory, &domainID), "user-1"), "no context configured")
}

// The help of every command that disables or deletes a user says that
// disabling is not deletion, names the JWT leeway and the delete flow.
func TestUserAccessHelp(t *testing.T) {
	domainID := "dom-1"
	f := testutil.NewFactory(nil).Factory

	for _, cmd := range []*cobra.Command{
		newDisableCmd(f, &domainID), newEnableCmd(f, &domainID), newUpdateCmd(f, &domainID),
		newDeleteCmd(f, &domainID), newLockCmd(f, &domainID),
	} {
		for _, want := range []string{"Disabling is not deletion", "60 s", "OAUTH2", "transfer", "primary", "gctl am user delete"} {
			if !strings.Contains(cmd.Long, want) {
				t.Errorf("%s --help lacks %q", cmd.Name(), want)
			}
		}
	}

	names := map[string]bool{}
	for _, c := range NewUserCmd(f).Commands() {
		names[c.Name()] = true
	}

	if !names["disable"] || !names["enable"] {
		t.Errorf("am user lacks disable/enable: %v", names)
	}

	for _, c := range NewUserCmdRO(f).Commands() {
		if c.Name() == "disable" || c.Name() == "enable" {
			t.Errorf("gctl-ro registers am user %s", c.Name())
		}
	}
}
