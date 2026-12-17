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
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// Mutant guard (agent, agent identity create-am): the one-time AM client
// secret of {identity, clientSecret} leaves the service only as the opaque
// secretout.Secret, registered with the scrubber; the bytes are redacted.
func TestCreateAgentIdentityAMTakesTheSecretOut(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const secret = "synthetic-am-client-secret-0123456789"

	var gotPath string

	svc, _ := discoveryService(nil, func(path string, _ any) ([]byte, error) {
		gotPath = path

		return []byte(`{"identity":{"source":"ACCESS_MANAGEMENT","accessManagementClient":"CREATED","clientId":"cid-1"},"clientSecret":"` + secret + `"}`), nil
	})

	body, s, err := svc.CreateAgentIdentityAM("ag-1", map[string]any{"agentType": "AUTONOMOUS"})
	if err != nil || s.IsZero() || s.UnsafeValue() != secret {
		t.Fatalf("err = %v, zero = %v", err, s.IsZero())
	}

	if !strings.HasSuffix(gotPath, "/modules/aim/catalog/agents/ag-1/identity/access-management") {
		t.Fatalf("path = %s", gotPath)
	}

	if strings.Contains(string(body), secret) || !strings.Contains(string(body), `"clientId":"cid-1"`) {
		t.Fatalf("body = %s", body)
	}

	if strings.Contains(fmt.Sprintf("%v %+v %#v %s", s, s, s, s), secret) {
		t.Fatal("the secret prints through fmt")
	}

	if got := string(redact.ScrubKnown([]byte("echo " + secret))); strings.Contains(got, secret) {
		t.Fatal("the secret is not registered with the scrubber")
	}

	// A client that authenticates without a secret: no secret, no error.
	svc, _ = discoveryService(nil, func(string, any) ([]byte, error) {
		return []byte(`{"identity":{"source":"ACCESS_MANAGEMENT"}}`), nil
	})

	if _, s, err = svc.CreateAgentIdentityAM("ag-1", map[string]any{}); err != nil || !s.IsZero() {
		t.Fatalf("no secret: err = %v, zero = %v", err, s.IsZero())
	}
}
