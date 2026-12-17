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
	"os"
	"regexp"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// Review SR-WP2-02: every read-merge-PUT reads the stored object raw and
// sends its secrets back. They are registered with the known-secrets
// scrubber before the PUT, so a server error that echoes the request is
// scrubbed in the rendered envelope.
func TestMergeReadsRegisterStoredSecrets(t *testing.T) {
	const (
		entitySecret = "stored-entity-key-0123456789"
		scimURLPass  = "stored-url-pass-0123456789"
		policyText   = "stored-policy-password=hunter2-0123456789"
	)

	cases := []struct {
		name, get, secret string
		call              func(Service) error
	}{
		{"entity", `{"entityId":"e1","attributes":{"apiKey":"` + entitySecret + `"},"parents":[],"targets":[],"active":true}`, entitySecret,
			func(s Service) error {
				_, err := s.UpdateAuthzEntity("e1", AuthzEntityPatch{SetAttributes: map[string]any{"team": "b"}})

				return err
			}},
		{"scim", `{"id":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","name":"n","baseUrl":"https://svc:` + scimURLPass + `@directory.example.com/scim"}`, scimURLPass,
			func(s Service) error {
				_, err := s.UpdateScimConnection("cccccccc-cccc-4ccc-8ccc-cccccccccccc", map[string]any{"name": "m"}, "")

				return err
			}},
		{"policy", `{"id":"11111111-1111-4111-8111-111111111111","name":"n","policyText":"// ` + policyText + `\npermit(principal, action, resource);","targets":[]}`, "hunter2-0123456789",
			func(s Service) error {
				name := "m"
				_, err := s.UpdateAuthzPolicy("11111111-1111-4111-8111-111111111111", AuthzPolicyPatch{Name: &name})

				return err
			}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			redact.ResetKnown()
			t.Cleanup(redact.ResetKnown)

			fake := &client.FakeClient{
				GetFunc: func(string) ([]byte, error) { return []byte(tc.get), nil },
				PutFunc: func(_ string, body any) ([]byte, error) {
					data, _ := json.Marshal(body)

					return nil, client.MapHTTPError(400, []byte(`{"message":"bad request: `+strings.ReplaceAll(string(data), `"`, `'`)+`"}`))
				},
			}

			if err := tc.call(testService(client.NewRecordingClient(fake))); err == nil {
				t.Fatal("want the 400")
			}

			if got := redact.ScrubKnownString("echo " + tc.secret + " end"); strings.Contains(got, tc.secret) {
				t.Fatalf("the stored secret was not registered: %q", got)
			}
		})
	}
}

// Review SR-WP2-07: only methods named …Unredacted… call getUnredacted.
func TestGetUnredactedOnlyFromUnredactedMethods(t *testing.T) {
	files, _ := os.ReadDir(".")
	fn := regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)\(`)

	for _, e := range files {
		if !strings.HasPrefix(e.Name(), "authz") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}

		data, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}

		current := ""

		for i, line := range strings.Split(string(data), "\n") {
			if m := fn.FindStringSubmatch(line); m != nil {
				current = m[1]
			}

			if strings.Contains(line, "getUnredacted(") && !strings.Contains(current, "Unredacted") {
				t.Errorf("%s:%d: %s calls getUnredacted", e.Name(), i+1, current)
			}
		}
	}
}

func TestMaskedSpans(t *testing.T) {
	m := redact.Mask

	for _, tc := range []struct {
		orig, red string
		want      []string
	}{
		{"a=1 b", "a=1 b", nil},
		{"pw=abc; x", "pw=" + m + "; x", []string{"abc"}},
		{"x abc", "x " + m, []string{"abc"}},
		{"abc y", m + " y", []string{"abc"}},
		{"p=a; q=b; r", "p=" + m + "; q=" + m + "; r", []string{"a", "b"}},
		{"zz", "y" + m, []string{"zz"}},
		{"ab", m + m, []string{"ab"}},
		{"a-b", "a" + m + "-c" + m, []string{"a-b"}},
		{"a-b", "a" + m + "q", []string{"a-b"}},
	} {
		if got := maskedSpans(tc.orig, tc.red); strings.Join(got, "|") != strings.Join(tc.want, "|") || len(got) != len(tc.want) {
			t.Errorf("maskedSpans(%q, %q) = %q, want %q", tc.orig, tc.red, got, tc.want)
		}
	}
}
