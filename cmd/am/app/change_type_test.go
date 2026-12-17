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

package app

import (
	"bytes"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

const changeTypeCanary = "change-type-secret-canary-0123456789"

// SEC-2: am app change-type returns the whole application; its client
// secrets are masked in every format and a stderr note says how to rotate.
func TestChangeTypeMasksClientSecrets(t *testing.T) {
	fake := &client.FakeClient{PutFunc: func(string, any) ([]byte, error) {
		return []byte(`{"id":"app1","type":"WEB","settings":{"oauth":{"clientSecret":"` + changeTypeCanary + `"}},` +
			`"secrets":[{"id":"s1","secret":"` + changeTypeCanary + `"}]}`), nil
	}}

	for _, format := range []string{"table", "json", "yaml"} {
		f, out := newTestFactory(fake, false)
		f.OutputFormat = format
		errOut, _ := f.IOStreams.Err.(*bytes.Buffer)

		cmd := NewAppCmd(f)
		cmd.SetArgs([]string{"change-type", "--app-id", "app1", "--type", "web", "--domain", "dom1"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s: %v", format, err)
		}

		if strings.Contains(out.String()+errOut.String(), changeTypeCanary) || !strings.Contains(errOut.String(), "secret renew") {
			t.Fatalf("%s: stdout %q stderr %q", format, out.String(), errOut.String())
		}
	}

	f, _ := newTestFactory(fake, false)
	cmd := NewAppCmd(f)
	cmd.SetArgs([]string{"change-type", "--app-id", "app1", "--type", "bogus", "--domain", "dom1"})

	if err := cmd.Execute(); err == nil {
		t.Fatal("an unknown type was accepted")
	}
}
