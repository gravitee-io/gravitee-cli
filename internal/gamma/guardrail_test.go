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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// etagClient records the entity tag of a conditional PUT.
type etagClient struct {
	*client.FakeClient
	etag string
}

func (e *etagClient) PutIfMatch(_ string, _ any, etag string) ([]byte, error) {
	e.etag = etag

	return []byte(`{"id":"g1","version":4}`), nil
}

func TestUpdateGuardrailSendsTheVersionAsIfMatch(t *testing.T) {
	c := &etagClient{FakeClient: &client.FakeClient{}}

	if _, err := testService(c).UpdateGuardrail("g1", map[string]string{"name": "x"}, 3); err != nil {
		t.Fatal(err)
	}

	if c.etag != `"3"` {
		t.Fatalf("If-Match %q, want \"3\"", c.etag)
	}
}

func TestDeployGuardrailLabel(t *testing.T) {
	var got any

	rec := client.NewRecordingClient(&client.FakeClient{PostFunc: func(_ string, body any) ([]byte, error) {
		got = body

		return []byte(`{}`), nil
	}})

	if _, err := testService(rec).DeployGuardrail("g1", strings.Repeat("é", 300)); err != nil {
		t.Fatal(err)
	}

	m, ok := got.(map[string]string)
	if !ok || len([]rune(m["deploymentLabel"])) != MaxGuardrailLabel {
		t.Fatalf("label not capped: %v", got)
	}

	if rec.Calls()[0].String() != "POST /gamma/organizations/DEFAULT/environments/DEFAULT/guardrails/g1/_deploy" {
		t.Fatalf("route %s", rec.Calls()[0].String())
	}
}
