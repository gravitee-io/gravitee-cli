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

package gammafake

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"testing"
)

func daemonCall(t *testing.T, s *Server, method, path string, body any) (int, map[string]any) {
	t.Helper()

	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, s.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	var out map[string]any

	data, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(data, &out)

	return resp.StatusCode, out
}

const daemonAuthPath = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/edge/daemon-authentication"

func techCode(m map[string]any) any { return m["technicalCode"] }

// firstCert returns certificates[0] of a daemon-authentication document.
func firstCert(doc map[string]any) (map[string]any, int) {
	certs, _ := doc["certificates"].([]any)
	if len(certs) == 0 {
		return nil, 0
	}

	c, _ := certs[0].(map[string]any)

	return c, len(certs)
}

// _validate refuses what the edge 3.0.1 module refuses, with its
// technicalCode (spikes.md WP1-R2S2), and answers a leaf's base64url SHA-256
// thumbprint; methods cannot leave the fleet without authentication.
func TestDaemonAuthRefusals(t *testing.T) {
	s := New(t)
	auth := daemonAuthPath

	st, doc := daemonCall(t, s, http.MethodGet, auth, nil)
	if m, _ := doc["methods"].(map[string]any); st != 200 || m["keyless"] != true {
		t.Fatalf("initial GET: %d %v", st, doc)
	}

	for _, tc := range []struct {
		body any
		want int
		code string
	}{
		{map[string]string{}, 400, ""},
		{map[string]string{"certificate": "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"}, 400, "edge.fleetCertificate.invalid"},
		{map[string]string{"certificate": "no pem"}, 400, "edge.fleetCertificate.empty"},
		{map[string]string{"certificate": FleetCertificatePEM(t, "ca", true)}, 400, "edge.fleetCertificate.ca"},
	} {
		if st, out := daemonCall(t, s, http.MethodPost, auth+"/certificate/_validate", tc.body); st != tc.want || (tc.code != "" && techCode(out) != tc.code) {
			t.Errorf("_validate %v: %d %v", tc.body, st, out)
		}
	}

	leaf := FleetCertificatePEM(t, "daemon", false)
	block, _ := pem.Decode([]byte(leaf))
	sum := sha256.Sum256(block.Bytes)

	if st, out := daemonCall(t, s, http.MethodPost, auth+"/certificate/_validate", map[string]string{"certificate": leaf}); st != 200 ||
		out["thumbprint"] != base64.RawURLEncoding.EncodeToString(sum[:]) || out["subject"] != "CN=daemon" {
		t.Fatalf("_validate leaf: %d %v", st, out)
	}

	// Neither on, mTLS without a certificate, keyless off without one, not an object.
	for _, m := range []any{map[string]bool{"mtls": false, "keyless": false}, map[string]bool{"mtls": true, "keyless": true}, "not an object"} {
		if st, _ := daemonCall(t, s, http.MethodPut, auth+"/methods", m); st != 400 {
			t.Errorf("methods %v without a certificate: %d, want 400", m, st)
		}
	}
}

// Enrol, re-enrol (alreadyUsed on _validate and PUT), the last-active rule
// under mTLS, remove, remove again (404).
func TestDaemonAuthCertificateLifeCycle(t *testing.T) {
	s := New(t)
	auth := daemonAuthPath
	leaf := FleetCertificatePEM(t, "daemon", false)

	st, doc := daemonCall(t, s, http.MethodPut, auth+"/certificate", map[string]string{"certificate": leaf, "name": "d"})

	c, n := firstCert(doc)
	if st != 200 || n != 1 || c["status"] != "ACTIVE" || c["name"] != "d" {
		t.Fatalf("enrol: %d %v", st, doc)
	}

	id, _ := c["id"].(string)

	for method, p := range map[string]string{http.MethodPost: "/certificate/_validate", http.MethodPut: "/certificate"} {
		if st, out := daemonCall(t, s, method, auth+p, map[string]string{"certificate": leaf}); st != 400 || techCode(out) != "edge.fleetCertificate.alreadyUsed" {
			t.Errorf("%s %s again: %d %v", method, p, st, out)
		}
	}

	if st, _ := daemonCall(t, s, http.MethodPut, auth+"/methods", map[string]bool{"mtls": true, "keyless": false}); st != 200 {
		t.Fatalf("mTLS on with a certificate: %d", st)
	}

	if st, out := daemonCall(t, s, http.MethodDelete, auth+"/certificate/"+id, nil); st != 400 || techCode(out) != "edge.fleetCertificate.remove.last" {
		t.Fatalf("remove the last one under mTLS: %d %v", st, out)
	}

	if st, _ := daemonCall(t, s, http.MethodPut, auth+"/methods", map[string]bool{"mtls": false, "keyless": true}); st != 200 {
		t.Fatalf("back to keyless: %d", st)
	}

	for _, want := range []int{204, 404} {
		if st, _ := daemonCall(t, s, http.MethodDelete, auth+"/certificate/"+id, nil); st != want {
			t.Fatalf("remove: %d, want %d", st, want)
		}
	}
}
