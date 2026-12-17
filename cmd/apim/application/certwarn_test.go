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

package application

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

var fixedNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func pemCert(t *testing.T, cn string, from, to time.Time) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, NotBefore: from, NotAfter: to}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func appBody(t *testing.T, tls map[string]any) string {
	t.Helper()

	b, _ := json.Marshal(map[string]any{"id": "app-1", "name": "partner", "settings": map[string]any{"tls": tls}})

	return string(b)
}

func stderrOf(tc *testutil.TestContext) string {
	b, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	return b.String()
}

// An expired client certificate was registered and accepted by the
// MTLS plan without any notice.
func TestClientCertificateValidityWarnings(t *testing.T) {
	prev := now
	now = func() time.Time { return fixedNow }

	t.Cleanup(func() { now = prev })

	day := 24 * time.Hour
	expired := pemCert(t, "expired-partner", fixedNow.Add(-30*day), fixedNow.Add(-day))
	future := pemCert(t, "future-partner", fixedNow.Add(day), fixedNow.Add(30*day))
	valid := pemCert(t, "valid-partner", fixedNow.Add(-day), fixedNow.Add(day))

	cases := []struct {
		tls  map[string]any
		want []string
	}{
		{map[string]any{"client_certificate": expired}, []string{"expired-partner", "expired on 2026-12-15"}},
		{map[string]any{"client_certificate": base64.StdEncoding.EncodeToString([]byte(future))}, []string{"future-partner", "not valid before"}},
		{map[string]any{"client_certificates": []any{map[string]any{"certificate": valid}, map[string]any{"certificate": expired}}}, []string{"expired-partner"}},
		{map[string]any{"clientCertificates": []any{map[string]any{"certificate": valid + expired}}}, []string{"expired-partner"}},
		{map[string]any{"client_certificate": valid}, nil},
		{map[string]any{"client_certificate": "not base64 !"}, nil},
		{map[string]any{"client_certificate": "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"}, nil},
	}

	for i, c := range cases {
		body := appBody(t, c.tls)

		// get warns from the server's answer.
		tc := testutil.NewFactory(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }})
		if err := testutil.Execute(newGetCmd(tc.Factory), "app-1"); err != nil {
			t.Fatal(err)
		}

		// create and update warn from the body they send.
		echo := func(string, any) ([]byte, error) { return []byte(`{"id":"app-1","name":"partner"}`), nil }
		for _, run := range []func(*testutil.TestContext) error{
			func(tc *testutil.TestContext) error {
				return testutil.Execute(newCreateCmd(tc.Factory), "-f", writeTempJSON(t, body))
			},
			func(tc *testutil.TestContext) error {
				return testutil.Execute(newUpdateCmd(tc.Factory), "app-1", "-f", writeTempJSON(t, body))
			},
		} {
			wtc := testutil.NewFactory(&client.FakeClient{PostFunc: echo, PutFunc: echo})
			if err := run(wtc); err != nil {
				t.Fatal(err)
			}

			if stderrOf(wtc) != stderrOf(tc) {
				t.Errorf("case %d: write stderr %q, get stderr %q", i, stderrOf(wtc), stderrOf(tc))
			}
		}

		got := stderrOf(tc)
		if len(c.want) == 0 && got != "" {
			t.Errorf("case %d: unexpected warning %q", i, got)
		}

		for _, w := range c.want {
			if !strings.Contains(got, "Warning: ") || !strings.Contains(got, w) || !strings.Contains(got, "truststore") {
				t.Errorf("case %d: stderr %q lacks %q", i, got, w)
			}
		}
	}

	// Not an object: nothing.
	tc := testutil.NewFactory(nil)
	warnCertValidity(tc.Factory, []byte(`[1]`))

	if stderrOf(tc) != "" {
		t.Error("warned on a non-object")
	}
}

func TestApplicationHelpStatesTheTruststoreNeed(t *testing.T) {
	f := testutil.NewFactory(nil).Factory
	for _, long := range []string{newCreateCmd(f).Long, newUpdateCmd(f).Long, newGetCmd(f).Long} {
		for _, want := range []string{"does not refuse an expired certificate", "truststore", "clientAuth"} {
			if !strings.Contains(long, want) {
				t.Errorf("help lacks %q", want)
			}
		}
	}
}
